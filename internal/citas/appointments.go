package citas

import (
	"context"
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"modulo/kit/sale"
)

const folioAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

type citasQueryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type AppointmentProposal struct {
	Folio      string
	ProposalID string
}

type AppointmentSummary struct {
	Folio        string    `json:"folio"`
	ServiceName  string    `json:"service_name"`
	StartsAt     time.Time `json:"starts_at"`
	LocalDate    string    `json:"local_date"`
	LocalTime    string    `json:"local_time"`
	Minutes      int       `json:"minutes"`
	PriceCents   int64     `json:"price_cents"`
	DepositCents int64     `json:"deposit_cents"`
	RestCents    int64     `json:"rest_cents"`
	Status       string    `json:"status"`
	StatusLabel  string    `json:"status_label"`
	DepositText  string    `json:"deposit_text"`
}

type DepositChangedError struct {
	PriceCents   int64
	DepositCents int64
	DepositText  string
}

func (e *DepositChangedError) Error() string {
	return "El anticipo cambió. Revísalo y vuelve a apartar."
}

func readRules(ctx context.Context, queryer citasQueryer, install uuid.UUID) (Rule, error) {
	var rule Rule
	err := queryer.QueryRow(ctx, `
		SELECT deposit_kind, deposit_value, refund_hours, open_days,
		       to_char(opens_at, 'HH24:MI'), to_char(closes_at, 'HH24:MI'), capacity, days_ahead
		FROM rules WHERE install_id = $1`, install,
	).Scan(&rule.DepositKind, &rule.DepositValue, &rule.RefundHours, &rule.OpenDays,
		&rule.OpensAt, &rule.ClosesAt, &rule.Capacity, &rule.DaysAhead)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultRule(), nil
	}
	if err != nil {
		return Rule{}, fmt.Errorf("read rules: %w", err)
	}
	if rule.OpenDays == nil {
		rule.OpenDays = []int{}
	}
	return rule, nil
}

func busyAppointments(ctx context.Context, queryer citasQueryer, install uuid.UUID, date time.Time, now time.Time, loc *time.Location) ([]Interval, error) {
	localDate := date.In(loc)
	start := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	rows, err := queryer.Query(ctx, `
		SELECT starts_at, starts_at + make_interval(mins => minutes)
		FROM appointments
		WHERE install_id = $1
		  AND starts_at < $3
		  AND starts_at + make_interval(mins => minutes) > $2
		  AND (status IN ('booked', 'arrived', 'paid') OR (status = 'held' AND hold_until > $4))`,
		install, start, end, now)
	if err != nil {
		return nil, fmt.Errorf("read busy appointments: %w", err)
	}
	defer rows.Close()
	busy := make([]Interval, 0)
	for rows.Next() {
		var interval Interval
		if err := rows.Scan(&interval.Start, &interval.End); err != nil {
			return nil, fmt.Errorf("scan busy appointment: %w", err)
		}
		busy = append(busy, interval)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read busy appointments: %w", err)
	}
	return busy, nil
}

func (s *Service) ProposeAppointment(ctx context.Context, pass string, install, serviceID uuid.UUID, startsAt time.Time, expectedDeposit int64) (AppointmentProposal, error) {
	if install == uuid.Nil || serviceID == uuid.Nil || startsAt.IsZero() {
		return AppointmentProposal{}, ErrInvalidAppointment
	}
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return AppointmentProposal{}, fmt.Errorf("load Mexico City timezone: %w", err)
	}

	for range 5 {
		folio, err := newFolio()
		if err != nil {
			return AppointmentProposal{}, fmt.Errorf("generate appointment folio: %w", err)
		}
		appointmentID, chargeID := uuid.New(), uuid.New()
		var snapshot AppointmentProposal
		var depositCents int64
		err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			if err := lockInstall(ctx, tx, install); err != nil {
				return fmt.Errorf("lock appointment booking: %w", err)
			}

			var service ServiceItem
			if err := tx.QueryRow(ctx, `
				SELECT id, name, minutes, price_cents
				FROM services
				WHERE install_id = $1 AND id = $2 AND active`, install, serviceID,
			).Scan(&service.ID, &service.Name, &service.Minutes, &service.PriceCents); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return fmt.Errorf("read service for appointment: %w", err)
			}
			rule, err := readRules(ctx, tx, install)
			if err != nil {
				return err
			}
			var now time.Time
			if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
				return fmt.Errorf("read appointment time: %w", err)
			}
			busy, err := busyAppointments(ctx, tx, install, startsAt, now, loc)
			if err != nil {
				return err
			}
			localDate := startsAt.In(loc)
			day := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), 0, 0, 0, 0, loc)
			free := FreeSlots(day, rule, service.Minutes, busy, now, loc)
			available := false
			for _, slot := range free {
				if startsAt.Equal(slot) {
					available = true
					break
				}
			}
			if !available {
				return ErrSlotTaken
			}
			deposit := DepositCents(service.PriceCents, rule)
			if deposit != expectedDeposit {
				return &DepositChangedError{
					PriceCents: service.PriceCents, DepositCents: deposit,
					DepositText: DepositText(deposit, rule.RefundHours),
				}
			}
			depositCents = deposit
			depositText := DepositText(deposit, rule.RefundHours)
			if _, err := tx.Exec(ctx, `
				INSERT INTO appointments (
					id, install_id, folio, service_id, service_name, minutes, price_cents,
					deposit_cents, refund_hours, deposit_text, starts_at, status, hold_until
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'held', $12)`,
				appointmentID, install, folio, service.ID, service.Name, service.Minutes, service.PriceCents,
				deposit, rule.RefundHours, depositText, startsAt, now.Add(10*time.Minute),
			); err != nil {
				return fmt.Errorf("insert appointment: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO charges (id, install_id, appointment_id, kind, source, amount_cents)
				VALUES ($1, $2, $3, 'deposit', 'customer', $4)`,
				chargeID, install, appointmentID, deposit,
			); err != nil {
				return fmt.Errorf("insert appointment deposit: %w", err)
			}
			snapshot = AppointmentProposal{Folio: folio}
			return nil
		})
		if isFolioConflict(err) {
			continue
		}
		if err != nil {
			return AppointmentProposal{}, err
		}

		localStart := startsAt.In(loc)
		proposalID, err := s.sale.Propose(ctx, sale.Proposal{
			SessionToken: pass,
			InstallID:    install,
			AmountCents:  depositCents,
			Concept:      appointmentConcept(folio, localStart),
			Metadata:     map[string]string{"charge_id": chargeID.String()},
		})
		if err != nil {
			if cleanupErr := s.removeHold(ctx, install, appointmentID, chargeID); cleanupErr != nil {
				return AppointmentProposal{}, fmt.Errorf("remove rejected appointment: %w", cleanupErr)
			}
			return AppointmentProposal{}, err
		}
		snapshot.ProposalID = proposalID
		return snapshot, nil
	}
	return AppointmentProposal{}, errors.New("could not generate a unique appointment folio")
}

func (s *Service) removeHold(ctx context.Context, install, appointmentID, chargeID uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock rejected appointment cleanup: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM charges WHERE install_id = $1 AND id = $2`, install, chargeID); err != nil {
			return fmt.Errorf("delete appointment charge: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM appointments WHERE install_id = $1 AND id = $2`, install, appointmentID); err != nil {
			return fmt.Errorf("delete rejected appointment: %w", err)
		}
		return nil
	})
}

func (s *Service) Appointment(ctx context.Context, install uuid.UUID, folio string) (AppointmentSummary, error) {
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return AppointmentSummary{}, fmt.Errorf("load Mexico City timezone: %w", err)
	}
	var appointment AppointmentSummary
	var holdActive bool
	err = s.db.QueryRow(ctx, `
		SELECT folio, service_name, starts_at, minutes, price_cents, deposit_cents, status,
		       deposit_text, status = 'held' AND hold_until > clock_timestamp()
		FROM appointments
		WHERE install_id = $1 AND upper(folio) = upper($2)`,
		install, strings.TrimSpace(folio),
	).Scan(&appointment.Folio, &appointment.ServiceName, &appointment.StartsAt,
		&appointment.Minutes, &appointment.PriceCents, &appointment.DepositCents,
		&appointment.Status, &appointment.DepositText, &holdActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return AppointmentSummary{}, ErrNotFound
	}
	if err != nil {
		return AppointmentSummary{}, fmt.Errorf("read appointment: %w", err)
	}
	localStart := appointment.StartsAt.In(loc)
	appointment.LocalDate = localStart.Format("2006-01-02")
	appointment.LocalTime = localStart.Format("15:04")
	appointment.RestCents = appointment.PriceCents - appointment.DepositCents
	appointment.StatusLabel = appointmentStatusLabel(appointment.Status, holdActive)
	return appointment, nil
}

func appointmentStatusLabel(status string, holdActive bool) string {
	switch status {
	case "held":
		if holdActive {
			return "Esperando el pago del anticipo"
		}
		return "El apartado venció"
	case "booked":
		return "Apartada"
	case "paid":
		return "Pagada"
	default:
		return "Cita no disponible"
	}
}

func (s *Service) PaymentPaid(ctx context.Context, tx pgx.Tx, paid sale.Payment) error {
	chargeID, err := uuid.Parse(paid.Metadata["charge_id"])
	if err != nil {
		s.log.Warn("payment references an invalid charge", "install_id", paid.InstallID)
		return nil
	}
	if err := lockInstall(ctx, tx, paid.InstallID); err != nil {
		return fmt.Errorf("lock paid appointment: %w", err)
	}
	var appointmentID uuid.UUID
	var kind string
	var paymentID pgtype.UUID
	err = tx.QueryRow(ctx, `
		SELECT appointment_id, kind, payment_id
		FROM charges WHERE id = $1 AND install_id = $2
		FOR UPDATE`, chargeID, paid.InstallID).Scan(&appointmentID, &kind, &paymentID)
	if errors.Is(err, pgx.ErrNoRows) {
		s.log.Warn("payment references an unknown charge", "install_id", paid.InstallID, "charge_id", chargeID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("read paid appointment charge: %w", err)
	}
	if paymentID.Valid {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE charges SET payment_id = $3, paid_at = $4
		WHERE id = $1 AND install_id = $2 AND payment_id IS NULL`,
		chargeID, paid.InstallID, paid.PaymentID, paid.PaidAt); err != nil {
		return fmt.Errorf("mark appointment charge paid: %w", err)
	}
	if kind == "rest" {
		if _, err := tx.Exec(ctx, `
			UPDATE appointments SET status = 'paid'
			WHERE install_id = $1 AND id = $2 AND status = 'booked'`,
			paid.InstallID, appointmentID); err != nil {
			return fmt.Errorf("mark appointment rest paid: %w", err)
		}
		return nil
	}
	if kind != "deposit" {
		return nil
	}

	var appointmentStatus string
	var startsAt time.Time
	var minutes int
	err = tx.QueryRow(ctx, `
		SELECT status, starts_at, minutes FROM appointments
		WHERE install_id = $1 AND id = $2 FOR UPDATE`,
		paid.InstallID, appointmentID).Scan(&appointmentStatus, &startsAt, &minutes)
	if err != nil {
		return fmt.Errorf("read paid appointment: %w", err)
	}
	if appointmentStatus != "held" {
		return nil
	}
	rule, err := readRules(ctx, tx, paid.InstallID)
	if err != nil {
		return err
	}
	var overlapping int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)
		FROM appointments
		WHERE install_id = $1 AND id <> $2
		  AND status IN ('booked', 'arrived', 'paid')
		  AND starts_at < $4
		  AND starts_at + make_interval(mins => minutes) > $3`,
		paid.InstallID, appointmentID, startsAt, startsAt.Add(time.Duration(minutes)*time.Minute),
	).Scan(&overlapping); err != nil {
		return fmt.Errorf("count overlapping paid appointments: %w", err)
	}
	_, err = tx.Exec(ctx, `
		UPDATE appointments SET status = 'booked', conflict = $3
		WHERE install_id = $1 AND id = $2 AND status = 'held'`,
		paid.InstallID, appointmentID, overlapping >= rule.Capacity)
	if err != nil {
		return fmt.Errorf("book paid appointment: %w", err)
	}
	return nil
}

func newFolio() (string, error) {
	var folio strings.Builder
	folio.WriteString("C-")
	for range 6 {
		index, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(len(folioAlphabet))))
		if err != nil {
			return "", err
		}
		folio.WriteByte(folioAlphabet[index.Int64()])
	}
	return folio.String(), nil
}

func appointmentConcept(folio string, startsAt time.Time) string {
	weekdays := [...]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"}
	return fmt.Sprintf("Anticipo %s · %s %d %02d:%02d", folio,
		weekdays[startsAt.Weekday()], startsAt.Day(), startsAt.Hour(), startsAt.Minute())
}

func isFolioConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "appointments_install_id_folio_key"
}
