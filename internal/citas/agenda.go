package citas

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrAppointmentNotRefundPending = errors.New("appointment is not awaiting a refund")
	ErrAppointmentNotStarted       = errors.New("appointment has not started")
)

type AgendaAppointment struct {
	ID              uuid.UUID `json:"id"`
	Folio           string    `json:"folio"`
	StartsAt        time.Time `json:"starts_at"`
	LocalDate       string    `json:"local_date"`
	LocalTime       string    `json:"local_time"`
	ServiceName     string    `json:"service_name"`
	Status          string    `json:"status"`
	StatusLabel     string    `json:"status_label"`
	DepositCents    int64     `json:"deposit_cents"`
	RestCents       int64     `json:"rest_cents"`
	Conflict        bool      `json:"conflict"`
	RefundSuggested bool      `json:"refund_suggested"`
}

type Agenda struct {
	Date         string              `json:"date"`
	Appointments []AgendaAppointment `json:"appointments"`
	ToRearrange  []AgendaAppointment `json:"to_rearrange"`
}

type CashAmountChangedError struct {
	AmountCents int64
}

func (e *CashAmountChangedError) Error() string {
	return "appointment remainder changed"
}

func refundSuggested(now, startsAt time.Time, refundHours int) bool {
	if refundHours <= 0 {
		return false
	}
	boundary := startsAt.Add(-time.Duration(refundHours) * time.Hour)
	return !now.After(boundary)
}

func (s *Service) Agenda(ctx context.Context, install uuid.UUID, date string) (Agenda, error) {
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return Agenda{}, fmt.Errorf("load Mexico City timezone: %w", err)
	}
	now, err := appointmentNow(ctx, s.db)
	if err != nil {
		return Agenda{}, err
	}
	if date == "" {
		date = now.In(loc).Format("2006-01-02")
	}
	localDate, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil {
		return Agenda{}, ErrInvalidDate
	}
	date = localDate.Format("2006-01-02")
	start := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)

	appointments, err := readAgendaAppointments(ctx, s.db, install, now, loc, start, end)
	if err != nil {
		return Agenda{}, err
	}
	toRearrange, err := readConflictedAppointments(ctx, s.db, install, now, loc)
	if err != nil {
		return Agenda{}, err
	}
	return Agenda{Date: date, Appointments: appointments, ToRearrange: toRearrange}, nil
}

func readAgendaAppointments(ctx context.Context, queryer citasQueryer, install uuid.UUID, now time.Time, loc *time.Location, start, end time.Time) ([]AgendaAppointment, error) {
	rows, err := queryer.Query(ctx, `
		SELECT id, folio, service_name, starts_at, status, price_cents, deposit_cents,
		       refund_hours, conflict
		FROM appointments
		WHERE install_id = $1 AND starts_at >= $2 AND starts_at < $3
		  AND (status <> 'held' OR hold_until > $4)
		ORDER BY starts_at, folio`,
		install, start, end, now)
	if err != nil {
		return nil, fmt.Errorf("read agenda appointments: %w", err)
	}
	defer rows.Close()
	return scanAgendaAppointments(rows, now, loc)
}

func readConflictedAppointments(ctx context.Context, queryer citasQueryer, install uuid.UUID, now time.Time, loc *time.Location) ([]AgendaAppointment, error) {
	rows, err := queryer.Query(ctx, `
		SELECT id, folio, service_name, starts_at, status, price_cents, deposit_cents,
		       refund_hours, conflict
		FROM appointments
		WHERE install_id = $1 AND status IN ('booked', 'paid') AND conflict AND starts_at > $2
		ORDER BY starts_at, folio`,
		install, now)
	if err != nil {
		return nil, fmt.Errorf("read conflicted appointments: %w", err)
	}
	defer rows.Close()
	return scanAgendaAppointments(rows, now, loc)
}

func scanAgendaAppointments(rows pgx.Rows, now time.Time, loc *time.Location) ([]AgendaAppointment, error) {
	appointments := make([]AgendaAppointment, 0)
	for rows.Next() {
		var appointment AgendaAppointment
		var startsAt time.Time
		var status string
		var priceCents, depositCents int64
		var refundHours int
		var conflict bool
		if err := rows.Scan(
			&appointment.ID, &appointment.Folio, &appointment.ServiceName, &startsAt, &status,
			&priceCents, &depositCents, &refundHours, &conflict,
		); err != nil {
			return nil, fmt.Errorf("scan agenda appointment: %w", err)
		}
		localStart := startsAt.In(loc)
		appointment.StartsAt = startsAt
		appointment.LocalDate = localStart.Format("2006-01-02")
		appointment.LocalTime = localStart.Format("15:04")
		appointment.Status = status
		appointment.StatusLabel = appointmentStatusLabel(status, status == "held")
		appointment.DepositCents = depositCents
		appointment.RestCents = priceCents - depositCents
		appointment.Conflict = conflict
		appointment.RefundSuggested = refundSuggested(now, startsAt, refundHours)
		appointments = append(appointments, appointment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read agenda appointments: %w", err)
	}
	return appointments, nil
}

func readAppointmentForAction(ctx context.Context, tx pgx.Tx, install, appointmentID uuid.UUID) (string, time.Time, int64, int64, error) {
	var status string
	var startsAt time.Time
	var priceCents, depositCents int64
	err := tx.QueryRow(ctx, `
		SELECT status, starts_at, price_cents, deposit_cents
		FROM appointments
		WHERE install_id = $1 AND id = $2
		FOR UPDATE`,
		install, appointmentID,
	).Scan(&status, &startsAt, &priceCents, &depositCents)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, 0, 0, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, 0, 0, fmt.Errorf("read appointment for action: %w", err)
	}
	return status, startsAt, priceCents, depositCents, nil
}

func (s *Service) CancelAppointment(ctx context.Context, install, appointmentID uuid.UUID, refund bool) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock appointment cancellation: %w", err)
		}
		status, _, _, _, err := readAppointmentForAction(ctx, tx, install, appointmentID)
		if err != nil {
			return err
		}
		if status != "booked" {
			return ErrRestNotBooked
		}
		newStatus := "cancelled"
		if refund {
			newStatus = "refund_pending"
		}
		if _, err := tx.Exec(ctx, `
			UPDATE appointments SET status = $3, conflict = false
			WHERE install_id = $1 AND id = $2`,
			install, appointmentID, newStatus); err != nil {
			return fmt.Errorf("cancel appointment: %w", err)
		}
		return nil
	})
}

func (s *Service) MarkAppointmentRefunded(ctx context.Context, install, appointmentID uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock appointment refund: %w", err)
		}
		status, _, _, _, err := readAppointmentForAction(ctx, tx, install, appointmentID)
		if err != nil {
			return err
		}
		if status != "refund_pending" {
			return ErrAppointmentNotRefundPending
		}
		if _, err := tx.Exec(ctx, `
			UPDATE appointments SET status = 'refunded'
			WHERE install_id = $1 AND id = $2`,
			install, appointmentID); err != nil {
			return fmt.Errorf("mark appointment refunded: %w", err)
		}
		return nil
	})
}

func (s *Service) MarkAppointmentNoShow(ctx context.Context, install, appointmentID uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock appointment no-show: %w", err)
		}
		status, startsAt, _, _, err := readAppointmentForAction(ctx, tx, install, appointmentID)
		if err != nil {
			return err
		}
		if status != "booked" {
			return ErrRestNotBooked
		}
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return fmt.Errorf("read time for appointment no-show: %w", err)
		}
		if startsAt.After(now) {
			return ErrAppointmentNotStarted
		}
		if _, err := tx.Exec(ctx, `
			UPDATE appointments SET status = 'no_show', conflict = false
			WHERE install_id = $1 AND id = $2`,
			install, appointmentID); err != nil {
			return fmt.Errorf("mark appointment no-show: %w", err)
		}
		return nil
	})
}

func (s *Service) RecordAppointmentCash(ctx context.Context, install, appointmentID uuid.UUID, amountCents int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock appointment cash: %w", err)
		}
		status, _, priceCents, depositCents, err := readAppointmentForAction(ctx, tx, install, appointmentID)
		if err != nil {
			return err
		}
		if status != "booked" {
			return ErrRestNotBooked
		}
		remainder := priceCents - depositCents
		if remainder <= 0 {
			return ErrRestNoRemainder
		}
		if amountCents != remainder {
			return &CashAmountChangedError{AmountCents: remainder}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE appointments SET status = 'paid'
			WHERE install_id = $1 AND id = $2`,
			install, appointmentID); err != nil {
			return fmt.Errorf("mark appointment paid in cash: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO charges (id, install_id, appointment_id, kind, source, amount_cents, paid_at)
			VALUES ($1, $2, $3, 'rest', 'cash', $4, now())`,
			uuid.New(), install, appointmentID, remainder); err != nil {
			return fmt.Errorf("record appointment cash: %w", err)
		}
		return nil
	})
}
