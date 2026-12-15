package propina

import (
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"

	"modulo/kit/sale"
)

//go:embed screens
var files embed.FS

var pages = template.Must(template.ParseFS(files, "screens/*.html"))

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.showBill("¿Cuánto es tu cuenta?", s.origins.Customer))
	mux.HandleFunc("GET /team", s.showBill("Arma la cuenta", s.origins.Team))
	mux.HandleFunc("POST /proposals", s.propose)
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, _ *http.Request) {
		sale.Render(w, s.log, pages, "settings.html", s.origins.Merchant, map[string]any{"MaxPercents": maxPercents})
	})
	mux.HandleFunc("GET /settings/percents", s.sale.AsMerchant(s.log, s.readSettings))
	mux.HandleFunc("PUT /settings/percents", s.sale.AsMerchant(s.log, s.saveSettings))
	mux.HandleFunc("GET /{script}", func(w http.ResponseWriter, r *http.Request) {
		switch name := r.PathValue("script"); name {
		case "bill.js", "settings.js":
			http.ServeFileFS(w, r, files, "screens/"+name)
		default:
			http.NotFound(w, r)
		}
	})
}

// showBill enseña la misma pantalla a quien paga y al equipo: solo cambian el título y desde dónde se abre.
func (s *Service) showBill(title, origin string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		install, err := sale.InstallID(r)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		percents, err := s.Percents(r.Context(), install)
		if err != nil {
			s.log.Error("abrir la cuenta", "error", err)
			http.Error(w, "No pudimos abrir esta pantalla.", http.StatusInternalServerError)
			return
		}
		sale.Render(w, s.log, pages, "bill.html", origin, map[string]any{"Title": title, "Percents": percents, "MaxBill": maxBillCents / 100})
	}
}

func (s *Service) propose(w http.ResponseWriter, r *http.Request) {
	var bill Bill
	if !sale.ReadJSON(w, r, &bill) {
		return
	}
	proposal, err := s.Propose(r.Context(), sale.Pass(r), bill)
	if errors.Is(err, ErrInvalidBill) {
		sale.ReplyError(w, http.StatusBadRequest, fmt.Sprintf("Escribe una cuenta de $0.01 a $%d y elige una de las propinas.", maxBillCents/100))
		return
	}
	sale.ReplyProposal(w, s.log, proposal, err)
}

func (s *Service) readSettings(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	percents, err := s.Percents(r.Context(), merchant.InstallID)
	if err != nil {
		s.fail(w, err)
		return
	}
	earned, err := s.Earned(r.Context(), merchant.InstallID)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"percents": percents, "earned_cents": earned})
}

func (s *Service) saveSettings(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var in struct {
		Percents []int `json:"percents"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	err := s.SetPercents(r.Context(), merchant.InstallID, in.Percents)
	switch {
	case errors.Is(err, ErrInvalidPercents):
		sale.ReplyError(w, http.StatusBadRequest, fmt.Sprintf("Escribe de 1 a %d porcentajes, cada uno de 1 a %d.", maxPercents, maxPercent))
	case err != nil:
		s.fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	s.log.Error("configurar la propina", "error", err)
	sale.ReplyError(w, http.StatusInternalServerError, "Algo falló. Intenta otra vez.")
}
