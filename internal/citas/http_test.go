package citas_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/internal/citas"
	"modulo/kit/sale"
	"modulo/kit/saletest"
	"modulo/migrations"
)

type testApp struct {
	core   *saletest.Core
	db     *pgxpool.Pool
	routes *http.ServeMux
	events http.Handler
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	db, core := saletest.DB(t, migrations.FS), saletest.NewCore(t)
	origins := sale.Origins{
		Customer: "https://sale.example",
		Team:     "https://cobros.example",
		Merchant: "https://negocio.example",
	}
	service := citas.New(db, core.Client(t, "citas"), origins, slog.New(slog.DiscardHandler))
	routes := http.NewServeMux()
	service.Routes(routes)
	events, err := sale.Receiver(db, slog.New(slog.DiscardHandler), "citas", saletest.Secret, sale.Handlers{
		sale.PaymentPaid: service.PaymentPaid,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &testApp{core: core, db: db, routes: routes, events: events}
}

func (a *testApp) request(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-pass")
	w := httptest.NewRecorder()
	a.routes.ServeHTTP(w, r)
	return w
}

func (a *testApp) merchant(install uuid.UUID) {
	a.core.SignIn(&sale.Merchant{InstallID: install})
}

func (a *testApp) signOut() {
	a.core.SignIn(nil)
}

func TestMerchantServicesAndRulesStayWithinTheirInstall(t *testing.T) {
	app := newTestApp(t)
	owner, other := uuid.New(), uuid.New()
	app.signOut()
	if w := app.request("GET", "/settings/services", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated settings read returned %d", w.Code)
	}
	if w := app.request("POST", "/settings/services", `{"name":"Corte","minutes":30,"price_cents":20000}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated service create returned %d", w.Code)
	}
	app.merchant(owner)
	var empty struct {
		Services []json.RawMessage `json:"services"`
	}
	w := app.request("GET", "/settings/services", "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &empty) != nil || len(empty.Services) != 0 {
		t.Fatalf("unauthenticated request created a service: %d %s", w.Code, w.Body)
	}
	serviceResponse := app.request("POST", "/settings/services", `{"name":"Corte","minutes":30,"price_cents":20000}`)
	if serviceResponse.Code != http.StatusCreated {
		t.Fatalf("create service returned %d: %s", serviceResponse.Code, serviceResponse.Body)
	}
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(serviceResponse.Body.Bytes(), &created); err != nil || created.ID == uuid.Nil {
		t.Fatalf("create service response = %s (%v)", serviceResponse.Body, err)
	}
	ruleBody := `{"deposit_kind":"fixed","deposit_value":7000,"refund_hours":3,"open_days":[1,2,3,4,5,6],"opens_at":"10:00","closes_at":"19:00","capacity":1,"days_ahead":14}`
	if w := app.request("PUT", "/settings/rules", ruleBody); w.Code != http.StatusNoContent {
		t.Fatalf("save rules returned %d: %s", w.Code, w.Body)
	}

	app.merchant(other)
	var services struct {
		Services []struct {
			ID uuid.UUID `json:"id"`
		} `json:"services"`
	}
	w = app.request("GET", "/settings/services", "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &services) != nil || len(services.Services) != 0 {
		t.Fatalf("other install read services: %d %s", w.Code, w.Body)
	}
	if w := app.request("PUT", "/settings/services/"+created.ID.String(), `{"name":"Otro","minutes":30,"price_cents":20000,"active":true}`); w.Code != http.StatusNotFound {
		t.Fatalf("other install changed service: %d %s", w.Code, w.Body)
	}
	var otherRules citas.Rule
	w = app.request("GET", "/settings/rules", "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &otherRules) != nil || otherRules.DepositValue != 5000 {
		t.Fatalf("other install read owner rules: %d %s", w.Code, w.Body)
	}
	if w := app.request("PUT", "/settings/rules", strings.Replace(ruleBody, `"deposit_value":7000`, `"deposit_value":9000`, 1)); w.Code != http.StatusNoContent {
		t.Fatalf("other install saved its own rules: %d %s", w.Code, w.Body)
	}

	app.merchant(owner)
	var rules citas.Rule
	w = app.request("GET", "/settings/rules", "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &rules) != nil ||
		rules.DepositKind != "fixed" || rules.DepositValue != 7000 || rules.RefundHours != 3 {
		t.Fatalf("other install changed owner rules: %d %s", w.Code, w.Body)
	}
	if w := app.request("PUT", "/settings/services/"+created.ID.String(), `{"name":"Corte premium","minutes":45,"price_cents":25000,"active":true}`); w.Code != http.StatusNoContent {
		t.Fatalf("owner could not update service: %d %s", w.Code, w.Body)
	}
	var updated struct {
		Services []citas.ServiceItem `json:"services"`
	}
	w = app.request("GET", "/settings/services", "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &updated) != nil ||
		len(updated.Services) != 1 || updated.Services[0].Name != "Corte premium" ||
		updated.Services[0].Minutes != 45 || updated.Services[0].PriceCents != 25000 {
		t.Fatalf("updated service = %d %s", w.Code, w.Body)
	}
	if w := app.request("DELETE", "/settings/services/"+created.ID.String(), ""); w.Code != http.StatusNoContent {
		t.Fatalf("deactivate service returned %d: %s", w.Code, w.Body)
	}
	app.customer(owner)
	w = app.request("GET", "/catalog", "")
	var catalog struct {
		Services []json.RawMessage `json:"services"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &catalog) != nil || len(catalog.Services) != 0 {
		t.Fatalf("inactive service appeared in catalog: %d %s", w.Code, w.Body)
	}
}

func TestDefaultRules(t *testing.T) {
	app := newTestApp(t)
	app.merchant(uuid.New())
	w := app.request("GET", "/settings/rules", "")
	var rule citas.Rule
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &rule) != nil {
		t.Fatalf("read default rules = %d %s", w.Code, w.Body)
	}
	if rule.DepositKind != "fixed" || rule.DepositValue != 5000 || rule.RefundHours != 3 ||
		rule.OpensAt != "10:00" || rule.ClosesAt != "19:00" || rule.Capacity != 1 || rule.DaysAhead != 14 ||
		len(rule.OpenDays) != 6 {
		t.Fatalf("default rules = %+v", rule)
	}
	for i, day := range rule.OpenDays {
		if day != i+1 {
			t.Fatalf("default open days = %v", rule.OpenDays)
		}
	}
}

func TestServiceAndRuleBounds(t *testing.T) {
	app := newTestApp(t)
	app.merchant(uuid.New())
	for _, body := range []string{
		`{"name":"","minutes":30,"price_cents":20000}`,
		`{"name":"Corte","minutes":14,"price_cents":20000}`,
		`{"name":"Corte","minutes":30,"price_cents":99}`,
		`{"name":"Corte","minutes":30,"price_cents":2000001}`,
		`{"name":"12345678901234567890123456789012345678901","minutes":30,"price_cents":20000}`,
	} {
		if w := app.request("POST", "/settings/services", body); w.Code != http.StatusBadRequest {
			t.Errorf("invalid service %s returned %d: %s", body, w.Code, w.Body)
		}
	}
	for _, body := range []string{
		`{"deposit_kind":"fixed","deposit_value":99,"refund_hours":3,"open_days":[1],"opens_at":"10:00","closes_at":"19:00","capacity":1,"days_ahead":14}`,
		`{"deposit_kind":"percent","deposit_value":9,"refund_hours":3,"open_days":[1],"opens_at":"10:00","closes_at":"19:00","capacity":1,"days_ahead":14}`,
		`{"deposit_kind":"full","deposit_value":0,"refund_hours":2,"open_days":[1],"opens_at":"10:00","closes_at":"19:00","capacity":1,"days_ahead":14}`,
		`{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1,1],"opens_at":"10:00","closes_at":"19:00","capacity":1,"days_ahead":14}`,
		`{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1],"opens_at":"10:15","closes_at":"19:00","capacity":1,"days_ahead":14}`,
		`{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1],"opens_at":"10:00","closes_at":"10:00","capacity":1,"days_ahead":14}`,
		`{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1],"opens_at":"10:00","closes_at":"19:00","capacity":6,"days_ahead":14}`,
		`{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1],"opens_at":"10:00","closes_at":"19:00","capacity":1,"days_ahead":15}`,
	} {
		if w := app.request("PUT", "/settings/rules", body); w.Code != http.StatusBadRequest {
			t.Errorf("invalid rules %s returned %d: %s", body, w.Code, w.Body)
		}
	}
	for i := range 50 {
		body := fmt.Sprintf(`{"name":"Servicio %d","minutes":30,"price_cents":20000}`, i+1)
		if w := app.request("POST", "/settings/services", body); w.Code != http.StatusCreated {
			t.Fatalf("create service %d returned %d: %s", i+1, w.Code, w.Body)
		}
	}
	if w := app.request("POST", "/settings/services", `{"name":"Servicio 51","minutes":30,"price_cents":20000}`); w.Code != http.StatusConflict {
		t.Fatalf("service limit returned %d: %s", w.Code, w.Body)
	}
}

func TestCatalogPreviewAndSlots(t *testing.T) {
	app := newTestApp(t)
	install := uuid.New()
	app.merchant(install)
	app.customer(install)
	serviceResponse := app.request("POST", "/settings/services", `{"name":"Corte","minutes":30,"price_cents":20000}`)
	if serviceResponse.Code != http.StatusCreated {
		t.Fatalf("create service returned %d: %s", serviceResponse.Code, serviceResponse.Body)
	}
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(serviceResponse.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	ruleBody := `{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1,2,3,4,5,6,7],"opens_at":"10:00","closes_at":"13:00","capacity":1,"days_ahead":14}`
	if w := app.request("PUT", "/settings/rules", ruleBody); w.Code != http.StatusNoContent {
		t.Fatalf("save rules returned %d: %s", w.Code, w.Body)
	}
	previewBody := fmt.Sprintf(`{"service_id":%q,"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3}`, created.ID)
	w := app.request("POST", "/settings/rules/preview", previewBody)
	var preview struct {
		DepositCents int64  `json:"deposit_cents"`
		DepositText  string `json:"deposit_text"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil ||
		preview.DepositCents != 5000 || !strings.Contains(preview.DepositText, "Anticipo de $50.") {
		t.Fatalf("preview = %d %s", w.Code, w.Body)
	}

	query := url.Values{"install_id": {install.String()}}
	w = app.request("GET", "/catalog?"+query.Encode(), "")
	var catalog struct {
		Services []struct {
			ID           uuid.UUID `json:"id"`
			DepositCents int64     `json:"deposit_cents"`
			DepositText  string    `json:"deposit_text"`
			RefundHours  int       `json:"refund_hours"`
		} `json:"services"`
		OpenDays []string `json:"open_days"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &catalog) != nil ||
		len(catalog.Services) != 1 || catalog.Services[0].DepositCents != 5000 ||
		catalog.Services[0].RefundHours != 3 ||
		!strings.Contains(catalog.Services[0].DepositText, "Si cancelas al menos 3 horas antes") || len(catalog.OpenDays) == 0 {
		t.Fatalf("catalog = %d %s", w.Code, w.Body)
	}

	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Now().In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	query.Set("service_id", created.ID.String())
	query.Set("date", date)
	w = app.request("GET", "/slots?"+query.Encode(), "")
	var slots []time.Time
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &slots) != nil || len(slots) == 0 {
		t.Fatalf("slots = %d %s", w.Code, w.Body)
	}
}

func TestSlotsExcludeBusyAppointments(t *testing.T) {
	app := newTestApp(t)
	install := uuid.New()
	app.merchant(install)
	app.customer(install)
	serviceResponse := app.request("POST", "/settings/services", `{"name":"Corte","minutes":30,"price_cents":20000}`)
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	if serviceResponse.Code != http.StatusCreated || json.Unmarshal(serviceResponse.Body.Bytes(), &created) != nil {
		t.Fatalf("create service = %d %s", serviceResponse.Code, serviceResponse.Body)
	}
	ruleBody := `{"deposit_kind":"fixed","deposit_value":5000,"refund_hours":3,"open_days":[1,2,3,4,5,6,7],"opens_at":"10:00","closes_at":"13:00","capacity":1,"days_ahead":14}`
	if w := app.request("PUT", "/settings/rules", ruleBody); w.Code != http.StatusNoContent {
		t.Fatalf("save rules = %d %s", w.Code, w.Body)
	}
	loc, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	tomorrow := time.Now().In(loc).AddDate(0, 0, 1)
	start := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 10, 0, 0, 0, loc)
	for i, appointment := range []struct {
		status    string
		start     time.Time
		holdUntil time.Time
	}{
		{"booked", start, time.Time{}},
		{"held", start.Add(30 * time.Minute), time.Now().Add(-time.Hour)},
		{"held", start.Add(time.Hour), time.Now().Add(time.Hour)},
		{"cancelled", start.Add(90 * time.Minute), time.Time{}},
	} {
		folio := fmt.Sprintf("C-%c23456", "2345"[i])
		_, err := app.db.Exec(t.Context(), `
			INSERT INTO appointments (
				id, install_id, folio, service_id, service_name, minutes, price_cents,
				deposit_cents, refund_hours, starts_at, status, hold_until
			) VALUES ($1, $2, $3, $4, 'Corte', 30, 20000, 5000, 3, $5, $6, nullif($7::timestamptz, '0001-01-01T00:00:00Z'))`,
			uuid.New(), install, folio, created.ID, appointment.start,
			appointment.status, appointment.holdUntil)
		if err != nil {
			t.Fatalf("insert appointment: %v", err)
		}
	}
	query := url.Values{
		"install_id": {install.String()},
		"service_id": {created.ID.String()},
		"date":       {tomorrow.Format("2006-01-02")},
	}
	w := app.request("GET", "/slots?"+query.Encode(), "")
	var slots []time.Time
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &slots) != nil {
		t.Fatalf("slots = %d %s", w.Code, w.Body)
	}
	got := make(map[string]bool, len(slots))
	for _, slot := range slots {
		got[slot.In(loc).Format("15:04")] = true
	}
	for slot, want := range map[string]bool{"10:00": false, "10:30": true, "11:00": false, "11:30": true} {
		if got[slot] != want {
			t.Errorf("slot %s available = %v, want %v", slot, got[slot], want)
		}
	}
}

func (a *testApp) customer(install uuid.UUID) {
	a.core.OpenAsCustomer(&sale.Customer{InstallID: install})
}

func (a *testApp) team(install uuid.UUID) {
	a.core.SignInTeam(&sale.Team{InstallID: install})
}
