package citas_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
)

type weekSummaryResponse struct {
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
	RefundPending       []weekRefundItem   `json:"refund_pending"`
	RefundPendingCents  int64              `json:"refund_pending_cents"`
	Extras              []weekExtraPayment `json:"extras"`
}

type weekRefundItem struct {
	Folio       string `json:"folio"`
	LocalDate   string `json:"local_date"`
	AmountCents int64  `json:"amount_cents"`
}

type weekExtraPayment struct {
	Folio       string `json:"folio"`
	LocalDate   string `json:"local_date"`
	AmountCents int64  `json:"amount_cents"`
	Kind        string `json:"kind"`
}

func getWeek(t *testing.T, fixture appointmentFixture, start string) (int, weekSummaryResponse) {
	t.Helper()
	path := "/settings/week"
	if start != "" {
		path += "?" + url.Values{"start": {start}}.Encode()
	}
	response := fixture.app.request(http.MethodGet, path, "")
	var summary weekSummaryResponse
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &summary); err != nil {
			t.Fatal(err)
		}
	}
	return response.Code, summary
}

func weekLocalTime(t *testing.T, date, clock string) time.Time {
	t.Helper()
	location, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	value, err := time.ParseInLocation("2006-01-02 15:04:05", date+" "+clock, location)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func setWeekAppointmentStart(t *testing.T, fixture appointmentFixture, folio string, startsAt time.Time) {
	t.Helper()
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET starts_at = $3
		WHERE install_id = $1 AND folio = $2`,
		fixture.install, folio, startsAt); err != nil {
		t.Fatal(err)
	}
}

func setWeekChargePaidAt(t *testing.T, fixture appointmentFixture, folio, kind, source string, paidAt time.Time) {
	t.Helper()
	result, err := fixture.app.db.Exec(t.Context(), `
		UPDATE charges
		SET paid_at = $5
		WHERE install_id = $1
		  AND appointment_id = (
			SELECT id FROM appointments WHERE install_id = $1 AND folio = $2
		  )
		  AND kind = $3 AND source = $4`,
		fixture.install, folio, kind, source, paidAt)
	if err != nil {
		t.Fatal(err)
	}
	if result.RowsAffected() != 1 {
		t.Fatalf("updated %d charges for %s/%s/%s", result.RowsAffected(), folio, kind, source)
	}
}

func TestWeekDefaultsToCurrentMondayAndRejectsInvalidStarts(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	location, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	var databaseNow time.Time
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT now()`).Scan(&databaseNow); err != nil {
		t.Fatal(err)
	}
	today := databaseNow.In(location)
	midnight := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location)
	monday := midnight.AddDate(0, 0, -((int(midnight.Weekday()) + 6) % 7))

	status, summary := getWeek(t, fixture, "")
	if status != http.StatusOK || summary.Start != monday.Format("2006-01-02") ||
		summary.RefundPending == nil || summary.Extras == nil {
		t.Fatalf("default week = %d %+v", status, summary)
	}
	for _, start := range []string{
		"not-a-date",
		monday.AddDate(0, 0, 1).Format("2006-01-02"),
		monday.AddDate(0, 0, 7).Format("2006-01-02"),
	} {
		if status, _ := getWeek(t, fixture, start); status != http.StatusBadRequest {
			t.Errorf("week start %q returned %d, want 400", start, status)
		}
	}
	fixture.app.signOut()
	if response := fixture.app.request(http.MethodGet, "/settings/week", ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated weekly summary = %d %s", response.Code, response.Body)
	}
}

func TestWeekCountsFullyPrepaidBookedAppointmentAsPaid(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE rules SET deposit_kind = 'full', deposit_value = 0
		WHERE install_id = $1`, fixture.install); err != nil {
		t.Fatal(err)
	}

	body, err := json.Marshal(map[string]any{
		"install_id":    fixture.install,
		"service_id":    fixture.serviceID,
		"starts_at":     fixture.startsAt,
		"price_cents":   20000,
		"deposit_cents": 20000,
		"refund_hours":  3,
	})
	if err != nil {
		t.Fatal(err)
	}
	response := fixture.app.request(http.MethodPost, "/appointments", string(body))
	var proposal appointmentProposal
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &proposal) != nil {
		t.Fatalf("book full-deposit appointment = %d %s", response.Code, response.Body)
	}
	if status := sendAppointmentPayment(
		t, fixture.app, uuid.NewString(), fixture.install, uuid.New(), fixture.chargeID(t, proposal),
	); status != http.StatusNoContent {
		t.Fatalf("full-deposit payment.paid = %d", status)
	}

	startsAt := weekLocalTime(t, "2025-03-04", "10:00:00")
	setWeekAppointmentStart(t, fixture, proposal.Folio, startsAt)
	setWeekChargePaidAt(t, fixture, proposal.Folio, "deposit", "customer", startsAt)

	var appointmentStatus string
	if err := fixture.app.db.QueryRow(t.Context(), `
		SELECT status FROM appointments WHERE install_id = $1 AND folio = $2`,
		fixture.install, proposal.Folio,
	).Scan(&appointmentStatus); err != nil {
		t.Fatal(err)
	}
	if appointmentStatus != "booked" {
		t.Fatalf("fully prepaid appointment status = %q, want booked", appointmentStatus)
	}

	status, summary := getWeek(t, fixture, "2025-03-03")
	if status != http.StatusOK || summary.BookedCount != 1 || summary.PaidCount != 1 {
		t.Fatalf("full-deposit weekly counts = %d %+v", status, summary)
	}
}

func TestWeekSummaryUsesLocalBoundariesAndIsolatesInstall(t *testing.T) {
	fixture := newAppointmentFixture(t, 5)
	weekStart := weekLocalTime(t, "2025-03-03", "00:00:00")
	weekEnd := weekStart.AddDate(0, 0, 7)
	sundayAt2359 := weekEnd.Add(-time.Minute)
	nextMondayAt0001 := weekEnd.Add(time.Minute)
	beforeWeek := weekStart.Add(-time.Minute)
	starts := []time.Time{
		weekStart.AddDate(0, 0, 1).Add(10 * time.Hour),
		weekStart.AddDate(0, 0, 2).Add(11 * time.Hour),
		weekStart.AddDate(0, 0, 3).Add(12 * time.Hour),
		weekStart.AddDate(0, 0, 4).Add(13 * time.Hour),
		weekStart.AddDate(0, 0, -3).Add(14 * time.Hour),
		weekStart.AddDate(0, 0, 5).Add(15 * time.Hour),
		weekStart.AddDate(0, 0, 6).Add(16 * time.Hour),
		weekStart.AddDate(0, 0, 6).Add(17 * time.Hour),
	}
	book := func(index int) appointmentProposal {
		t.Helper()
		proposal := fixture.bookAndPay(t, fixture.startsAt.Add(time.Duration(index)*30*time.Minute))
		setWeekAppointmentStart(t, fixture, proposal.Folio, starts[index])
		return proposal
	}

	salePaid := book(0)
	if response := fixture.requestRest(t, "/team/appointments", salePaid.Folio); response.Code != http.StatusCreated {
		t.Fatalf("propose SALE remainder = %d %s", response.Code, response.Body)
	}
	if status := sendAppointmentPayment(t, fixture.app, uuid.NewString(), fixture.install, uuid.New(), fixture.restChargeID(t, salePaid.Folio)); status != http.StatusNoContent {
		t.Fatalf("SALE remainder payment.paid = %d", status)
	}
	setWeekChargePaidAt(t, fixture, salePaid.Folio, "deposit", "customer", weekStart)
	setWeekChargePaidAt(t, fixture, salePaid.Folio, "rest", "team", sundayAt2359)

	cashPaid := book(1)
	if response := fixture.requestRest(t, "/team/appointments", cashPaid.Folio); response.Code != http.StatusCreated {
		t.Fatalf("propose cash remainder = %d %s", response.Code, response.Body)
	}
	extraChargeID := fixture.restChargeID(t, cashPaid.Folio)
	cashAppointmentID := agendaAppointmentID(t, fixture, cashPaid)
	if response := fixture.app.request(http.MethodPost,
		"/settings/appointments/"+cashAppointmentID.String()+"/cash", `{"amount_cents":15000}`); response.Code != http.StatusNoContent {
		t.Fatalf("record cash remainder = %d %s", response.Code, response.Body)
	}
	if status := sendAppointmentPayment(t, fixture.app, uuid.NewString(), fixture.install, uuid.New(), extraChargeID); status != http.StatusNoContent {
		t.Fatalf("late remainder payment.paid = %d", status)
	}
	setWeekChargePaidAt(t, fixture, cashPaid.Folio, "deposit", "customer", nextMondayAt0001)
	setWeekChargePaidAt(t, fixture, cashPaid.Folio, "rest", "cash", sundayAt2359)
	setWeekChargePaidAt(t, fixture, cashPaid.Folio, "rest", "team", sundayAt2359)

	noShow := book(2)
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET status = 'no_show'
		WHERE install_id = $1 AND folio = $2`, fixture.install, noShow.Folio); err != nil {
		t.Fatal(err)
	}
	setWeekChargePaidAt(t, fixture, noShow.Folio, "deposit", "customer", beforeWeek)

	cancelled := book(3)
	cancelledID := agendaAppointmentID(t, fixture, cancelled)
	if response := fixture.app.request(http.MethodPost,
		"/settings/appointments/"+cancelledID.String()+"/cancel", `{"refund":false}`); response.Code != http.StatusNoContent {
		t.Fatalf("cancel appointment = %d %s", response.Code, response.Body)
	}
	setWeekChargePaidAt(t, fixture, cancelled.Folio, "deposit", "customer", sundayAt2359)

	refundPending := book(4)
	refundPendingID := agendaAppointmentID(t, fixture, refundPending)
	if response := fixture.app.request(http.MethodPost,
		"/settings/appointments/"+refundPendingID.String()+"/cancel", `{"refund":true}`); response.Code != http.StatusNoContent {
		t.Fatalf("cancel for refund = %d %s", response.Code, response.Body)
	}
	setWeekChargePaidAt(t, fixture, refundPending.Folio, "deposit", "customer", beforeWeek)

	refunded := book(5)
	refundedID := agendaAppointmentID(t, fixture, refunded)
	if response := fixture.app.request(http.MethodPost,
		"/settings/appointments/"+refundedID.String()+"/cancel", `{"refund":true}`); response.Code != http.StatusNoContent {
		t.Fatalf("cancel before refund = %d %s", response.Code, response.Body)
	}
	if response := fixture.app.request(http.MethodPost,
		"/settings/appointments/"+refundedID.String()+"/refunded", ""); response.Code != http.StatusNoContent {
		t.Fatalf("mark refunded = %d %s", response.Code, response.Body)
	}
	setWeekChargePaidAt(t, fixture, refunded.Folio, "deposit", "customer", sundayAt2359)

	booked := book(6)
	setWeekChargePaidAt(t, fixture, booked.Folio, "deposit", "customer", weekStart.Add(time.Minute))
	arrived := book(7)
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET status = 'arrived'
		WHERE install_id = $1 AND folio = $2`, fixture.install, arrived.Folio); err != nil {
		t.Fatal(err)
	}
	setWeekChargePaidAt(t, fixture, arrived.Folio, "deposit", "customer", weekStart.Add(2*time.Minute))

	status, summary := getWeek(t, fixture, "2025-03-03")
	if status != http.StatusOK {
		t.Fatalf("weekly summary = %d", status)
	}
	if summary.Start != "2025-03-03" || summary.BookedCount != 5 || summary.PaidCount != 2 ||
		summary.NoShowCount != 1 || summary.NoShowDepositCents != 5000 || summary.CancelledCount != 2 ||
		summary.DepositCents != 25000 || summary.RestSaleCents != 15000 || summary.RestCashCents != 15000 ||
		summary.RefundPendingCents != 5000 || len(summary.RefundPending) != 1 ||
		summary.RefundPending[0].Folio != refundPending.Folio ||
		summary.RefundPending[0].LocalDate != starts[4].Format("2006-01-02") ||
		summary.RefundPending[0].AmountCents != 5000 || len(summary.Extras) != 1 ||
		summary.Extras[0].Folio != cashPaid.Folio ||
		summary.Extras[0].LocalDate != "2025-03-09" ||
		summary.Extras[0].AmountCents != 15000 || summary.Extras[0].Kind != "rest" {
		t.Fatalf("weekly summary = %+v", summary)
	}

	fixture.app.merchant(uuid.New())
	status, otherSummary := getWeek(t, fixture, "2025-03-03")
	if status != http.StatusOK || otherSummary.BookedCount != 0 || otherSummary.PaidCount != 0 ||
		otherSummary.NoShowCount != 0 || otherSummary.NoShowDepositCents != 0 ||
		otherSummary.CancelledCount != 0 || otherSummary.DepositCents != 0 ||
		otherSummary.RestSaleCents != 0 || otherSummary.RestCashCents != 0 ||
		otherSummary.RefundPendingCents != 0 || len(otherSummary.RefundPending) != 0 ||
		len(otherSummary.Extras) != 0 {
		t.Fatalf("other install weekly summary = %d %+v", status, otherSummary)
	}
}
