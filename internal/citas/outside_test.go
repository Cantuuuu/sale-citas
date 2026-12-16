package citas_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"modulo/internal/citas"
	"modulo/kit/sale"
	"modulo/kit/saletest"
)

func sendClosedOutside(t *testing.T, app *testApp, eventID string, install, chargeID uuid.UUID) int {
	t.Helper()
	return saletest.SendEvent(t, app.events, eventID, citas.EventClosedOutside, sale.Payment{
		InstallID: install,
		PaymentID: uuid.New(),
		Metadata:  map[string]string{"charge_id": chargeID.String()},
	})
}

type chargeRow struct {
	Source    string
	PaymentID *uuid.UUID
	PaidAt    *time.Time
	Extra     bool
}

func (f appointmentFixture) charge(t *testing.T, id uuid.UUID) chargeRow {
	t.Helper()
	var row chargeRow
	if err := f.app.db.QueryRow(t.Context(), `
		SELECT source, payment_id, paid_at, extra FROM charges WHERE id = $1`, id,
	).Scan(&row.Source, &row.PaymentID, &row.PaidAt, &row.Extra); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestDepositClosedOutsideBooksTheAppointmentAsNotPaidThroughSALE(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	chargeID := fixture.chargeID(t, proposal)
	for _, eventID := range []string{"evt_outside_1", "evt_outside_1", "evt_outside_2"} {
		if status := sendClosedOutside(t, fixture.app, eventID, fixture.install, chargeID); status != http.StatusNoContent {
			t.Fatalf("payment.closed_outside = %d", status)
		}
	}
	if status, conflict := fixture.status(t, proposal.Folio); status != "booked" || conflict {
		t.Fatalf("appointment = %s, conflict %v; want booked", status, conflict)
	}
	charge := fixture.charge(t, chargeID)
	if charge.Source != "outside" || charge.PaymentID != nil || charge.PaidAt == nil || charge.Extra {
		t.Fatalf("charge = %+v, want settled outside SALE without a payment", charge)
	}
}

func TestLateDepositClosedOutsideStillBooksAfterTheHoldExpired(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	fixture.setHoldExpired(t, proposal.Folio)
	if status := sendClosedOutside(t, fixture.app, "evt_outside_late", fixture.install, fixture.chargeID(t, proposal)); status != http.StatusNoContent {
		t.Fatalf("payment.closed_outside = %d", status)
	}
	if status, _ := fixture.status(t, proposal.Folio); status != "booked" {
		t.Fatalf("appointment = %s, want booked", status)
	}
}

func TestRestClosedOutsideMarksTheAppointmentPaid(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	if response := fixture.requestRest(t, "/team/appointments", proposal.Folio); response.Code != http.StatusCreated {
		t.Fatalf("propose rest = %d %s", response.Code, response.Body)
	}
	restID := fixture.restChargeID(t, proposal.Folio)
	for _, eventID := range []string{"evt_outside_rest", "evt_outside_rest_again"} {
		if status := sendClosedOutside(t, fixture.app, eventID, fixture.install, restID); status != http.StatusNoContent {
			t.Fatalf("payment.closed_outside = %d", status)
		}
	}
	if status, _ := fixture.status(t, proposal.Folio); status != "paid" {
		t.Fatalf("appointment = %s, want paid", status)
	}
	if charge := fixture.charge(t, restID); charge.Source != "outside" || charge.PaymentID != nil || charge.PaidAt == nil || charge.Extra {
		t.Fatalf("rest charge = %+v", charge)
	}
}

func TestClosedOutsideAfterTheAppointmentChangedIsAnExtra(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	chargeID := fixture.chargeID(t, proposal)
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET status = 'cancelled' WHERE install_id = $1 AND folio = $2`,
		fixture.install, proposal.Folio); err != nil {
		t.Fatal(err)
	}
	if status := sendClosedOutside(t, fixture.app, "evt_outside_cancelled", fixture.install, chargeID); status != http.StatusNoContent {
		t.Fatalf("payment.closed_outside = %d", status)
	}
	if status, _ := fixture.status(t, proposal.Folio); status != "cancelled" {
		t.Fatalf("appointment = %s, want it left cancelled", status)
	}
	if charge := fixture.charge(t, chargeID); charge.Source != "outside" || !charge.Extra {
		t.Fatalf("charge = %+v, want an outside extra", charge)
	}
}

func TestClosedOutsideStaysWithinItsInstall(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	chargeID := fixture.chargeID(t, proposal)
	if status := sendClosedOutside(t, fixture.app, "evt_outside_other", uuid.New(), chargeID); status != http.StatusNoContent {
		t.Fatalf("payment.closed_outside = %d", status)
	}
	if status, _ := fixture.status(t, proposal.Folio); status != "held" {
		t.Fatalf("another install's event moved the appointment to %s", status)
	}
	if charge := fixture.charge(t, chargeID); charge.Source != "customer" || charge.PaidAt != nil {
		t.Fatalf("another install's event changed the charge: %+v", charge)
	}
}

func TestWeekShowsChargesClosedOutsideApartFromSALE(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	if status := sendClosedOutside(t, fixture.app, "evt_outside_week_deposit", fixture.install, fixture.chargeID(t, proposal)); status != http.StatusNoContent {
		t.Fatalf("deposit closed outside = %d", status)
	}
	if response := fixture.requestRest(t, "/appointments", proposal.Folio); response.Code != http.StatusCreated {
		t.Fatalf("propose rest = %d %s", response.Code, response.Body)
	}
	if status := sendClosedOutside(t, fixture.app, "evt_outside_week_rest", fixture.install, fixture.restChargeID(t, proposal.Folio)); status != http.StatusNoContent {
		t.Fatalf("rest closed outside = %d", status)
	}
	code, week := getWeek(t, fixture, "")
	if code != http.StatusOK {
		t.Fatalf("week = %d", code)
	}
	if week.DepositCents != 0 || week.RestSaleCents != 0 || week.DepositOutsideCents != 5000 || week.RestCashCents != 15000 {
		t.Fatalf("week = deposit %d, rest SALE %d, deposit outside %d, rest cash %d; want 0, 0, 5000, 15000",
			week.DepositCents, week.RestSaleCents, week.DepositOutsideCents, week.RestCashCents)
	}
}
