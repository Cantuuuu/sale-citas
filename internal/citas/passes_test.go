package citas_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"modulo/kit/sale"
)

func TestEachScreenOnlyReachesItsOwnRoutes(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	folio := proposal.Folio
	customerRoutes := [][2]string{
		{"GET", "/catalog"}, {"GET", "/slots"}, {"POST", "/appointments"},
		{"GET", "/appointments/" + folio}, {"POST", "/appointments/" + folio + "/rest"},
	}
	teamRoutes := [][2]string{
		{"GET", "/team/appointments/" + folio}, {"POST", "/team/appointments/" + folio + "/rest"},
	}

	// Only the team and the owner have a pass: nothing the customer screen reaches may answer.
	fixture.app.core.OpenAsCustomer(nil)
	for _, route := range customerRoutes {
		if response := fixture.app.request(route[0], route[1], "{}"); response.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a customer pass = %d, want 401", route[0], route[1], response.Code)
		}
	}
	fixture.app.customer(fixture.install)
	fixture.app.core.SignInTeam(nil)
	for _, route := range teamRoutes {
		if response := fixture.app.request(route[0], route[1], "{}"); response.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a team pass = %d, want 401", route[0], route[1], response.Code)
		}
	}
	if got := len(fixture.app.core.Proposals()); got != 1 {
		t.Fatalf("a refused pass still reached SALE: %d proposals, want only the deposit", got)
	}
}

func TestInstallComesFromThePassNotFromTheRequest(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	other := uuid.New()
	body := `{"install_id":"` + other.String() + `","service_id":"` + fixture.serviceID.String() +
		`","starts_at":"` + fixture.startsAt.Format("2006-01-02T15:04:05Z07:00") +
		`","price_cents":20000,"deposit_cents":5000,"refund_hours":3}`
	if response := fixture.app.request("POST", "/appointments?install_id="+other.String(), body); response.Code != http.StatusCreated {
		t.Fatalf("book = %d %s", response.Code, response.Body)
	}
	if mine := fixture.count(t, "appointments"); mine != 1 {
		t.Fatalf("appointments for the pass install = %d", mine)
	}
	var elsewhere int
	if err := fixture.app.db.QueryRow(t.Context(), `SELECT count(*) FROM appointments WHERE install_id = $1`, other).Scan(&elsewhere); err != nil || elsewhere != 0 {
		t.Fatalf("appointments for the install in the request = %d (%v)", elsewhere, err)
	}
	if proposed := fixture.app.core.Proposals()[0]; proposed.InstallID != fixture.install || proposed.Screen != sale.CustomerScreen {
		t.Fatalf("proposal install/screen = %s/%s", proposed.InstallID, proposed.Screen)
	}
}

func TestRestProposalsNameTheScreenThatAsked(t *testing.T) {
	for _, test := range []struct {
		route  string
		screen sale.Screen
	}{
		{"/appointments", sale.CustomerScreen},
		{"/team/appointments", sale.TeamScreen},
	} {
		t.Run(string(test.screen), func(t *testing.T) {
			fixture := newAppointmentFixture(t, 1)
			proposal := fixture.bookAndPay(t, fixture.startsAt)
			if response := fixture.requestRest(t, test.route, proposal.Folio); response.Code != http.StatusCreated {
				t.Fatalf("propose rest = %d %s", response.Code, response.Body)
			}
			proposals := fixture.app.core.Proposals()
			if got := proposals[len(proposals)-1].Screen; got != test.screen {
				t.Fatalf("rest proposal screen = %q, want %q", got, test.screen)
			}
			if !strings.HasPrefix(proposals[0].Concept, "Anticipo ") || proposals[0].Screen != sale.CustomerScreen {
				t.Fatalf("deposit proposal = %+v", proposals[0])
			}
		})
	}
}

func TestTeamLooksUpAnAppointmentOfItsOwnInstallOnly(t *testing.T) {
	fixture := newAppointmentFixture(t, 1)
	proposal := fixture.bookAndPay(t, fixture.startsAt)
	if response := fixture.app.request("GET", "/team/appointments/"+proposal.Folio, ""); response.Code != http.StatusOK {
		t.Fatalf("team lookup = %d %s", response.Code, response.Body)
	}
	fixture.app.team(uuid.New())
	if response := fixture.app.request("GET", "/team/appointments/"+proposal.Folio, ""); response.Code != http.StatusNotFound {
		t.Fatalf("other install team lookup = %d %s", response.Code, response.Body)
	}
}
