package citas_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
)

type agendaItem struct {
	ID              uuid.UUID `json:"id"`
	Folio           string    `json:"folio"`
	ServiceName     string    `json:"service_name"`
	LocalDate       string    `json:"local_date"`
	LocalTime       string    `json:"local_time"`
	Status          string    `json:"status"`
	StatusLabel     string    `json:"status_label"`
	DepositCents    int64     `json:"deposit_cents"`
	RestCents       int64     `json:"rest_cents"`
	Conflict        bool      `json:"conflict"`
	RefundSuggested bool      `json:"refund_suggested"`
}

type agendaResponse struct {
	Date         string       `json:"date"`
	Appointments []agendaItem `json:"appointments"`
	ToRearrange  []agendaItem `json:"to_rearrange"`
}

func agendaAppointmentID(t *testing.T, fixture appointmentFixture, proposal appointmentProposal) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := fixture.app.db.QueryRow(t.Context(), `
		SELECT id FROM appointments WHERE install_id = $1 AND folio = $2`,
		fixture.install, proposal.Folio).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func appointmentAgendaDate(t *testing.T, startsAt time.Time) string {
	t.Helper()
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	return startsAt.In(loc).Format("2006-01-02")
}

func getAgenda(t *testing.T, fixture appointmentFixture, date string) (int, agendaResponse) {
	t.Helper()
	path := "/settings/agenda"
	if date != "" {
		path += "?" + url.Values{"date": {date}}.Encode()
	}
	response := fixture.app.request(http.MethodGet, path, "")
	var agenda agendaResponse
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &agenda); err != nil {
			t.Fatal(err)
		}
	}
	return response.Code, agenda
}

func TestAgendaDefaultsToMexicoCityTodayAndRejectsInvalidDate(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	status, agenda := getAgenda(t, fixture, "")
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK || agenda.Date != time.Now().In(loc).Format("2006-01-02") ||
		agenda.Appointments == nil || agenda.ToRearrange == nil {
		t.Fatalf("default agenda = %d %+v", status, agenda)
	}
	if response := fixture.app.request(http.MethodGet, "/settings/agenda?date=not-a-date", ""); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid agenda date = %d %s", response.Code, response.Body)
	}
	fixture.app.signOut()
	if response := fixture.app.request(http.MethodGet, "/settings/agenda", ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated agenda = %d %s", response.Code, response.Body)
	}
}

func TestAgendaFiltersExpiredHoldsAndListsFutureConflicts(t *testing.T) {
	fixture := newAppointmentFixture(t, 2)
	booked := fixture.bookAndPay(t, fixture.startsAt)
	activeHold := fixture.book(t, fixture.startsAt.Add(30*time.Minute))
	expiredHold := fixture.book(t, fixture.startsAt.Add(time.Hour))
	fixture.setHoldExpired(t, expiredHold.Folio)

	conflictID := uuid.New()
	futureDate := fixture.startsAt.AddDate(0, 0, 1)
	if _, err := fixture.app.db.Exec(t.Context(), `
		INSERT INTO appointments (
			id, install_id, folio, service_id, service_name, minutes, price_cents,
			deposit_cents, refund_hours, deposit_text, starts_at, status, conflict
		) VALUES ($1, $2, 'C-345678', $3, 'Corte', 30, 20000, 5000, 3,
		          'Anticipo de $50.', $4, 'booked', true)`,
		conflictID, fixture.install, fixture.serviceID, futureDate); err != nil {
		t.Fatal(err)
	}

	status, agenda := getAgenda(t, fixture, appointmentAgendaDate(t, fixture.startsAt))
	if status != http.StatusOK || len(agenda.Appointments) != 2 || len(agenda.ToRearrange) != 1 {
		t.Fatalf("agenda = %d %+v", status, agenda)
	}
	if agenda.Appointments[0].Folio != booked.Folio ||
		agenda.Appointments[0].StatusLabel != "Apartada" ||
		agenda.Appointments[0].DepositCents != 5000 ||
		agenda.Appointments[0].RestCents != 15000 ||
		!agenda.Appointments[0].RefundSuggested ||
		agenda.Appointments[1].Folio != activeHold.Folio ||
		agenda.Appointments[1].StatusLabel != "Esperando el pago del anticipo" {
		t.Fatalf("day appointments = %+v", agenda.Appointments)
	}
	if agenda.ToRearrange[0].ID != conflictID || !agenda.ToRearrange[0].Conflict ||
		agenda.ToRearrange[0].LocalDate != appointmentAgendaDate(t, futureDate) {
		t.Fatalf("to_rearrange = %+v", agenda.ToRearrange)
	}
}

func TestPaidConflictedAppointmentRemainsInRearrangeList(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	id := agendaAppointmentID(t, fixture, proposal)
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET conflict = true WHERE install_id = $1 AND id = $2`,
		fixture.install, id); err != nil {
		t.Fatal(err)
	}
	if response := fixture.requestRest(t, "/team/appointments", proposal.Folio); response.Code != http.StatusCreated {
		t.Fatalf("propose rest = %d %s", response.Code, response.Body)
	}
	if status := sendAppointmentPayment(t, fixture.app, uuid.NewString(), fixture.install, uuid.New(), fixture.restChargeID(t, proposal.Folio)); status != http.StatusNoContent {
		t.Fatalf("rest payment.paid = %d", status)
	}

	status, agenda := getAgenda(t, fixture, appointmentAgendaDate(t, fixture.startsAt))
	if status != http.StatusOK || len(agenda.ToRearrange) != 1 ||
		agenda.ToRearrange[0].ID != id || agenda.ToRearrange[0].StatusLabel != "Pagada" {
		t.Fatalf("paid conflicted appointment = %d %+v", status, agenda.ToRearrange)
	}
}

func TestCancelAppointmentPathsFreeTheSlotAndRefundOnlyPending(t *testing.T) {
	for _, test := range []struct {
		name   string
		refund bool
		status string
		label  string
	}{
		{name: "refund pending", refund: true, status: "refund_pending", label: "Por devolver"},
		{name: "cancelled", refund: false, status: "cancelled", label: "Cancelada"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newAppointmentFixture(t, 1)
			proposal := fixture.bookAndPay(t, fixture.startsAt)
			id := agendaAppointmentID(t, fixture, proposal)
			if _, err := fixture.app.db.Exec(t.Context(), `
				UPDATE appointments SET conflict = true WHERE install_id = $1 AND id = $2`,
				fixture.install, id); err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(map[string]bool{"refund": test.refund})
			if err != nil {
				t.Fatal(err)
			}
			path := "/settings/appointments/" + id.String() + "/cancel"
			if response := fixture.app.request(http.MethodPost, path, string(body)); response.Code != http.StatusNoContent {
				t.Fatalf("cancel = %d %s", response.Code, response.Body)
			}
			var status string
			var conflict bool
			if err := fixture.app.db.QueryRow(t.Context(), `
				SELECT status, conflict FROM appointments WHERE install_id = $1 AND id = $2`,
				fixture.install, id).Scan(&status, &conflict); err != nil {
				t.Fatal(err)
			}
			if status != test.status || conflict {
				t.Fatalf("cancelled appointment = %s conflict=%t", status, conflict)
			}
			if code, agenda := getAgenda(t, fixture, appointmentAgendaDate(t, fixture.startsAt)); code != http.StatusOK ||
				len(agenda.Appointments) != 1 || agenda.Appointments[0].StatusLabel != test.label {
				t.Fatalf("cancelled agenda = %d %+v", code, agenda)
			}
			query := url.Values{
				"install_id": {fixture.install.String()},
				"service_id": {fixture.serviceID.String()},
				"date":       {appointmentAgendaDate(t, fixture.startsAt)},
			}
			response := fixture.app.request(http.MethodGet, "/slots?"+query.Encode(), "")
			var slots []time.Time
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &slots) != nil {
				t.Fatalf("slots after cancel = %d %s", response.Code, response.Body)
			}
			found := false
			for _, slot := range slots {
				found = found || slot.Equal(fixture.startsAt)
			}
			if !found {
				t.Fatalf("cancelled slot %s is not available: %v", fixture.startsAt, slots)
			}
			refundPath := "/settings/appointments/" + id.String() + "/refunded"
			if test.refund {
				if response := fixture.app.request(http.MethodPost, refundPath, ""); response.Code != http.StatusNoContent {
					t.Fatalf("mark refunded = %d %s", response.Code, response.Body)
				}
				if code, agenda := getAgenda(t, fixture, appointmentAgendaDate(t, fixture.startsAt)); code != http.StatusOK ||
					agenda.Appointments[0].StatusLabel != "Devuelto" {
					t.Fatalf("refunded agenda = %d %+v", code, agenda)
				}
				if response := fixture.app.request(http.MethodPost, refundPath, ""); response.Code != http.StatusConflict {
					t.Fatalf("repeat refunded action = %d %s", response.Code, response.Body)
				}
			} else if response := fixture.app.request(http.MethodPost, refundPath, ""); response.Code != http.StatusConflict {
				t.Fatalf("refund cancelled appointment = %d %s", response.Code, response.Body)
			}
		})
	}
}

func TestNoShowRequiresAppointmentStart(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	id := agendaAppointmentID(t, fixture, proposal)
	path := "/settings/appointments/" + id.String() + "/no-show"
	if response := fixture.app.request(http.MethodPost, path, ""); response.Code != http.StatusConflict {
		t.Fatalf("no-show before start = %d %s", response.Code, response.Body)
	}
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET starts_at = now() - interval '1 minute'
		WHERE install_id = $1 AND id = $2`, fixture.install, id); err != nil {
		t.Fatal(err)
	}
	if response := fixture.app.request(http.MethodPost, path, ""); response.Code != http.StatusNoContent {
		t.Fatalf("no-show after start = %d %s", response.Code, response.Body)
	}
	var status string
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT status FROM appointments WHERE install_id = $1 AND id = $2`, fixture.install, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "no_show" {
		t.Fatalf("no-show status = %s", status)
	}
	if code, agenda := getAgenda(t, fixture, ""); code != http.StatusOK ||
		len(agenda.Appointments) != 1 || agenda.Appointments[0].StatusLabel != "No llegó" {
		t.Fatalf("no-show agenda = %d %+v", code, agenda)
	}
}

func TestCashAppointmentValidatesRemainderAndRecordsPayment(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	id := agendaAppointmentID(t, fixture, proposal)
	path := "/settings/appointments/" + id.String() + "/cash"
	body, err := json.Marshal(map[string]int64{"amount_cents": 14999})
	if err != nil {
		t.Fatal(err)
	}
	response := fixture.app.request(http.MethodPost, path, string(body))
	var reply struct {
		Error       string `json:"error"`
		AmountCents int64  `json:"amount_cents"`
	}
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.AmountCents != 15000 {
		t.Fatalf("cash mismatch = %d %s", response.Code, response.Body)
	}
	status, _ := fixture.status(t, proposal.Folio)
	if status != "booked" {
		t.Fatalf("mismatched cash changed appointment to %s", status)
	}
	body, err = json.Marshal(map[string]int64{"amount_cents": 15000})
	if err != nil {
		t.Fatal(err)
	}
	if response = fixture.app.request(http.MethodPost, path, string(body)); response.Code != http.StatusNoContent {
		t.Fatalf("record cash = %d %s", response.Code, response.Body)
	}
	status, _ = fixture.status(t, proposal.Folio)
	var kind, source string
	var amount int64
	var nullPayment, hasPaidAt bool
	if err := fixture.app.db.QueryRow(t.Context(), `
		SELECT a.status, c.kind, c.source, c.amount_cents, c.payment_id IS NULL, c.paid_at IS NOT NULL
		FROM appointments a JOIN charges c ON c.install_id = a.install_id AND c.appointment_id = a.id
		WHERE a.install_id = $1 AND a.id = $2 AND c.source = 'cash'`,
		fixture.install, id).Scan(&status, &kind, &source, &amount, &nullPayment, &hasPaidAt); err != nil {
		t.Fatal(err)
	}
	if status != "paid" || kind != "rest" || source != "cash" || amount != 15000 || !nullPayment || !hasPaidAt {
		t.Fatalf("cash payment = %s/%s/%s/$%d null_payment=%t paid_at=%t",
			status, kind, source, amount, nullPayment, hasPaidAt)
	}
	if response := fixture.app.request(http.MethodPost, path, string(body)); response.Code != http.StatusConflict {
		t.Fatalf("repeat cash payment = %d %s", response.Code, response.Body)
	}
}

func TestAgendaAndActionsStayWithinMerchantInstall(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	id := agendaAppointmentID(t, fixture, proposal)
	fixture.app.merchant(uuid.New())
	status, agenda := getAgenda(t, fixture, appointmentAgendaDate(t, fixture.startsAt))
	if status != http.StatusOK || len(agenda.Appointments) != 0 || len(agenda.ToRearrange) != 0 {
		t.Fatalf("other install agenda = %d %+v", status, agenda)
	}
	path := "/settings/appointments/" + id.String() + "/cancel"
	if response := fixture.app.request(http.MethodPost, path, `{"refund":false}`); response.Code != http.StatusNotFound {
		t.Fatalf("other install cancelled appointment = %d %s", response.Code, response.Body)
	}
	fixture.app.merchant(fixture.install)
	if status, _ := fixture.status(t, proposal.Folio); status != "booked" {
		t.Fatalf("other install changed appointment to %s", status)
	}
}
