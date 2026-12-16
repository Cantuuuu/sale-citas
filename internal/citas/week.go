package citas

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrInvalidWeek = errors.New("invalid summary week")

type WeekSummary struct {
	Start               string             `json:"start"`
	BookedCount         int64              `json:"booked_count"`
	PaidCount           int64              `json:"paid_count"`
	NoShowCount         int64              `json:"no_show_count"`
	NoShowDepositCents  int64              `json:"no_show_deposit_cents"`
	CancelledCount      int64              `json:"cancelled_count"`
	DepositCents        int64              `json:"deposit_cents"`
	DepositOutsideCents int64              `json:"deposit_outside_cents"`
	RestSaleCents       int64              `json:"rest_sale_cents"`
	RestCashCents       int64              `json:"rest_cash_cents"`
	RefundPending       []WeekRefund       `json:"refund_pending"`
	RefundPendingCents  int64              `json:"refund_pending_cents"`
	Extras              []WeekExtraPayment `json:"extras"`
}

type WeekRefund struct {
	Folio       string `json:"folio"`
	LocalDate   string `json:"local_date"`
	AmountCents int64  `json:"amount_cents"`
}

type WeekExtraPayment struct {
	Folio       string `json:"folio"`
	LocalDate   string `json:"local_date"`
	AmountCents int64  `json:"amount_cents"`
	Kind        string `json:"kind"`
}

func (s *Service) Week(ctx context.Context, install uuid.UUID, requestedStart string) (WeekSummary, error) {
	location, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return WeekSummary{}, fmt.Errorf("load Mexico City timezone: %w", err)
	}
	now, err := appointmentNow(ctx, s.db)
	if err != nil {
		return WeekSummary{}, err
	}
	startLabel, start, end, err := weekRange(requestedStart, now, location)
	if err != nil {
		return WeekSummary{}, err
	}

	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return WeekSummary{}, fmt.Errorf("begin weekly summary: %w", err)
	}
	defer tx.Rollback(ctx)

	summary := WeekSummary{
		Start:         startLabel,
		RefundPending: make([]WeekRefund, 0),
		Extras:        make([]WeekExtraPayment, 0),
	}
	if err := tx.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE status IN ('booked', 'arrived', 'paid', 'no_show')),
			COUNT(*) FILTER (WHERE status = 'paid' OR (status IN ('booked', 'arrived') AND deposit_cents >= price_cents)),
			COUNT(*) FILTER (WHERE status = 'no_show'),
			COALESCE(SUM(deposit_cents) FILTER (WHERE status = 'no_show'), 0),
			COUNT(*) FILTER (WHERE status IN ('cancelled', 'refund_pending', 'refunded'))
		FROM appointments
		WHERE install_id = $1 AND starts_at >= $2 AND starts_at < $3`,
		install, start, end,
	).Scan(
		&summary.BookedCount,
		&summary.PaidCount,
		&summary.NoShowCount,
		&summary.NoShowDepositCents,
		&summary.CancelledCount,
	); err != nil {
		return WeekSummary{}, fmt.Errorf("read weekly appointment totals: %w", err)
	}
	if err := tx.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(amount_cents) FILTER (WHERE kind = 'deposit' AND source IN ('customer', 'team')), 0),
			COALESCE(SUM(amount_cents) FILTER (WHERE kind = 'rest' AND source IN ('customer', 'team')), 0),
			COALESCE(SUM(amount_cents) FILTER (WHERE kind = 'rest' AND source IN ('cash', 'outside')), 0),
			COALESCE(SUM(amount_cents) FILTER (WHERE kind = 'deposit' AND source = 'outside'), 0)
		FROM charges
		WHERE install_id = $1 AND NOT extra AND paid_at >= $2 AND paid_at < $3`,
		install, start, end,
	).Scan(&summary.DepositCents, &summary.RestSaleCents, &summary.RestCashCents, &summary.DepositOutsideCents); err != nil {
		return WeekSummary{}, fmt.Errorf("read weekly payment totals: %w", err)
	}
	if err := readWeekRefunds(ctx, tx, install, location, &summary); err != nil {
		return WeekSummary{}, err
	}
	if err := readWeekExtras(ctx, tx, install, start, end, location, &summary); err != nil {
		return WeekSummary{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return WeekSummary{}, fmt.Errorf("commit weekly summary: %w", err)
	}
	return summary, nil
}

func weekRange(requestedStart string, now time.Time, location *time.Location) (string, time.Time, time.Time, error) {
	localNow := now.In(location)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, location)
	currentMonday := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	start := currentMonday
	if requestedStart != "" {
		parsed, err := time.ParseInLocation("2006-01-02", requestedStart, location)
		if err != nil || parsed.Format("2006-01-02") != requestedStart {
			return "", time.Time{}, time.Time{}, ErrInvalidWeek
		}
		start = parsed
		if start.Weekday() != time.Monday || start.After(currentMonday) {
			return "", time.Time{}, time.Time{}, ErrInvalidWeek
		}
	}
	return start.Format("2006-01-02"), start, start.AddDate(0, 0, 7), nil
}

func readWeekRefunds(ctx context.Context, tx pgx.Tx, install uuid.UUID, location *time.Location, summary *WeekSummary) error {
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(deposit_cents), 0)
		FROM appointments
		WHERE install_id = $1 AND status = 'refund_pending'`,
		install).Scan(&summary.RefundPendingCents); err != nil {
		return fmt.Errorf("read pending refund total: %w", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT folio, starts_at, deposit_cents
		FROM appointments
		WHERE install_id = $1 AND status = 'refund_pending'
		ORDER BY starts_at, folio`, install)
	if err != nil {
		return fmt.Errorf("list pending refunds: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var refund WeekRefund
		var startsAt time.Time
		if err := rows.Scan(&refund.Folio, &startsAt, &refund.AmountCents); err != nil {
			return fmt.Errorf("scan pending refund: %w", err)
		}
		refund.LocalDate = startsAt.In(location).Format("2006-01-02")
		summary.RefundPending = append(summary.RefundPending, refund)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate pending refunds: %w", err)
	}
	return nil
}

func readWeekExtras(ctx context.Context, tx pgx.Tx, install uuid.UUID, start, end time.Time, location *time.Location, summary *WeekSummary) error {
	rows, err := tx.Query(ctx, `
		SELECT a.folio, c.paid_at, c.amount_cents, c.kind
		FROM charges c
		JOIN appointments a ON a.install_id = c.install_id AND a.id = c.appointment_id
		WHERE c.install_id = $1 AND c.extra AND c.paid_at >= $2 AND c.paid_at < $3
		ORDER BY c.paid_at, c.id`, install, start, end)
	if err != nil {
		return fmt.Errorf("list extra payments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var payment WeekExtraPayment
		var paidAt time.Time
		if err := rows.Scan(&payment.Folio, &paidAt, &payment.AmountCents, &payment.Kind); err != nil {
			return fmt.Errorf("scan extra payment: %w", err)
		}
		payment.LocalDate = paidAt.In(location).Format("2006-01-02")
		summary.Extras = append(summary.Extras, payment)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate extra payments: %w", err)
	}
	return nil
}
