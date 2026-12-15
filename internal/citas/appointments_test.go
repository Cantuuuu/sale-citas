package citas_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"modulo/internal/citas"
	"modulo/kit/sale"
	"modulo/kit/saletest"
)

type appointmentFixture struct {
	app       *testApp
	install   uuid.UUID
	serviceID uuid.UUID
	startsAt  time.Time
}

type appointmentProposal struct {
	Folio      string `json:"folio"`
	ProposalID string `json:"proposal_id"`
}

func newAppointmentFixture(t *testing.T, capacity int) appointmentFixture {
	t.Helper()
	app := newTestApp(t)
	install := uuid.New()
	app.merchant(install)
	response := app.request("POST", "/settings/services", `{"name":"Corte","minutes":30,"price_cents":20000}`)
	var service struct {
		ID uuid.UUID `json:"id"`
	}
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &service) != nil {
		t.Fatalf("create service = %d %s", response.Code, response.Body)
	}
	rules := fmt.Sprintf(
		`{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1,2,3,4,5,6,7],"opens_at":"10:00","closes_at":"19:00","capacity":%d,"days_ahead":14}`,
		capacity,
	)
	if response = app.request("PUT", "/settings/rules", rules); response.Code != http.StatusNoContent {
		t.Fatalf("save rules = %d %s", response.Code, response.Body)
	}
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Now().In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	query := url.Values{
		"install_id": {install.String()},
		"service_id": {service.ID.String()},
		"date":       {date},
	}
	response = app.request("GET", "/slots?"+query.Encode(), "")
	var slots []time.Time
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &slots) != nil || len(slots) == 0 {
		t.Fatalf("get slots = %d %s", response.Code, response.Body)
	}
	return appointmentFixture{app: app, install: install, serviceID: service.ID, startsAt: slots[0]}
}

func (f appointmentFixture) book(t *testing.T, startsAt time.Time) appointmentProposal {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"install_id":    f.install,
		"service_id":    f.serviceID,
		"starts_at":     startsAt,
		"price_cents":   20000,
		"deposit_cents": 5000,
		"refund_hours":  3,
	})
	if err != nil {
		t.Fatal(err)
	}
	response := f.app.request("POST", "/appointments", string(body))
	var proposal appointmentProposal
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &proposal) != nil {
		t.Fatalf("book appointment = %d %s", response.Code, response.Body)
	}
	return proposal
}

func (f appointmentFixture) chargeID(t *testing.T, proposal appointmentProposal) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := f.app.db.QueryRow(t.Context(), `
		SELECT c.id
		FROM charges c
		JOIN appointments a ON a.install_id = c.install_id AND a.id = c.appointment_id
		WHERE a.install_id = $1 AND a.folio = $2`,
		f.install, proposal.Folio).Scan(&id)
	if err != nil {
		t.Fatalf("charge for folio %s: %v", proposal.Folio, err)
	}
	return id
}

func (f appointmentFixture) requestRest(t *testing.T, route, folio string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]uuid.UUID{"install_id": f.install})
	if err != nil {
		t.Fatal(err)
	}
	return f.app.request("POST", route+"/"+url.PathEscape(folio)+"/rest", string(body))
}

func (f appointmentFixture) restChargeID(t *testing.T, folio string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := f.app.db.QueryRow(t.Context(), `
		SELECT c.id FROM charges c
		JOIN appointments a ON a.install_id = c.install_id AND a.id = c.appointment_id
		WHERE a.install_id = $1 AND a.folio = $2 AND c.kind = 'rest'`,
		f.install, folio).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f appointmentFixture) bookAndPay(t *testing.T, startsAt time.Time) appointmentProposal {
	t.Helper()
	proposal := f.book(t, startsAt)
	if status := sendAppointmentPayment(t, f.app, uuid.NewString(), f.install, uuid.New(), f.chargeID(t, proposal)); status != http.StatusNoContent {
		t.Fatalf("deposit payment.paid = %d", status)
	}
	return proposal
}

func (f appointmentFixture) setHoldExpired(t *testing.T, folio string) {
	t.Helper()
	if _, err := f.app.db.Exec(t.Context(), `
		UPDATE appointments
		SET hold_until = now() - interval '1 minute'
		WHERE install_id = $1 AND folio = $2`, f.install, folio); err != nil {
		t.Fatal(err)
	}
}

func (f appointmentFixture) status(t *testing.T, folio string) (string, bool) {
	t.Helper()
	var status string
	var conflict bool
	if err := f.app.db.QueryRow(t.Context(), `
		SELECT status, conflict FROM appointments
		WHERE install_id = $1 AND folio = $2`, f.install, folio).Scan(&status, &conflict); err != nil {
		t.Fatal(err)
	}
	return status, conflict
}

func sendAppointmentPayment(t *testing.T, app *testApp, eventID string, install, payment uuid.UUID, chargeID uuid.UUID) int {
	t.Helper()
	return saletest.SendEvent(t, app.events, eventID, sale.PaymentPaid, sale.Payment{
		InstallID: install,
		PaymentID: payment,
		Metadata:  map[string]string{"charge_id": chargeID.String()},
	})
}

func TestAppointmentBookingSnapshotsAndProposesDeposit(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	if !strings.HasPrefix(proposal.Folio, "C-") || len(proposal.Folio) != 8 {
		t.Fatalf("folio = %q, want C- plus six characters", proposal.Folio)
	}
	for _, character := range proposal.Folio[2:] {
		if !strings.ContainsRune("23456789ABCDEFGHJKMNPQRSTUVWXYZ", character) {
			t.Errorf("folio %q contains invalid character %q", proposal.Folio, character)
		}
	}
	proposals := fixture.app.core.Proposals()
	if len(proposals) != 1 {
		t.Fatalf("SALE received %d proposals, want one", len(proposals))
	}
	proposed := proposals[0]
	if proposed.AmountCents != 5000 || proposed.Metadata["charge_id"] == "" ||
		!strings.HasPrefix(proposed.Concept, "Anticipo "+proposal.Folio+" · ") ||
		utf8.RuneCountInString(proposed.Concept) > 40 {
		t.Fatalf("proposal = %+v", proposed)
	}
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	local := fixture.startsAt.In(loc)
	weekdays := [...]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"}
	wantSuffix := fmt.Sprintf("· %s %d %02d:%02d", weekdays[local.Weekday()], local.Day(), local.Hour(), local.Minute())
	if !strings.HasSuffix(proposed.Concept, wantSuffix) {
		t.Errorf("concept = %q, want suffix %q", proposed.Concept, wantSuffix)
	}
	var status, serviceName, depositText string
	var minutes int
	var priceCents, depositCents, amountCents int64
	var kind, source string
	var holdUntil time.Time
	if err := fixture.app.db.QueryRow(t.Context(), `
		SELECT a.status, a.service_name, a.minutes, a.price_cents, a.deposit_cents,
		       a.deposit_text, a.hold_until, c.kind, c.source, c.amount_cents
		FROM appointments a
		JOIN charges c ON c.install_id = a.install_id AND c.appointment_id = a.id
		WHERE a.install_id = $1 AND a.folio = $2`, fixture.install, proposal.Folio).Scan(
		&status, &serviceName, &minutes, &priceCents, &depositCents, &depositText, &holdUntil,
		&kind, &source, &amountCents,
	); err != nil {
		t.Fatal(err)
	}
	if status != "held" || serviceName != "Corte" || minutes != 30 || priceCents != 20000 ||
		depositCents != 5000 || depositText != "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve." ||
		!holdUntil.After(time.Now()) || kind != "deposit" || source != "customer" || amountCents != 5000 {
		t.Fatalf("appointment snapshot = status:%s service:%s minutes:%d price:%d deposit:%d text:%q hold:%s charge:%s/%s/%d",
			status, serviceName, minutes, priceCents, depositCents, depositText, holdUntil, kind, source, amountCents)
	}
}

func TestAppointmentRejectsChangedDepositBeforeCreatingHold(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	body, err := json.Marshal(map[string]any{
		"install_id": fixture.install, "service_id": fixture.serviceID,
		"starts_at": fixture.startsAt, "price_cents": 20000, "deposit_cents": 4000, "refund_hours": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	response := fixture.app.request("POST", "/appointments", string(body))
	var reply struct {
		Error        string `json:"error"`
		PriceCents   int64  `json:"price_cents"`
		DepositCents int64  `json:"deposit_cents"`
		RefundHours  int    `json:"refund_hours"`
		DepositText  string `json:"deposit_text"`
	}
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.Error != "El anticipo cambió. Revísalo y vuelve a apartar." ||
		reply.PriceCents != 20000 || reply.DepositCents != 5000 ||
		reply.RefundHours != 3 ||
		reply.DepositText != "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve." {
		t.Fatalf("changed deposit = %d %s", response.Code, response.Body)
	}
	var appointments, charges int
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, fixture.install).Scan(&appointments); err != nil {
		t.Fatal(err)
	}
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1`, fixture.install).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if appointments != 0 || charges != 0 || len(fixture.app.core.Proposals()) != 0 {
		t.Fatalf("changed deposit created %d appointments, %d charges, and %d SALE proposals",
			appointments, charges, len(fixture.app.core.Proposals()))
	}
}

func TestAppointmentRejectsChangedPriceOrRefundBeforeProposing(t *testing.T) {
	for _, test := range []struct {
		name         string
		update       func(t *testing.T, fixture appointmentFixture)
		priceCents   int64
		depositCents int64
		refundHours  int
		depositText  string
	}{
		{
			name: "price",
			update: func(t *testing.T, fixture appointmentFixture) {
				_, err := fixture.app.db.Exec(t.Context(), `
					UPDATE services SET price_cents = 25000
					WHERE install_id = $1 AND id = $2`, fixture.install, fixture.serviceID)
				if err != nil {
					t.Fatal(err)
				}
			},
			priceCents: 25000, depositCents: 5000, refundHours: 3,
			depositText: "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
		},
		{
			name: "refund hours",
			update: func(t *testing.T, fixture appointmentFixture) {
				_, err := fixture.app.db.Exec(t.Context(), `
					UPDATE rules SET refund_hours = 24
					WHERE install_id = $1`, fixture.install)
				if err != nil {
					t.Fatal(err)
				}
			},
			priceCents: 20000, depositCents: 5000, refundHours: 24,
			depositText: "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 24 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newAppointmentFixture(t, 1)
			test.update(t, fixture)
			body, err := json.Marshal(map[string]any{
				"install_id": fixture.install, "service_id": fixture.serviceID, "starts_at": fixture.startsAt,
				"price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
			})
			if err != nil {
				t.Fatal(err)
			}
			response := fixture.app.request("POST", "/appointments", string(body))
			var reply struct {
				Error        string `json:"error"`
				PriceCents   int64  `json:"price_cents"`
				DepositCents int64  `json:"deposit_cents"`
				RefundHours  int    `json:"refund_hours"`
				DepositText  string `json:"deposit_text"`
			}
			if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
				reply.Error != "El anticipo cambió. Revísalo y vuelve a apartar." ||
				reply.PriceCents != test.priceCents || reply.DepositCents != test.depositCents ||
				reply.RefundHours != test.refundHours || reply.DepositText != test.depositText {
				t.Fatalf("changed %s quote = %d %s", test.name, response.Code, response.Body)
			}
			var appointments, charges int
			if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, fixture.install).Scan(&appointments); err != nil {
				t.Fatal(err)
			}
			if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1`, fixture.install).Scan(&charges); err != nil {
				t.Fatal(err)
			}
			if appointments != 0 || charges != 0 || len(fixture.app.core.Proposals()) != 0 {
				t.Fatalf("changed quote created %d appointments, %d charges, and %d SALE proposals",
					appointments, charges, len(fixture.app.core.Proposals()))
			}
		})
	}
}

func TestAppointmentRequiresQuotedDeposit(t *testing.T) {
	for _, test := range []struct {
		name  string
		quote map[string]any
	}{
		{name: "price", quote: map[string]any{"deposit_cents": 5000, "refund_hours": 3}},
		{name: "deposit", quote: map[string]any{"price_cents": 20000, "refund_hours": 3}},
		{name: "refund", quote: map[string]any{"price_cents": 20000, "deposit_cents": 5000}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newAppointmentFixture(t, 1)
			body := map[string]any{
				"install_id": fixture.install, "service_id": fixture.serviceID, "starts_at": fixture.startsAt,
			}
			for key, value := range test.quote {
				body[key] = value
			}
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			response := fixture.app.request("POST", "/appointments", string(raw))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("booking without quoted %s = %d %s", test.name, response.Code, response.Body)
			}
			var appointments int
			if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, fixture.install).Scan(&appointments); err != nil {
				t.Fatal(err)
			}
			if appointments != 0 || len(fixture.app.core.Proposals()) != 0 {
				t.Fatalf("missing %s created %d appointments and %d SALE proposals", test.name, appointments, len(fixture.app.core.Proposals()))
			}
		})
	}
}

func TestAppointmentRechecksFullQuoteAfterProposal(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposalReceived := make(chan struct{}, 1)
	releaseProposal := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseProposal) }) }
	saleServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proposalReceived <- struct{}{}
		<-releaseProposal
		sale.Reply(w, http.StatusCreated, map[string]string{"proposal_id": uuid.NewString()})
	}))
	t.Cleanup(func() {
		release()
		saleServer.Close()
	})
	client, err := sale.NewClient(saleServer.URL, "citas", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}
	service := citas.New(fixture.app.db, client, sale.Origins{
		Customer: "https://sale.example",
		Team:     "https://cobros.example",
		Merchant: "https://negocio.example",
	}, slog.New(slog.DiscardHandler))
	routes := http.NewServeMux()
	service.Routes(routes)
	fixture.app.routes = routes

	body, err := json.Marshal(map[string]any{
		"install_id": fixture.install, "service_id": fixture.serviceID,
		"starts_at": fixture.startsAt, "price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	responseCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		responseCh <- fixture.app.request("POST", "/appointments", string(body))
	}()
	select {
	case <-proposalReceived:
	case <-time.After(5 * time.Second):
		t.Fatal("SALE proposal did not arrive")
	}
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE rules SET refund_hours = 24 WHERE install_id = $1`, fixture.install); err != nil {
		t.Fatal(err)
	}
	release()

	var response *httptest.ResponseRecorder
	select {
	case response = <-responseCh:
	case <-time.After(5 * time.Second):
		t.Fatal("booking did not finish after SALE responded")
	}
	var reply struct {
		Error        string `json:"error"`
		PriceCents   int64  `json:"price_cents"`
		DepositCents int64  `json:"deposit_cents"`
		RefundHours  int    `json:"refund_hours"`
		DepositText  string `json:"deposit_text"`
	}
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.Error != "El anticipo cambió. Revísalo y vuelve a apartar." ||
		reply.PriceCents != 20000 || reply.DepositCents != 5000 || reply.RefundHours != 24 ||
		reply.DepositText != "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 24 horas antes, te lo devuelven. Si no llegas, no se devuelve." {
		t.Fatalf("changed quote after SALE proposal = %d %s", response.Code, response.Body)
	}
	var appointments, charges int
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, fixture.install).Scan(&appointments); err != nil {
		t.Fatal(err)
	}
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1`, fixture.install).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if appointments != 0 || charges != 0 || strings.Contains(response.Body.String(), "proposal_id") {
		t.Fatalf("post-proposal quote change returned %s and left %d appointments, %d charges", response.Body, appointments, charges)
	}
}

func TestAppointmentSlotConflictAndCapacity(t *testing.T) {
	t.Run("taken slot returns conflict", func(t *testing.T) {
		fixture := newAppointmentFixture(t, 1)
		fixture.book(t, fixture.startsAt)
		body, _ := json.Marshal(map[string]any{
			"install_id": fixture.install, "service_id": fixture.serviceID, "starts_at": fixture.startsAt,
			"price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
		})
		response := fixture.app.request("POST", "/appointments", string(body))
		var reply struct {
			Error string `json:"error"`
		}
		if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
			reply.Error != "Esa hora se acaba de ocupar. Elige otra." {
			t.Fatalf("second booking = %d %s", response.Code, response.Body)
		}
	})

	t.Run("capacity two permits two holds", func(t *testing.T) {
		fixture := newAppointmentFixture(t, 2)
		fixture.book(t, fixture.startsAt)
		fixture.book(t, fixture.startsAt)
		body, _ := json.Marshal(map[string]any{
			"install_id": fixture.install, "service_id": fixture.serviceID, "starts_at": fixture.startsAt,
			"price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
		})
		response := fixture.app.request("POST", "/appointments", string(body))
		if response.Code != http.StatusConflict {
			t.Fatalf("third booking = %d %s, want conflict", response.Code, response.Body)
		}
	})

	t.Run("expired hold frees the slot", func(t *testing.T) {
		fixture := newAppointmentFixture(t, 1)
		first := fixture.book(t, fixture.startsAt)
		fixture.setHoldExpired(t, first.Folio)
		fixture.book(t, fixture.startsAt)
	})
}

func TestInactiveServiceCannotBeBooked(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	if response := fixture.app.request("DELETE", "/settings/services/"+fixture.serviceID.String(), ""); response.Code != http.StatusNoContent {
		t.Fatalf("deactivate service = %d %s", response.Code, response.Body)
	}
	body, err := json.Marshal(map[string]any{
		"install_id": fixture.install, "service_id": fixture.serviceID, "starts_at": fixture.startsAt,
		"price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	response := fixture.app.request("POST", "/appointments", string(body))
	if response.Code != http.StatusNotFound {
		t.Fatalf("book inactive service = %d %s", response.Code, response.Body)
	}
}

func TestAppointmentBookingUsesInstallLock(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	body, err := json.Marshal(map[string]any{
		"install_id": fixture.install, "service_id": fixture.serviceID, "starts_at": fixture.startsAt,
		"price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	statuses := make([]int, 2)
	var wait sync.WaitGroup
	for index := range statuses {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			<-start
			statuses[index] = fixture.app.request("POST", "/appointments", string(body)).Code
		}(index)
	}
	close(start)
	wait.Wait()
	successes, conflicts := 0, 0
	for _, status := range statuses {
		switch status {
		case http.StatusCreated:
			successes++
		case http.StatusConflict:
			conflicts++
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("parallel bookings returned %v, want one created and one conflict", statuses)
	}
}

func TestAppointmentProposalFailureLeavesNoHold(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	fixture.app.core.Reject("Vuelve a abrir SALE.")
	body, err := json.Marshal(map[string]any{
		"install_id": fixture.install, "service_id": fixture.serviceID, "starts_at": fixture.startsAt,
		"price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	response := fixture.app.request("POST", "/appointments", string(body))
	if response.Code != http.StatusConflict {
		t.Fatalf("rejected proposal = %d %s", response.Code, response.Body)
	}
	var appointments, charges int
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, fixture.install).Scan(&appointments); err != nil {
		t.Fatal(err)
	}
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1`, fixture.install).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if appointments != 0 || charges != 0 {
		t.Fatalf("proposal failure left %d appointments and %d charges", appointments, charges)
	}
}

func TestAppointmentRechecksAvailabilityAfterProposal(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposalReceived := make(chan struct{}, 1)
	releaseProposal := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseProposal) }) }
	saleServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proposalReceived <- struct{}{}
		<-releaseProposal
		sale.Reply(w, http.StatusCreated, map[string]string{"proposal_id": uuid.NewString()})
	}))
	t.Cleanup(func() {
		release()
		saleServer.Close()
	})
	client, err := sale.NewClient(saleServer.URL, "citas", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}
	service := citas.New(fixture.app.db, client, sale.Origins{
		Customer: "https://sale.example",
		Team:     "https://cobros.example",
		Merchant: "https://negocio.example",
	}, slog.New(slog.DiscardHandler))
	routes := http.NewServeMux()
	service.Routes(routes)
	fixture.app.routes = routes

	body, err := json.Marshal(map[string]any{
		"install_id": fixture.install, "service_id": fixture.serviceID,
		"starts_at": fixture.startsAt, "price_cents": 20000, "deposit_cents": 5000, "refund_hours": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	responseCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		responseCh <- fixture.app.request("POST", "/appointments", string(body))
	}()
	select {
	case <-proposalReceived:
	case <-time.After(5 * time.Second):
		t.Fatal("SALE proposal did not arrive")
	}

	var appointments, charges int
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, fixture.install).Scan(&appointments); err != nil {
		t.Fatal(err)
	}
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1`, fixture.install).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if appointments != 0 || charges != 0 {
		t.Fatalf("a hold existed while SALE was deciding: %d appointments, %d charges", appointments, charges)
	}

	_, err = fixture.app.db.Exec(t.Context(), `
		INSERT INTO appointments (
			id, install_id, folio, service_id, service_name, minutes, price_cents, deposit_cents,
			refund_hours, deposit_text, starts_at, status, hold_until
		) VALUES ($1, $2, 'C-234567', $3, 'Corte', 30, 20000, 5000, 3, 'Anticipo de $50.', $4, 'held', $5)`,
		uuid.New(), fixture.install, fixture.serviceID, fixture.startsAt, time.Now().Add(10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	release()

	var response *httptest.ResponseRecorder
	select {
	case response = <-responseCh:
	case <-time.After(5 * time.Second):
		t.Fatal("booking did not finish after SALE responded")
	}
	var reply struct {
		Error string `json:"error"`
	}
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.Error != "Esa hora se acaba de ocupar. Elige otra." {
		t.Fatalf("slot taken during proposal = %d %s", response.Code, response.Body)
	}
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, fixture.install).Scan(&appointments); err != nil {
		t.Fatal(err)
	}
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM charges WHERE install_id = $1`, fixture.install).Scan(&charges); err != nil {
		t.Fatal(err)
	}
	if appointments != 1 || charges != 0 {
		t.Fatalf("failed recheck left %d appointments and %d charges", appointments, charges)
	}
}

func TestAppointmentPaymentBooksTheSavedAppointment(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	chargeID := fixture.chargeID(t, proposal)
	paymentID := uuid.New()
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_paid", fixture.install, paymentID, chargeID); status != http.StatusNoContent {
		t.Fatalf("payment.paid = %d", status)
	}
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_paid", fixture.install, paymentID, chargeID); status != http.StatusNoContent {
		t.Fatalf("repeated event = %d", status)
	}
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_paid_again", fixture.install, uuid.New(), chargeID); status != http.StatusNoContent {
		t.Fatalf("repeated payment = %d", status)
	}
	appointmentStatus, conflict := fixture.status(t, proposal.Folio)
	if appointmentStatus != "booked" || conflict {
		t.Fatalf("appointment = %s, conflict %v; want booked without conflict", appointmentStatus, conflict)
	}
	var gotPayment uuid.UUID
	var paidAt *time.Time
	if err := fixture.app.db.QueryRow(t.Context(), `
		SELECT payment_id, paid_at FROM charges WHERE id = $1 AND install_id = $2`,
		chargeID, fixture.install).Scan(&gotPayment, &paidAt); err != nil {
		t.Fatal(err)
	}
	if gotPayment != paymentID || paidAt == nil {
		t.Fatalf("saved payment = %s at %v, want %s", gotPayment, paidAt, paymentID)
	}
}

func TestLateAppointmentPaymentBooksAfterExpiry(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	fixture.setHoldExpired(t, proposal.Folio)
	chargeID := fixture.chargeID(t, proposal)
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_late", fixture.install, uuid.New(), chargeID); status != http.StatusNoContent {
		t.Fatalf("late payment.paid = %d", status)
	}
	appointmentStatus, conflict := fixture.status(t, proposal.Folio)
	if appointmentStatus != "booked" || conflict {
		t.Fatalf("late appointment = %s, conflict %v", appointmentStatus, conflict)
	}
}

func TestAppointmentRestPaymentMarksBookedAppointmentPaid(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	response := fixture.requestRest(t, "/appointments", proposal.Folio)
	if response.Code != http.StatusCreated {
		t.Fatalf("propose rest = %d %s", response.Code, response.Body)
	}
	restChargeID := fixture.restChargeID(t, proposal.Folio)
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_rest", fixture.install, uuid.New(), restChargeID); status != http.StatusNoContent {
		t.Fatalf("rest payment.paid = %d", status)
	}
	appointmentStatus, conflict := fixture.status(t, proposal.Folio)
	if appointmentStatus != "paid" || conflict {
		t.Fatalf("appointment = %s, conflict %v; want paid without conflict", appointmentStatus, conflict)
	}
	var extra bool
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT extra FROM charges WHERE id = $1`, restChargeID).Scan(&extra); err != nil || extra {
		t.Fatalf("ordinary rest charge extra = %v, err %v", extra, err)
	}
}

func TestRestProposalRequiresBookedAppointment(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	response := fixture.requestRest(t, "/appointments", proposal.Folio)
	var reply struct {
		Error string `json:"error"`
	}
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.Error != "Esta cita no está apartada" {
		t.Fatalf("rest on held appointment = %d %s", response.Code, response.Body)
	}
	if len(fixture.app.core.Proposals()) != 1 {
		t.Fatalf("unbooked appointment proposed rest: %d proposals", len(fixture.app.core.Proposals()))
	}
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET status = 'paid'
		WHERE install_id = $1 AND folio = $2`, fixture.install, proposal.Folio); err != nil {
		t.Fatal(err)
	}
	response = fixture.requestRest(t, "/team/appointments", proposal.Folio)
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.Error != "Esta cita ya está pagada" {
		t.Fatalf("rest on paid appointment = %d %s", response.Code, response.Body)
	}
	if len(fixture.app.core.Proposals()) != 1 {
		t.Fatalf("paid appointment proposed rest: %d proposals", len(fixture.app.core.Proposals()))
	}
}

func TestRestProposalRequiresPositiveRemainder(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	rules := `{"deposit_kind":"fixed","deposit_value":20000,"refund_hours":3,"open_days":[1,2,3,4,5,6,7],"opens_at":"10:00","closes_at":"19:00","capacity":1,"days_ahead":14}`
	if response := fixture.app.request("PUT", "/settings/rules", rules); response.Code != http.StatusNoContent {
		t.Fatalf("save full-deposit rules = %d %s", response.Code, response.Body)
	}
	body, err := json.Marshal(map[string]any{
		"install_id": fixture.install, "service_id": fixture.serviceID,
		"starts_at": fixture.startsAt, "price_cents": 20000, "deposit_cents": 20000, "refund_hours": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	response := fixture.app.request("POST", "/appointments", string(body))
	var proposal appointmentProposal
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &proposal) != nil {
		t.Fatalf("book full-deposit appointment = %d %s", response.Code, response.Body)
	}
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_full_deposit", fixture.install, uuid.New(), fixture.chargeID(t, proposal)); status != http.StatusNoContent {
		t.Fatalf("deposit payment.paid = %d", status)
	}
	response = fixture.requestRest(t, "/appointments", proposal.Folio)
	var reply struct {
		Error string `json:"error"`
	}
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.Error != "Esta cita no tiene resto pendiente." {
		t.Fatalf("rest on fully paid appointment = %d %s", response.Code, response.Body)
	}
	if len(fixture.app.core.Proposals()) != 1 {
		t.Fatalf("zero-remainder appointment proposed rest: %d proposals", len(fixture.app.core.Proposals()))
	}
}

func TestRestProposalsUseCustomerAndTeamSourcesAndShortConcept(t *testing.T) {
	for _, test := range []struct {
		name   string
		route  string
		source string
	}{
		{name: "customer", route: "/appointments", source: "customer"},
		{name: "team", route: "/team/appointments", source: "team"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newAppointmentFixture(t, 1)
			proposal := fixture.bookAndPay(t, fixture.startsAt)
			serviceName := strings.Repeat("é", 40)
			if _, err := fixture.app.db.Exec(t.Context(), `
				UPDATE appointments SET service_name = $3
				WHERE install_id = $1 AND folio = $2`, fixture.install, proposal.Folio, serviceName); err != nil {
				t.Fatal(err)
			}
			response := fixture.requestRest(t, test.route, proposal.Folio)
			var reply appointmentProposal
			if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &reply) != nil || reply.ProposalID == "" {
				t.Fatalf("propose %s rest = %d %s", test.source, response.Code, response.Body)
			}
			proposals := fixture.app.core.Proposals()
			if len(proposals) != 2 {
				t.Fatalf("SALE received %d proposals, want deposit and rest", len(proposals))
			}
			rest := proposals[1]
			prefix := "Resto " + proposal.Folio + " · "
			if rest.AmountCents != 15000 || rest.Metadata["charge_id"] == "" ||
				rest.Concept != prefix+strings.Repeat("é", 23) || utf8.RuneCountInString(rest.Concept) > 40 {
				t.Fatalf("rest proposal = %+v", rest)
			}
			var kind, source string
			var amount int64
			if err := fixture.app.db.QueryRow(t.Context(), `
				SELECT kind, source, amount_cents FROM charges WHERE id = $1`,
				rest.Metadata["charge_id"]).Scan(&kind, &source, &amount); err != nil {
				t.Fatal(err)
			}
			if kind != "rest" || source != test.source || amount != 15000 {
				t.Fatalf("rest charge = %s/%s/$%d, want rest/%s/$15000", kind, source, amount, test.source)
			}
		})
	}
}

func TestRestPaymentAfterCashIsExtra(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	if response := fixture.requestRest(t, "/appointments", proposal.Folio); response.Code != http.StatusCreated {
		t.Fatalf("propose rest = %d %s", response.Code, response.Body)
	}
	restChargeID := fixture.restChargeID(t, proposal.Folio)
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET status = 'paid'
		WHERE install_id = $1 AND folio = $2`, fixture.install, proposal.Folio); err != nil {
		t.Fatal(err)
	}
	var appointmentID uuid.UUID
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT id FROM appointments WHERE install_id = $1 AND folio = $2`, fixture.install, proposal.Folio).Scan(&appointmentID); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.app.db.Exec(t.Context(), `
		INSERT INTO charges (id, install_id, appointment_id, kind, source, amount_cents, paid_at)
		VALUES ($1, $2, $3, 'rest', 'cash', 15000, now())`,
		uuid.New(), fixture.install, appointmentID); err != nil {
		t.Fatal(err)
	}
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_rest_after_cash", fixture.install, uuid.New(), restChargeID); status != http.StatusNoContent {
		t.Fatalf("late rest payment.paid = %d", status)
	}
	appointmentStatus, _ := fixture.status(t, proposal.Folio)
	var extra bool
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT extra FROM charges WHERE id = $1`, restChargeID).Scan(&extra); err != nil {
		t.Fatal(err)
	}
	if appointmentStatus != "paid" || !extra {
		t.Fatalf("late rest payment left appointment %s and extra=%t", appointmentStatus, extra)
	}
}

func TestLateAppointmentPaymentMarksCapacityConflict(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	expired := fixture.book(t, fixture.startsAt)
	fixture.setHoldExpired(t, expired.Folio)
	current := fixture.book(t, fixture.startsAt)
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_current", fixture.install, uuid.New(), fixture.chargeID(t, current)); status != http.StatusNoContent {
		t.Fatalf("current payment.paid = %d", status)
	}
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_expired", fixture.install, uuid.New(), fixture.chargeID(t, expired)); status != http.StatusNoContent {
		t.Fatalf("late payment.paid = %d", status)
	}
	appointmentStatus, conflict := fixture.status(t, expired.Folio)
	if appointmentStatus != "booked" || !conflict {
		t.Fatalf("late appointment = %s, conflict %v; want booked with conflict", appointmentStatus, conflict)
	}
}

func TestPaidAppointmentDoesNotChangeNonHeldStatus(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	chargeID := fixture.chargeID(t, proposal)
	if _, err := fixture.app.db.Exec(t.Context(), `
		UPDATE appointments SET status = 'cancelled'
		WHERE install_id = $1 AND folio = $2`, fixture.install, proposal.Folio); err != nil {
		t.Fatal(err)
	}
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_cancelled_paid", fixture.install, uuid.New(), chargeID); status != http.StatusNoContent {
		t.Fatalf("cancelled appointment payment.paid = %d", status)
	}
	appointmentStatus, conflict := fixture.status(t, proposal.Folio)
	if appointmentStatus != "cancelled" || conflict {
		t.Fatalf("late payment changed appointment to %s, conflict %v", appointmentStatus, conflict)
	}
	var paymentID uuid.UUID
	var extra bool
	if err := fixture.app.db.QueryRow(t.Context(), `
		SELECT payment_id, extra FROM charges WHERE id = $1 AND install_id = $2`,
		chargeID, fixture.install).Scan(&paymentID, &extra); err != nil {
		t.Fatal(err)
	}
	if paymentID == uuid.Nil || !extra {
		t.Fatalf("late payment has payment_id %s and extra=%t", paymentID, extra)
	}
}

func TestAppointmentFolioLookupIsInstallScopedAndCaseInsensitive(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	query := url.Values{"install_id": {fixture.install.String()}}
	response := fixture.app.request("GET", "/appointments/"+strings.ToLower(proposal.Folio)+"?"+query.Encode(), "")
	var appointment struct {
		Folio        string `json:"folio"`
		ServiceName  string `json:"service_name"`
		LocalDate    string `json:"local_date"`
		LocalTime    string `json:"local_time"`
		Minutes      int    `json:"minutes"`
		PriceCents   int64  `json:"price_cents"`
		DepositCents int64  `json:"deposit_cents"`
		RestCents    int64  `json:"rest_cents"`
		StatusLabel  string `json:"status_label"`
		DepositText  string `json:"deposit_text"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &appointment) != nil {
		t.Fatalf("own folio lookup = %d %s", response.Code, response.Body)
	}
	if appointment.Folio != proposal.Folio || appointment.ServiceName != "Corte" ||
		appointment.LocalDate == "" || appointment.LocalTime == "" || appointment.Minutes != 30 ||
		appointment.PriceCents != 20000 || appointment.DepositCents != 5000 || appointment.RestCents != 15000 ||
		appointment.StatusLabel != "Esperando el pago del anticipo" ||
		appointment.DepositText != "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve." {
		t.Fatalf("appointment lookup = %+v", appointment)
	}
	query.Set("install_id", uuid.NewString())
	response = fixture.app.request("GET", "/appointments/"+proposal.Folio+"?"+query.Encode(), "")
	var reply struct {
		Error string `json:"error"`
	}
	if response.Code != http.StatusNotFound || json.Unmarshal(response.Body.Bytes(), &reply) != nil ||
		reply.Error != "No encontramos ese folio." {
		t.Fatalf("other install folio lookup = %d %s", response.Code, response.Body)
	}
}

func TestExpiredAppointmentLookupAndUnknownEvents(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	fixture.setHoldExpired(t, proposal.Folio)
	query := url.Values{"install_id": {fixture.install.String()}}
	response := fixture.app.request("GET", "/appointments/"+proposal.Folio+"?"+query.Encode(), "")
	var appointment struct {
		StatusLabel string `json:"status_label"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &appointment) != nil ||
		appointment.StatusLabel != "El apartado venció" {
		t.Fatalf("expired lookup = %d %s", response.Code, response.Body)
	}
	if status := saletest.SendEvent(t, fixture.app.events, "evt_citas_unknown", sale.PaymentPaid, sale.Payment{
		InstallID: fixture.install,
		PaymentID: uuid.New(),
		Metadata:  map[string]string{"charge_id": uuid.NewString()},
	}); status != http.StatusNoContent {
		t.Fatalf("unknown payment charge = %d", status)
	}
	if status := saletest.SendEvent(t, fixture.app.events, "evt_citas_forgotten", sale.PayerForgotten, sale.Payment{
		InstallID: fixture.install,
	}); status != http.StatusNoContent {
		t.Fatalf("payer.forgotten = %d", status)
	}
}

func TestAppointmentPaymentIsInstallScoped(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.book(t, fixture.startsAt)
	if status := sendAppointmentPayment(t, fixture.app, "evt_citas_wrong_install", uuid.New(), uuid.New(), fixture.chargeID(t, proposal)); status != http.StatusNoContent {
		t.Fatalf("wrong-install payment.paid = %d", status)
	}
	appointmentStatus, conflict := fixture.status(t, proposal.Folio)
	if appointmentStatus != "held" || conflict {
		t.Fatalf("wrong-install event changed appointment to %s, conflict %v", appointmentStatus, conflict)
	}
}
