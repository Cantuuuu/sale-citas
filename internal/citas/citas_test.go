package citas

import (
	"testing"
	"time"
)

func TestDepositCents(t *testing.T) {
	for _, test := range []struct {
		name  string
		price int64
		rule  Rule
		want  int64
	}{
		{"fixed", 20000, Rule{DepositKind: "fixed", DepositValue: 5000}, 5000},
		{"fixed capped at price", 3000, Rule{DepositKind: "fixed", DepositValue: 5000}, 3000},
		{"percent rounds to cents", 111, Rule{DepositKind: "percent", DepositValue: 45}, 50},
		{"percent has a one-cent minimum", 1, Rule{DepositKind: "percent", DepositValue: 10}, 1},
		{"full", 20000, Rule{DepositKind: "full"}, 20000},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := DepositCents(test.price, test.rule); got != test.want {
				t.Fatalf("DepositCents(%d, %+v) = %d, want %d", test.price, test.rule, got, test.want)
			}
		})
	}
}

func TestDepositText(t *testing.T) {
	for _, test := range []struct {
		name        string
		cents       int64
		refundHours int
		want        string
	}{
		{
			"refundable",
			5000,
			3,
			"Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
		},
		{"no refund", 5000, 0, "Anticipo de $50. Se descuenta de tu servicio. No se devuelve."},
		{"fractional peso", 5050, 24, "Anticipo de $50.50. Se descuenta de tu servicio. Si cancelas al menos 24 horas antes, te lo devuelven. Si no llegas, no se devuelve."},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := DepositText(test.cents, test.refundHours); got != test.want {
				t.Fatalf("DepositText(%d, %d) = %q, want %q", test.cents, test.refundHours, got, test.want)
			}
		})
	}
}

func TestRefundSuggestedBoundary(t *testing.T) {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	startsAt := now.Add(3 * time.Hour)
	if !refundSuggested(now, startsAt, 3) {
		t.Fatal("refund should be suggested at the exact policy boundary")
	}
	if refundSuggested(now.Add(time.Nanosecond), startsAt, 3) {
		t.Fatal("refund should not be suggested after the policy boundary")
	}
	if refundSuggested(now, startsAt, 0) {
		t.Fatal("refund should not be suggested when refunds are disabled")
	}
}

func TestFreeSlots(t *testing.T) {
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	date := func(value string) time.Time {
		t.Helper()
		parsed, err := time.ParseInLocation("2006-01-02", value, loc)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	clock := func(day, value string) time.Time {
		t.Helper()
		parsed, err := time.ParseInLocation("2006-01-02 15:04", day+" "+value, loc)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}

	for _, test := range []struct {
		name           string
		date           time.Time
		rules          Rule
		serviceMinutes int
		busy           []Interval
		now            time.Time
		want           []time.Time
	}{
		{
			name:           "closed day",
			date:           date("2026-01-04"),
			rules:          Rule{OpenDays: []int{1, 2, 3, 4, 5, 6}, OpensAt: "10:00", ClosesAt: "11:00", Capacity: 1, DaysAhead: 14},
			serviceMinutes: 30,
			now:            clock("2026-01-03", "09:00"),
		},
		{
			name:           "service may end exactly at closing",
			date:           date("2026-01-05"),
			rules:          Rule{OpenDays: []int{1}, OpensAt: "10:00", ClosesAt: "11:00", Capacity: 1, DaysAhead: 14},
			serviceMinutes: 30,
			now:            clock("2026-01-04", "09:00"),
			want:           []time.Time{clock("2026-01-05", "10:00"), clock("2026-01-05", "10:30")},
		},
		{
			name:           "one busy interval fits capacity two",
			date:           date("2026-01-05"),
			rules:          Rule{OpenDays: []int{1}, OpensAt: "10:00", ClosesAt: "11:00", Capacity: 2, DaysAhead: 14},
			serviceMinutes: 30,
			busy:           []Interval{{Start: clock("2026-01-05", "10:15"), End: clock("2026-01-05", "10:45")}},
			now:            clock("2026-01-04", "09:00"),
			want:           []time.Time{clock("2026-01-05", "10:00"), clock("2026-01-05", "10:30")},
		},
		{
			name:           "partial overlaps consume capacity",
			date:           date("2026-01-05"),
			rules:          Rule{OpenDays: []int{1}, OpensAt: "10:00", ClosesAt: "12:00", Capacity: 1, DaysAhead: 14},
			serviceMinutes: 30,
			busy:           []Interval{{Start: clock("2026-01-05", "10:15"), End: clock("2026-01-05", "10:45")}},
			now:            clock("2026-01-04", "09:00"),
			want:           []time.Time{clock("2026-01-05", "11:00"), clock("2026-01-05", "11:30")},
		},
		{
			name:           "today excludes slots at or before now",
			date:           date("2026-01-05"),
			rules:          Rule{OpenDays: []int{1}, OpensAt: "10:00", ClosesAt: "12:00", Capacity: 1, DaysAhead: 14},
			serviceMinutes: 30,
			now:            clock("2026-01-05", "10:30"),
			want:           []time.Time{clock("2026-01-05", "11:00"), clock("2026-01-05", "11:30")},
		},
		{
			name:           "days-ahead boundary is included",
			date:           date("2026-01-19"),
			rules:          Rule{OpenDays: []int{1}, OpensAt: "10:00", ClosesAt: "10:30", Capacity: 1, DaysAhead: 14},
			serviceMinutes: 30,
			now:            clock("2026-01-05", "09:00"),
			want:           []time.Time{clock("2026-01-19", "10:00")},
		},
		{
			name:           "date beyond days ahead has no slots",
			date:           date("2026-01-20"),
			rules:          Rule{OpenDays: []int{2}, OpensAt: "10:00", ClosesAt: "10:30", Capacity: 1, DaysAhead: 14},
			serviceMinutes: 30,
			now:            clock("2026-01-05", "09:00"),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := FreeSlots(test.date, test.rules, test.serviceMinutes, test.busy, test.now, loc)
			if len(got) != len(test.want) {
				t.Fatalf("FreeSlots() = %v, want %v", got, test.want)
			}
			for i := range test.want {
				if !got[i].Equal(test.want[i]) {
					t.Fatalf("FreeSlots()[%d] = %s, want %s", i, got[i], test.want[i])
				}
			}
		})
	}
}
