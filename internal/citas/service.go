package citas

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/kit/sale"
)

const (
	maxServices     = 50
	minPriceCents   = 100
	maxPriceCents   = 2_000_000
	maxDepositCents = 500_000
)

var (
	ErrInvalidService = errors.New("invalid service")
	ErrInvalidRule    = errors.New("invalid rules")
	ErrServiceLimit   = errors.New("service limit reached")
	ErrNotFound       = errors.New("not found")
	ErrInvalidDate    = errors.New("invalid date")
)

type Service struct {
	db      *pgxpool.Pool
	sale    *sale.Client
	origins sale.Origins
	log     *slog.Logger
}

type ServiceItem struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Minutes    int       `json:"minutes"`
	PriceCents int64     `json:"price_cents"`
	Active     bool      `json:"active"`
}

type CatalogService struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Minutes      int       `json:"minutes"`
	PriceCents   int64     `json:"price_cents"`
	DepositCents int64     `json:"deposit_cents"`
	DepositText  string    `json:"deposit_text"`
}

type Catalog struct {
	Services []CatalogService `json:"services"`
	OpenDays []string         `json:"open_days"`
}

func New(db *pgxpool.Pool, client *sale.Client, origins sale.Origins, log *slog.Logger) *Service {
	return &Service{db: db, sale: client, origins: origins, log: log}
}

func defaultRule() Rule {
	return Rule{
		DepositKind:  "fixed",
		DepositValue: 5000,
		RefundHours:  3,
		OpenDays:     []int{1, 2, 3, 4, 5, 6},
		OpensAt:      "10:00",
		ClosesAt:     "19:00",
		Capacity:     1,
		DaysAhead:    14,
	}
}

func (s *Service) ListServices(ctx context.Context, install uuid.UUID, activeOnly bool) ([]ServiceItem, error) {
	query := `
		SELECT id, name, minutes, price_cents, active
		FROM services
		WHERE install_id = $1`
	if activeOnly {
		query += " AND active"
	}
	query += " ORDER BY name, id"
	rows, err := s.db.Query(ctx, query, install)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	defer rows.Close()
	services := make([]ServiceItem, 0)
	for rows.Next() {
		var service ServiceItem
		if err := rows.Scan(&service.ID, &service.Name, &service.Minutes, &service.PriceCents, &service.Active); err != nil {
			return nil, fmt.Errorf("scan service: %w", err)
		}
		services = append(services, service)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	return services, nil
}

func (s *Service) AddService(ctx context.Context, install uuid.UUID, service ServiceItem) (uuid.UUID, error) {
	name, err := normalizeService(service)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock service insert: %w", err)
		}
		var active int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM services WHERE install_id = $1 AND active`, install).Scan(&active); err != nil {
			return fmt.Errorf("count active services: %w", err)
		}
		if active >= maxServices {
			return ErrServiceLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO services (id, install_id, name, minutes, price_cents)
			VALUES ($1, $2, $3, $4, $5)`, id, install, name, service.Minutes, service.PriceCents); err != nil {
			return fmt.Errorf("insert service: %w", err)
		}
		return nil
	})
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

func (s *Service) UpdateService(ctx context.Context, install, id uuid.UUID, service ServiceItem) error {
	name, err := normalizeService(service)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := lockInstall(ctx, tx, install); err != nil {
			return fmt.Errorf("lock service update: %w", err)
		}
		var active bool
		err := tx.QueryRow(ctx, `SELECT active FROM services WHERE install_id = $1 AND id = $2 FOR UPDATE`, install, id).Scan(&active)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read service: %w", err)
		}
		if service.Active && !active {
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM services WHERE install_id = $1 AND active`, install).Scan(&count); err != nil {
				return fmt.Errorf("count active services: %w", err)
			}
			if count >= maxServices {
				return ErrServiceLimit
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE services
			SET name = $3, minutes = $4, price_cents = $5, active = $6
			WHERE install_id = $1 AND id = $2`,
			install, id, name, service.Minutes, service.PriceCents, service.Active); err != nil {
			return fmt.Errorf("update service: %w", err)
		}
		return nil
	})
}

func (s *Service) DeactivateService(ctx context.Context, install, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `UPDATE services SET active = false WHERE install_id = $1 AND id = $2`, install, id)
	if err != nil {
		return fmt.Errorf("deactivate service: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) Rules(ctx context.Context, install uuid.UUID) (Rule, error) {
	var rule Rule
	err := s.db.QueryRow(ctx, `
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

func (s *Service) SetRules(ctx context.Context, install uuid.UUID, rule Rule) error {
	if err := validateRule(rule); err != nil {
		return err
	}
	rule.OpenDays = slices.Clone(rule.OpenDays)
	if rule.OpenDays == nil {
		rule.OpenDays = make([]int, 0)
	}
	slices.Sort(rule.OpenDays)
	_, err := s.db.Exec(ctx, `
		INSERT INTO rules (
			install_id, deposit_kind, deposit_value, refund_hours, open_days,
			opens_at, closes_at, capacity, days_ahead
		) VALUES ($1, $2, $3, $4, $5, $6::time, $7::time, $8, $9)
		ON CONFLICT (install_id) DO UPDATE SET
			deposit_kind = excluded.deposit_kind,
			deposit_value = excluded.deposit_value,
			refund_hours = excluded.refund_hours,
			open_days = excluded.open_days,
			opens_at = excluded.opens_at,
			closes_at = excluded.closes_at,
			capacity = excluded.capacity,
			days_ahead = excluded.days_ahead`,
		install, rule.DepositKind, rule.DepositValue, rule.RefundHours, rule.OpenDays,
		rule.OpensAt, rule.ClosesAt, rule.Capacity, rule.DaysAhead)
	if err != nil {
		return fmt.Errorf("save rules: %w", err)
	}
	return nil
}

func (s *Service) Preview(ctx context.Context, install, serviceID uuid.UUID, kind string, value int64, refundHours int) (int64, string, error) {
	price, err := s.servicePrice(ctx, install, serviceID)
	if err != nil {
		return 0, "", err
	}
	rule := Rule{DepositKind: kind, DepositValue: value, RefundHours: refundHours}
	if !validDepositRule(rule) || (refundHours != 0 && refundHours != 3 && refundHours != 24) {
		return 0, "", ErrInvalidRule
	}
	deposit := DepositCents(price, rule)
	return deposit, DepositText(deposit, refundHours), nil
}

func (s *Service) PublicCatalog(ctx context.Context, install uuid.UUID) (Catalog, error) {
	services, err := s.ListServices(ctx, install, true)
	if err != nil {
		return Catalog{}, err
	}
	rule, err := s.Rules(ctx, install)
	if err != nil {
		return Catalog{}, err
	}
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return Catalog{}, fmt.Errorf("load Mexico City timezone: %w", err)
	}
	var now time.Time
	if err := s.db.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		return Catalog{}, fmt.Errorf("read database time: %w", err)
	}
	catalog := Catalog{
		Services: make([]CatalogService, 0, len(services)),
		OpenDays: upcomingOpenDays(now, rule, loc),
	}
	for _, service := range services {
		deposit := DepositCents(service.PriceCents, rule)
		catalog.Services = append(catalog.Services, CatalogService{
			ID: service.ID, Name: service.Name, Minutes: service.Minutes,
			PriceCents: service.PriceCents, DepositCents: deposit,
			DepositText: DepositText(deposit, rule.RefundHours),
		})
	}
	return catalog, nil
}

func (s *Service) Slots(ctx context.Context, install, serviceID uuid.UUID, date string) ([]time.Time, error) {
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return nil, fmt.Errorf("load Mexico City timezone: %w", err)
	}
	day, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil {
		return nil, ErrInvalidDate
	}
	var serviceMinutes int
	err = s.db.QueryRow(ctx, `
		SELECT minutes FROM services
		WHERE install_id = $1 AND id = $2 AND active`, install, serviceID).Scan(&serviceMinutes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read service for slots: %w", err)
	}
	rule, err := s.Rules(ctx, install)
	if err != nil {
		return nil, err
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	var now time.Time
	if err := s.db.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		return nil, fmt.Errorf("read database time: %w", err)
	}
	rows, err := s.db.Query(ctx, `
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
	return FreeSlots(day, rule, serviceMinutes, busy, now, loc), nil
}

func (s *Service) servicePrice(ctx context.Context, install, id uuid.UUID) (int64, error) {
	var cents int64
	err := s.db.QueryRow(ctx, `SELECT price_cents FROM services WHERE install_id = $1 AND id = $2 AND active`, install, id).Scan(&cents)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("read service price: %w", err)
	}
	return cents, nil
}

func normalizeService(service ServiceItem) (string, error) {
	name := strings.TrimSpace(service.Name)
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 40 ||
		!slices.Contains([]int{15, 30, 45, 60, 90, 120, 180}, service.Minutes) ||
		service.PriceCents < minPriceCents || service.PriceCents > maxPriceCents {
		return "", ErrInvalidService
	}
	return name, nil
}

func validateRule(rule Rule) error {
	if !validDepositRule(rule) || (rule.RefundHours != 0 && rule.RefundHours != 3 && rule.RefundHours != 24) ||
		len(rule.OpenDays) > 7 || rule.Capacity < 1 || rule.Capacity > 5 ||
		rule.DaysAhead < 0 || rule.DaysAhead > 14 {
		return ErrInvalidRule
	}
	seen := make(map[int]struct{}, len(rule.OpenDays))
	for _, day := range rule.OpenDays {
		if day < 1 || day > 7 {
			return ErrInvalidRule
		}
		if _, exists := seen[day]; exists {
			return ErrInvalidRule
		}
		seen[day] = struct{}{}
	}
	open, ok := clockMinute(rule.OpensAt, false)
	if !ok {
		return ErrInvalidRule
	}
	close, ok := clockMinute(rule.ClosesAt, true)
	if !ok || open >= close {
		return ErrInvalidRule
	}
	return nil
}

func validDepositRule(rule Rule) bool {
	switch rule.DepositKind {
	case "fixed":
		return rule.DepositValue >= minPriceCents && rule.DepositValue <= maxDepositCents
	case "percent":
		return rule.DepositValue >= 10 && rule.DepositValue <= 100
	case "full":
		return rule.DepositValue == 0
	default:
		return false
	}
}

func lockInstall(ctx context.Context, tx pgx.Tx, install uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, install)
	return err
}

func upcomingOpenDays(now time.Time, rule Rule, loc *time.Location) []string {
	localNow := now.In(loc)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	days := make([]string, 0)
	for offset := 0; offset <= rule.DaysAhead; offset++ {
		day := today.AddDate(0, 0, offset)
		if isOpen(day, rule.OpenDays) {
			days = append(days, day.Format("2006-01-02"))
		}
	}
	return days
}
