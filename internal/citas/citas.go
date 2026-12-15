package citas

import (
	"fmt"
	"strconv"
	"time"
)

type Rule struct {
	DepositKind  string `json:"deposit_kind"`
	DepositValue int64  `json:"deposit_value"`
	RefundHours  int    `json:"refund_hours"`
	OpenDays     []int  `json:"open_days"`
	OpensAt      string `json:"opens_at"`
	ClosesAt     string `json:"closes_at"`
	Capacity     int    `json:"capacity"`
	DaysAhead    int    `json:"days_ahead"`
}

type Interval struct {
	Start time.Time
	End   time.Time
}

func DepositCents(priceCents int64, rule Rule) int64 {
	if priceCents < 1 {
		return 0
	}
	switch rule.DepositKind {
	case "fixed":
		if rule.DepositValue < 1 {
			return 0
		}
		if rule.DepositValue > priceCents {
			return priceCents
		}
		return rule.DepositValue
	case "percent":
		if rule.DepositValue < 1 || rule.DepositValue > 100 {
			return 0
		}
		cents := (priceCents*rule.DepositValue + 50) / 100
		if cents < 1 {
			return 1
		}
		if cents > priceCents {
			return priceCents
		}
		return cents
	case "full":
		return priceCents
	default:
		return 0
	}
}

func DepositText(depositCents int64, refundHours int) string {
	amount := strconv.FormatInt(depositCents/100, 10)
	if remainder := depositCents % 100; remainder != 0 {
		amount = fmt.Sprintf("%d.%02d", depositCents/100, remainder)
	}
	text := fmt.Sprintf("Anticipo de $%s. Se descuenta de tu servicio.", amount)
	if refundHours == 0 {
		return text + " No se devuelve."
	}
	return fmt.Sprintf("%s Si cancelas al menos %d horas antes, te lo devuelven. Si no llegas, no se devuelve.", text, refundHours)
}

func FreeSlots(date time.Time, rules Rule, serviceMinutes int, busy []Interval, now time.Time, loc *time.Location) []time.Time {
	if loc == nil || serviceMinutes < 1 || serviceMinutes > 24*60 ||
		rules.Capacity < 1 || rules.Capacity > 5 || rules.DaysAhead < 0 || rules.DaysAhead > 14 {
		return nil
	}
	openMinute, ok := clockMinute(rules.OpensAt, false)
	if !ok {
		return nil
	}
	closeMinute, ok := clockMinute(rules.ClosesAt, true)
	if !ok || closeMinute <= openMinute {
		return nil
	}

	localDate := date.In(loc)
	day := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), 0, 0, 0, 0, loc)
	localNow := now.In(loc)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	if day.Before(today) || day.After(today.AddDate(0, 0, rules.DaysAhead)) || !isOpen(day, rules.OpenDays) {
		return nil
	}

	open := time.Date(day.Year(), day.Month(), day.Day(), openMinute/60, openMinute%60, 0, 0, loc)
	close := time.Date(day.Year(), day.Month(), day.Day(), closeMinute/60, closeMinute%60, 0, 0, loc)
	duration := time.Duration(serviceMinutes) * time.Minute
	slots := make([]time.Time, 0)
	for start := open; !start.Add(duration).After(close); start = start.Add(30 * time.Minute) {
		if day.Equal(today) && !start.After(localNow) {
			continue
		}
		end := start.Add(duration)
		occupied := 0
		for _, interval := range busy {
			if interval.Start.Before(end) && interval.End.After(start) {
				occupied++
			}
		}
		if occupied < rules.Capacity {
			slots = append(slots, start)
		}
	}
	return slots
}

func clockMinute(value string, allowEndOfDay bool) (int, bool) {
	if allowEndOfDay && value == "24:00" {
		return 24 * 60, true
	}
	parsed, err := time.Parse("15:04", value)
	if err != nil || parsed.Minute()%30 != 0 {
		return 0, false
	}
	return parsed.Hour()*60 + parsed.Minute(), true
}

func isOpen(date time.Time, openDays []int) bool {
	day := int(date.Weekday())
	if day == 0 {
		day = 7
	}
	for _, openDay := range openDays {
		if openDay == day {
			return true
		}
	}
	return false
}
