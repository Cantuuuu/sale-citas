package sale_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/google/uuid"

	"modulo/kit/sale"
	"modulo/kit/saletest"
)

func TestSoloSeEnsenaLoQueLaPersonaPuedeCorregir(t *testing.T) {
	var status int
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sale.Reply(w, status, map[string]any{"error": map[string]string{"code": "x", "message": "texto"}})
	}))
	defer core.Close()
	client, err := sale.NewClient(core.URL, "ejemplo", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}
	for code, isForPeople := range map[int]bool{400: true, 409: true, 429: true, 401: false, 403: false, 500: false} {
		status = code
		_, err := client.Propose(t.Context(), sale.Proposal{AmountCents: 1})
		var rejected *sale.RejectedError
		if err == nil || errors.As(err, &rejected) != isForPeople {
			t.Errorf("%d: %v", code, err)
		}
	}
}

func TestElEjemploDelContratoTraeElQR(t *testing.T) {
	body, err := os.ReadFile("../contract/examples/payment.paid.json")
	if err != nil {
		t.Fatal(err)
	}
	var event struct{ Data sale.Payment }
	if err := json.Unmarshal(body, &event); err != nil {
		t.Fatal(err)
	}
	if event.Data.Point == nil || event.Data.Point.Name != "Mesa 4" || event.Data.Point.ID == uuid.Nil {
		t.Errorf("QR: %+v", event.Data.Point)
	}
}
