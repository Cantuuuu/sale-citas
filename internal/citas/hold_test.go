package citas_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"modulo/internal/citas"
	"modulo/kit/sale"
	"modulo/kit/saletest"
)

// useSale points the module at a SALE that answers every pass as this install's customer or team
// and hands each proposal to onProposal.
func (f appointmentFixture) useSale(t *testing.T, onProposal func(w http.ResponseWriter, proposal sale.Proposal)) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sessions") {
			sale.Reply(w, http.StatusOK, sale.Customer{InstallID: f.install})
			return
		}
		var proposal sale.Proposal
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &proposal)
		onProposal(w, proposal)
	}))
	t.Cleanup(server.Close)
	client, err := sale.NewClient(server.URL, "citas", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}
	service := citas.New(f.app.db, client, sale.Origins{
		Customer: "https://sale.example", Team: "https://cobros.example", Merchant: "https://negocio.example",
	}, slog.New(slog.DiscardHandler))
	routes := http.NewServeMux()
	service.Routes(routes)
	f.app.routes = routes
}

func (f appointmentFixture) chargeExists(t *testing.T, id string) bool {
	t.Helper()
	var exists bool
	if err := f.app.db.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM charges WHERE id = $1)`, id).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	return exists
}

func (f appointmentFixture) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := f.app.db.QueryRow(t.Context(), `SELECT count(*) FROM `+table+` WHERE install_id = $1`, f.install).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDepositChargeIsSavedBeforeSALEIsAsked(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	var saved bool
	fixture.useSale(t, func(w http.ResponseWriter, proposal sale.Proposal) {
		saved = fixture.chargeExists(t, proposal.Metadata["charge_id"])
		sale.Reply(w, http.StatusCreated, map[string]string{"proposal_id": uuid.NewString()})
	})
	fixture.book(t, fixture.startsAt)
	if !saved {
		t.Fatal("SALE received the deposit proposal before the module saved its charge")
	}
}

func TestRestChargeIsSavedBeforeSALEIsAsked(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	var saved bool
	fixture.useSale(t, func(w http.ResponseWriter, proposal sale.Proposal) {
		saved = fixture.chargeExists(t, proposal.Metadata["charge_id"])
		sale.Reply(w, http.StatusCreated, map[string]string{"proposal_id": uuid.NewString()})
	})
	if response := fixture.requestRest(t, "/appointments", proposal.Folio); response.Code != http.StatusCreated {
		t.Fatalf("propose rest = %d %s", response.Code, response.Body)
	}
	if !saved {
		t.Fatal("SALE received the rest proposal before the module saved its charge")
	}
}

func TestRefusedRestProposalLeavesNoCharge(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	fixture.app.core.Reject("Vuelve a abrir SALE.")
	if response := fixture.requestRest(t, "/appointments", proposal.Folio); response.Code != http.StatusConflict {
		t.Fatalf("refused rest = %d %s", response.Code, response.Body)
	}
	if charges := fixture.count(t, "charges"); charges != 1 {
		t.Fatalf("refused rest proposal left %d charges, want only the deposit", charges)
	}
}

func TestRefusedDepositProposalFreesTheSlot(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	fixture.app.core.Reject("Vuelve a abrir SALE.")
	body := `{"service_id":"` + fixture.serviceID.String() + `","starts_at":"` + fixture.startsAt.Format(time.RFC3339) +
		`","price_cents":20000,"deposit_cents":5000,"refund_hours":3}`
	if response := fixture.app.request("POST", "/appointments", body); response.Code != http.StatusConflict {
		t.Fatalf("refused deposit = %d %s", response.Code, response.Body)
	}
	fixture.app.core.Reject("")
	fixture.book(t, fixture.startsAt)
}

func TestSlotStaysHeldWhileSALEDecides(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	fixture.useSale(t, func(w http.ResponseWriter, _ sale.Proposal) {
		arrived <- struct{}{}
		<-release
		sale.Reply(w, http.StatusCreated, map[string]string{"proposal_id": uuid.NewString()})
	})
	body := `{"service_id":"` + fixture.serviceID.String() + `","starts_at":"` + fixture.startsAt.Format(time.RFC3339) +
		`","price_cents":20000,"deposit_cents":5000,"refund_hours":3}`
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- fixture.app.request("POST", "/appointments", body) }()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("SALE proposal did not arrive")
	}
	second := make(chan *httptest.ResponseRecorder, 1)
	go func() { second <- fixture.app.request("POST", "/appointments", body) }()
	select {
	case response := <-second:
		if response.Code != http.StatusConflict {
			t.Fatalf("second booking of a held slot = %d %s", response.Code, response.Body)
		}
	case <-arrived:
		t.Fatal("a second proposal reached SALE for a slot that was already held")
	case <-time.After(5 * time.Second):
		t.Fatal("second booking did not finish")
	}
	once.Do(func() { close(release) })
	if response := <-first; response.Code != http.StatusCreated {
		t.Fatalf("first booking = %d %s", response.Code, response.Body)
	}
}

func TestPaymentForUnknownChargeIsReportedWithoutPayer(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	var logs bytes.Buffer
	service := citas.New(fixture.app.db, fixture.app.core.Client(t, "citas"), sale.Origins{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	events, err := sale.Receiver(fixture.app.db, slog.New(slog.DiscardHandler), "citas", saletest.Secret, sale.Handlers{
		sale.PaymentPaid: service.PaymentPaid,
	})
	if err != nil {
		t.Fatal(err)
	}
	paymentID, chargeID := uuid.New(), uuid.New()
	status := saletest.SendEvent(t, events, "evt_unknown_charge", sale.PaymentPaid, sale.Payment{
		InstallID: fixture.install, PaymentID: paymentID, PayerRef: "payer-reference-1",
		Metadata: map[string]string{"charge_id": chargeID.String()},
	})
	if status != http.StatusNoContent {
		t.Fatalf("payment.paid = %d", status)
	}
	line := logs.String()
	for _, want := range []string{`"level":"ERROR"`, chargeID.String(), paymentID.String(), fixture.install.String()} {
		if !strings.Contains(line, want) {
			t.Errorf("log %q does not mention %q", line, want)
		}
	}
	if strings.Contains(line, "payer-reference-1") {
		t.Errorf("log %q contains the payer reference", line)
	}
}
