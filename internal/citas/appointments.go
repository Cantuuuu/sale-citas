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
	RefundHours  int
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

func readBookableService(ctx context.Context, queryer citasQueryer, install, serviceID uuid.UUID) (ServiceItem, error) {
	var service ServiceItem
	err := queryer.QueryRow(ctx, `
		SELECT id, name, minutes, price_cents
		FROM services
		WHERE install_id = $1 AND id = $2 AND active`, install, serviceID,
	).Scan(&service.ID, &service.Name, &service.Minutes, &service.PriceCents)
	if errors.Is(err, pgx.ErrNoRows) {
		return ServiceItem{}, ErrNotFound
	}
	if err != nil {
		return ServiceItem{}, fmt.Errorf("read service for appointment: %w", err)
	}
	return service, nil
}

func appointmentSlotAvailable(ctx context.Context, queryer citasQueryer, install uuid.UUID, service ServiceItem, rule Rule, startsAt, now time.Time, loc *time.Location) (bool, error) {
	busy, err := busyAppointments(ctx, queryer, install, startsAt, now, loc)
	if err != nil {
		return false, err
	}
	localStart := startsAt.In(loc)
	day := time.Date(localStart.Year(), localStart.Month(), localStart.Day(), 0, 0, 0, 0, loc)
	for _, slot := range FreeSlots(day, rule, service.Minutes, busy, now, loc) {
		if startsAt.Equal(slot) {
			return true, nil
		}
	}
	return false, nil
}

func appointmentNow(ctx context.Context, queryer citasQueryer) (time.Time, error) {
	var now time.Time
	if err := queryer.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("read appointment time: %w", err)
	}
	return now, nil
}

func changedDepositQuote(service ServiceItem, rule Rule) *DepositChangedError {
	deposit := DepositCents(service.PriceCents, rule)
	return &DepositChangedError{
		PriceCents: service.PriceCents, DepositCents: deposit, RefundHours: rule.RefundHours,
		DepositText: DepositText(deposit, rule.RefundHours),
	}
}

func quoteMatches(service ServiceItem, rule Rule, price, deposit int64, refundHours int) bool {
	return service.PriceCents == price &&
		DepositCents(service.PriceCents, rule) == deposit &&
		rule.RefundHours == refundHours
}

func (s *Service) ProposeAppointment(ctx context.Context, pass string, install, serviceID uuid.UUID, startsAt time.Time, expectedPrice, expectedDeposit int64, expectedRefundHours int) (AppointmentProposal, error) {
	if install == uuid.Nil || serviceID == uuid.Nil || startsAt.IsZero() {
		return AppointmentProposal{}, ErrInvalidAppointment
	}
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return AppointmentProposal{}, fmt.Errorf("load Mexico City timezone: %w", err)
	}
	folio, err := newFolio()
	if err != nil {
		return AppointmentProposal{}, fmt.Errorf("generate appointment folio: %w", err)
	}
	appointmentID, chargeID := uuid.New(), uuid.New()

	// The hold and its charge are saved before SALE hears about them: a payment for a proposal
	// whose charge is unknown could never be matched to an appointment.
	var deposit int64
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock appointment booking: %w", err)
		}
		service, err := readBookableService(ctx, tx, install, serviceID)
		if err != nil {
			return err
		}
		rule, err := readRules(ctx, tx, install)
		if err != nil {
			return err
		}
		if !quoteMatches(service, rule, expectedPrice, expectedDeposit, expectedRefundHours) {
			return changedDepositQuote(service, rule)
		}
		now, err := appointmentNow(ctx, tx)
		if err != nil {
			return err
		}
		available, err := appointmentSlotAvailable(ctx, tx, install, service, rule, startsAt, now, loc)
		if err != nil {
			return err
		}
		if !available {
			return ErrSlotTaken
		}
		deposit = DepositCents(service.PriceCents, rule)
		if _, err := tx.Exec(ctx, `
			INSERT INTO appointments (
				id, install_id, folio, service_id, service_name, minutes, price_cents,
				deposit_cents, refund_hours, deposit_text, starts_at, status, hold_until
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'held', $12)`,
			appointmentID, install, folio, service.ID, service.Name, service.Minutes, service.PriceCents,
			deposit, rule.RefundHours, DepositText(deposit, rule.RefundHours), startsAt, now.Add(10*time.Minute),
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
		return nil
	})
	if err != nil {
		return AppointmentProposal{}, err
	}
	proposalID, err := s.sale.ProposeFrom(ctx, sale.CustomerScreen, sale.Proposal{
		SessionToken: pass,
		InstallID:    install,
		AmountCents:  deposit,
		Concept:      appointmentConcept(folio, startsAt.In(loc)),
		Metadata:     map[string]string{"charge_id": chargeID.String()},
	})
	if refused(err) {
		s.discardHold(ctx, install, appointmentID, chargeID)
	}
	if err != nil {
		return AppointmentProposal{}, err
	}
	return AppointmentProposal{Folio: folio, ProposalID: proposalID}, nil
}

// refused tells a proposal SALE turned down from one it may have registered before the answer was lost.
func refused(err error) bool {
	var rejected *sale.RejectedError
	return errors.As(err, &rejected)
}

// discardHold frees a slot whose proposal SALE refused. If this fails the hold still expires on its own.
func (s *Service) discardHold(ctx context.Context, install, appointmentID, chargeID uuid.UUID) {
	ctx = context.WithoutCancel(ctx)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM charges WHERE id = $1 AND install_id = $2 AND payment_id IS NULL`, chargeID, install); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM appointments WHERE id = $1 AND install_id = $2 AND status = 'held'`, appointmentID, install)
		return err
	})
	if err != nil {
		s.log.Error("discard a hold after SALE refused its proposal", "install_id", install, "appointment_id", appointmentID, "error", err)
	}
}

var (
	ErrRestAlreadyPaid = errors.New("appointment already paid")
	ErrRestNotBooked   = errors.New("appointment is not booked")
	ErrRestNoRemainder = errors.New("appointment has no remainder")
)

type restAppointment struct {
	Folio        string
	ServiceName  string
	Status       string
	PriceCents   int64
	DepositCents int64
}

func readRestAppointment(ctx context.Context, queryer citasQueryer, install uuid.UUID, folio string) (restAppointment, error) {
	var appointment restAppointment
	err := queryer.QueryRow(ctx, `
		SELECT folio, service_name, status, price_cents, deposit_cents
		FROM appointments
		WHERE install_id = $1 AND upper(folio) = upper($2)`,
		install, strings.TrimSpace(folio),
	).Scan(&appointment.Folio, &appointment.ServiceName, &appointment.Status,
		&appointment.PriceCents, &appointment.DepositCents)
	if errors.Is(err, pgx.ErrNoRows) {
		return restAppointment{}, ErrNotFound
	}
	if err != nil {
		return restAppointment{}, fmt.Errorf("read appointment for rest: %w", err)
	}
	return appointment, nil
}

func restStateError(appointment restAppointment) error {
	if appointment.Status == "paid" {
		return ErrRestAlreadyPaid
	}
	if appointment.Status != "booked" {
		return ErrRestNotBooked
	}
	if appointment.PriceCents <= appointment.DepositCents {
		return ErrRestNoRemainder
	}
	return nil
}

func restConcept(folio, serviceName string) string {
	prefix := "Resto " + folio + " · "
	name := []rune(serviceName)
	remaining := 40 - len([]rune(prefix))
	if len(name) > remaining {
		name = name[:remaining]
	}
	return prefix + string(name)
}

func (s *Service) ProposeRest(ctx context.Context, pass string, install uuid.UUID, folio string, screen sale.Screen) (string, error) {
	if install == uuid.Nil || folio == "" || (screen != sale.CustomerScreen && screen != sale.TeamScreen) {
		return "", ErrInvalidAppointment
	}
	chargeID := uuid.New()
	var appointment restAppointment
	// The charge is saved before SALE hears about it, so a payment can always be matched to it.
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock rest proposal: %w", err)
		}
		var err error
		if appointment, err = readRestAppointment(ctx, tx, install, folio); err != nil {
			return err
		}
		if err := restStateError(appointment); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO charges (id, install_id, appointment_id, kind, source, amount_cents)
			SELECT $1, $2, id, 'rest', $4, $5
			FROM appointments
			WHERE install_id = $2 AND upper(folio) = upper($3)`,
			chargeID, install, folio, string(screen), appointment.PriceCents-appointment.DepositCents); err != nil {
			return fmt.Errorf("insert appointment rest charge: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	proposalID, err := s.sale.ProposeFrom(ctx, screen, sale.Proposal{
		SessionToken: pass,
		InstallID:    install,
		AmountCents:  appointment.PriceCents - appointment.DepositCents,
		Concept:      restConcept(appointment.Folio, appointment.ServiceName),
		Metadata:     map[string]string{"charge_id": chargeID.String()},
	})
	if refused(err) {
		s.discardCharge(ctx, install, chargeID)
	}
	if err != nil {
		return "", err
	}
	return proposalID, nil
}

// discardCharge forgets a charge whose proposal SALE refused, so it is not mistaken for an unpaid one.
func (s *Service) discardCharge(ctx context.Context, install, chargeID uuid.UUID) {
	if _, err := s.db.Exec(context.WithoutCancel(ctx), `
		DELETE FROM charges WHERE id = $1 AND install_id = $2 AND payment_id IS NULL`, chargeID, install); err != nil {
		s.log.Error("discard a charge after SALE refused its proposal", "install_id", install, "charge_id", chargeID, "error", err)
	}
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
	case "refund_pending":
		return "Por devolver"
	case "refunded":
		return "Devuelto"
	case "cancelled":
		return "Cancelada"
	case "no_show":
		return "No llegó"
	case "arrived":
		return "Llegó"
	default:
		return "Cita no disponible"
	}
}

// EventClosedOutside is sent when the business closes a charge as paid outside SALE, for example in cash.
// SALE does not verify it, so it is not a payment.
const EventClosedOutside = "payment.closed_outside"

// EventHandlers is what this module does with each SALE event.
func (s *Service) EventHandlers() sale.Handlers {
	return sale.Handlers{sale.PaymentPaid: s.PaymentPaid, EventClosedOutside: s.PaymentClosedOutside}
}

// PaymentPaid records the SALE payment on its charge and moves the appointment forward.
func (s *Service) PaymentPaid(ctx context.Context, tx pgx.Tx, paid sale.Payment) error {
	return s.settleCharge(ctx, tx, paid, func(chargeID uuid.UUID) error {
		if _, err := tx.Exec(ctx, `
			UPDATE charges SET payment_id = $3, paid_at = $4
			WHERE id = $1 AND install_id = $2 AND paid_at IS NULL`,
			chargeID, paid.InstallID, paid.PaymentID, paid.PaidAt); err != nil {
			return fmt.Errorf("mark appointment charge paid: %w", err)
		}
		return nil
	})
}

// PaymentClosedOutside settles the charge as paid outside SALE: the appointment moves forward as with a
// payment, but the charge keeps no payment and the weekly summary shows it apart from SALE amounts.
func (s *Service) PaymentClosedOutside(ctx context.Context, tx pgx.Tx, closed sale.Payment) error {
	return s.settleCharge(ctx, tx, closed, func(chargeID uuid.UUID) error {
		if _, err := tx.Exec(ctx, `
			UPDATE charges SET source = 'outside', paid_at = $3
			WHERE id = $1 AND install_id = $2 AND paid_at IS NULL`,
			chargeID, closed.InstallID, closed.PaidAt); err != nil {
			return fmt.Errorf("mark appointment charge closed outside SALE: %w", err)
		}
		return nil
	})
}

func (s *Service) settleCharge(ctx context.Context, tx pgx.Tx, event sale.Payment, mark func(chargeID uuid.UUID) error) error {
	chargeID, err := uuid.Parse(event.Metadata["charge_id"])
	if err != nil {
		s.log.Warn("payment references an invalid charge", "install_id", event.InstallID)
		return nil
	}
	if err := lockInstall(ctx, tx, event.InstallID); err != nil {
		return fmt.Errorf("lock paid appointment: %w", err)
	}
	var appointmentID uuid.UUID
	var kind string
	var settledAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT appointment_id, kind, paid_at
		FROM charges WHERE id = $1 AND install_id = $2
		FOR UPDATE`, chargeID, event.InstallID).Scan(&appointmentID, &kind, &settledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		s.reportUnknownCharge(event, chargeID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("read paid appointment charge: %w", err)
	}
	if settledAt != nil {
		return nil
	}
	if err := mark(chargeID); err != nil {
		return err
	}
	if kind == "rest" {
		return s.settleRest(ctx, tx, event.InstallID, appointmentID, chargeID)
	}
	if kind != "deposit" {
		return nil
	}
	return s.settleDeposit(ctx, tx, event.InstallID, appointmentID, chargeID)
}

func (s *Service) settleRest(ctx context.Context, tx pgx.Tx, install, appointmentID, chargeID uuid.UUID) error {
	var appointmentStatus string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM appointments
		WHERE install_id = $1 AND id = $2 FOR UPDATE`,
		install, appointmentID).Scan(&appointmentStatus); err != nil {
		return fmt.Errorf("read appointment for rest payment: %w", err)
	}
	if appointmentStatus == "booked" {
		if _, err := tx.Exec(ctx, `
			UPDATE appointments SET status = 'paid'
			WHERE install_id = $1 AND id = $2 AND status = 'booked'`,
			install, appointmentID); err != nil {
			return fmt.Errorf("mark appointment rest paid: %w", err)
		}
		return nil
	}
	return markExtra(ctx, tx, install, chargeID, "late rest charge")
}

func (s *Service) settleDeposit(ctx context.Context, tx pgx.Tx, install, appointmentID, chargeID uuid.UUID) error {
	var appointmentStatus string
	var startsAt time.Time
	var minutes int
	err := tx.QueryRow(ctx, `
		SELECT status, starts_at, minutes FROM appointments
		WHERE install_id = $1 AND id = $2 FOR UPDATE`,
		install, appointmentID).Scan(&appointmentStatus, &startsAt, &minutes)
	if err != nil {
		return fmt.Errorf("read paid appointment: %w", err)
	}
	if appointmentStatus != "held" {
		return markExtra(ctx, tx, install, chargeID, "late deposit")
	}
	rule, err := readRules(ctx, tx, install)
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
		install, appointmentID, startsAt, startsAt.Add(time.Duration(minutes)*time.Minute),
	).Scan(&overlapping); err != nil {
		return fmt.Errorf("count overlapping paid appointments: %w", err)
	}
	_, err = tx.Exec(ctx, `
		UPDATE appointments SET status = 'booked', conflict = $3
		WHERE install_id = $1 AND id = $2 AND status = 'held'`,
		install, appointmentID, overlapping >= rule.Capacity)
	if err != nil {
		return fmt.Errorf("book paid appointment: %w", err)
	}
	return nil
}

func markExtra(ctx context.Context, tx pgx.Tx, install, chargeID uuid.UUID, what string) error {
	if _, err := tx.Exec(ctx, `UPDATE charges SET extra = true WHERE id = $1 AND install_id = $2`, chargeID, install); err != nil {
		return fmt.Errorf("mark %s extra: %w", what, err)
	}
	return nil
}

// reportUnknownCharge makes a payment with no matching charge visible to whoever runs the module: the money
// reached the business but no appointment can be tied to it. Nothing about the payer is logged.
func (s *Service) reportUnknownCharge(paid sale.Payment, chargeID uuid.UUID) {
	s.log.Error("payment references a charge this module has no row for",
		"install_id", paid.InstallID, "charge_id", chargeID, "payment_id", paid.PaymentID, "amount_cents", paid.AmountCents)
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
