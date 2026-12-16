package citas

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"modulo/kit/sale"
)

func (s *Service) Routes(mux *http.ServeMux) {
	s.registerScreens(mux)
	mux.HandleFunc("GET /catalog", s.sale.AsCustomer(s.log, s.publicCatalog))
	mux.HandleFunc("GET /slots", s.sale.AsCustomer(s.log, s.publicSlots))
	mux.HandleFunc("POST /appointments", s.sale.AsCustomer(s.log, s.proposeAppointment))
	mux.HandleFunc("GET /appointments/{folio}", s.sale.AsCustomer(s.log, s.customerAppointment))
	mux.HandleFunc("POST /appointments/{folio}/rest", s.sale.AsCustomer(s.log, s.proposeCustomerRest))
	mux.HandleFunc("GET /team/appointments/{folio}", s.sale.AsTeam(s.log, s.teamAppointment))
	mux.HandleFunc("POST /team/appointments/{folio}/rest", s.sale.AsTeam(s.log, s.proposeTeamRest))
	mux.HandleFunc("GET /settings/services", s.sale.AsMerchant(s.log, s.readServices))
	mux.HandleFunc("POST /settings/services", s.sale.AsMerchant(s.log, s.addService))
	mux.HandleFunc("PUT /settings/services/{id}", s.sale.AsMerchant(s.log, s.updateService))
	mux.HandleFunc("DELETE /settings/services/{id}", s.sale.AsMerchant(s.log, s.deactivateService))
	mux.HandleFunc("GET /settings/rules", s.sale.AsMerchant(s.log, s.readRules))
	mux.HandleFunc("PUT /settings/rules", s.sale.AsMerchant(s.log, s.saveRules))
	mux.HandleFunc("POST /settings/rules/preview", s.sale.AsMerchant(s.log, s.previewRules))
	mux.HandleFunc("GET /settings/agenda", s.sale.AsMerchant(s.log, s.readAgenda))
	mux.HandleFunc("GET /settings/week", s.sale.AsMerchant(s.log, s.readWeek))
	mux.HandleFunc("POST /settings/appointments/{id}/cancel", s.sale.AsMerchant(s.log, s.cancelAppointment))
	mux.HandleFunc("POST /settings/appointments/{id}/refunded", s.sale.AsMerchant(s.log, s.refundAppointment))
	mux.HandleFunc("POST /settings/appointments/{id}/no-show", s.sale.AsMerchant(s.log, s.noShowAppointment))
	mux.HandleFunc("POST /settings/appointments/{id}/cash", s.sale.AsMerchant(s.log, s.cashAppointment))
}

func (s *Service) readServices(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	services, err := s.ListServices(r.Context(), merchant.InstallID, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"services": services})
}

func (s *Service) addService(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var service ServiceItem
	if !sale.ReadJSON(w, r, &service) {
		return
	}
	id, err := s.AddService(r.Context(), merchant.InstallID, service)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusCreated, map[string]uuid.UUID{"id": id})
}

func (s *Service) updateService(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos ese servicio.")
		return
	}
	var in struct {
		Name       string `json:"name"`
		Minutes    int    `json:"minutes"`
		PriceCents int64  `json:"price_cents"`
		Active     *bool  `json:"active"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if in.Active == nil {
		s.fail(w, ErrInvalidService)
		return
	}
	if err := s.UpdateService(r.Context(), merchant.InstallID, id, ServiceItem{
		Name: in.Name, Minutes: in.Minutes, PriceCents: in.PriceCents, Active: *in.Active,
	}); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) deactivateService(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos ese servicio.")
		return
	}
	if err := s.DeactivateService(r.Context(), merchant.InstallID, id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) readRules(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	rule, err := s.Rules(r.Context(), merchant.InstallID)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, rule)
}

func (s *Service) saveRules(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var rule Rule
	if !sale.ReadJSON(w, r, &rule) {
		return
	}
	if err := s.SetRules(r.Context(), merchant.InstallID, rule); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) previewRules(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var in struct {
		ServiceID    uuid.UUID `json:"service_id"`
		DepositKind  string    `json:"deposit_kind"`
		DepositValue int64     `json:"deposit_value"`
		RefundHours  int       `json:"refund_hours"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if in.ServiceID == uuid.Nil {
		sale.ReplyError(w, http.StatusBadRequest, "Elige un servicio para ver el anticipo.")
		return
	}
	deposit, text, err := s.Preview(r.Context(), merchant.InstallID, in.ServiceID, in.DepositKind, in.DepositValue, in.RefundHours)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"deposit_cents": deposit, "deposit_text": text})
}

func (s *Service) readAgenda(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	agenda, err := s.Agenda(r.Context(), merchant.InstallID, r.URL.Query().Get("date"))
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, agenda)
}

func (s *Service) readWeek(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	summary, err := s.Week(r.Context(), merchant.InstallID, r.URL.Query().Get("start"))
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, summary)
}

func (s *Service) cancelAppointment(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos esa cita.")
		return
	}
	var in struct {
		Refund *bool `json:"refund"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if in.Refund == nil {
		sale.ReplyError(w, http.StatusBadRequest, "Elige si devuelves el anticipo.")
		return
	}
	if err := s.CancelAppointment(r.Context(), merchant.InstallID, id, *in.Refund); err != nil {
		if !s.appointmentActionError(w, err) {
			s.fail(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) refundAppointment(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos esa cita.")
		return
	}
	if err := s.MarkAppointmentRefunded(r.Context(), merchant.InstallID, id); err != nil {
		if !s.appointmentActionError(w, err) {
			s.fail(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) noShowAppointment(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos esa cita.")
		return
	}
	if err := s.MarkAppointmentNoShow(r.Context(), merchant.InstallID, id); err != nil {
		if !s.appointmentActionError(w, err) {
			s.fail(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) cashAppointment(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "No encontramos esa cita.")
		return
	}
	var in struct {
		AmountCents *int64 `json:"amount_cents"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if in.AmountCents == nil {
		sale.ReplyError(w, http.StatusBadRequest, "Revisa el monto del resto.")
		return
	}
	if err := s.RecordAppointmentCash(r.Context(), merchant.InstallID, id, *in.AmountCents); err != nil {
		if !s.appointmentActionError(w, err) {
			s.fail(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) appointmentActionError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, ErrNotFound):
		sale.ReplyError(w, http.StatusNotFound, "No encontramos esa cita.")
	case errors.Is(err, ErrRestNotBooked):
		sale.ReplyError(w, http.StatusConflict, "Esta cita ya no está apartada.")
	case errors.Is(err, ErrRestNoRemainder):
		sale.ReplyError(w, http.StatusConflict, "Esta cita no tiene resto pendiente.")
	case errors.Is(err, ErrAppointmentNotRefundPending):
		sale.ReplyError(w, http.StatusConflict, "Esta cita no está por devolver.")
	case errors.Is(err, ErrAppointmentNotStarted):
		sale.ReplyError(w, http.StatusConflict, "Esta cita todavía no empieza.")
	default:
		var amountChanged *CashAmountChangedError
		if !errors.As(err, &amountChanged) {
			return false
		}
		sale.Reply(w, http.StatusConflict, map[string]any{
			"error":        "El resto cambió. Revisa el monto y vuelve a confirmar.",
			"amount_cents": amountChanged.AmountCents,
		})
	}
	return true
}

func (s *Service) publicCatalog(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	catalog, err := s.PublicCatalog(r.Context(), customer.InstallID)
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, catalog)
}

func (s *Service) publicSlots(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	serviceID, err := parseID(r.URL.Query().Get("service_id"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "Elige un servicio y una fecha.")
		return
	}
	slots, err := s.Slots(r.Context(), customer.InstallID, serviceID, r.URL.Query().Get("date"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if slots == nil {
		slots = make([]time.Time, 0)
	}
	sale.Reply(w, http.StatusOK, slots)
}

func (s *Service) proposeAppointment(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	var in struct {
		ServiceID    uuid.UUID `json:"service_id"`
		StartsAt     time.Time `json:"starts_at"`
		PriceCents   *int64    `json:"price_cents"`
		DepositCents *int64    `json:"deposit_cents"`
		RefundHours  *int      `json:"refund_hours"`
	}
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if in.PriceCents == nil || in.DepositCents == nil || in.RefundHours == nil {
		sale.ReplyError(w, http.StatusBadRequest, "Revisa la cotización de tu cita y vuelve a intentarlo.")
		return
	}
	proposal, err := s.ProposeAppointment(
		r.Context(), sale.Pass(r), customer.InstallID, in.ServiceID, in.StartsAt,
		*in.PriceCents, *in.DepositCents, *in.RefundHours,
	)
	if errors.Is(err, ErrSlotTaken) {
		sale.ReplyError(w, http.StatusConflict, "Esa hora se acaba de ocupar. Elige otra.")
		return
	}
	var depositChanged *DepositChangedError
	if errors.As(err, &depositChanged) {
		sale.Reply(w, http.StatusConflict, map[string]any{
			"error": depositChanged.Error(), "price_cents": depositChanged.PriceCents,
			"deposit_cents": depositChanged.DepositCents, "refund_hours": depositChanged.RefundHours,
			"deposit_text": depositChanged.DepositText,
		})
		return
	}
	if errors.Is(err, ErrInvalidAppointment) {
		sale.ReplyError(w, http.StatusBadRequest, "Elige un servicio y una hora disponibles.")
		return
	}
	if errors.Is(err, ErrNotFound) {
		sale.ReplyError(w, http.StatusNotFound, "No encontramos ese servicio.")
		return
	}
	if err != nil {
		var rejected *sale.RejectedError
		switch {
		case errors.As(err, &rejected):
			sale.ReplyError(w, http.StatusConflict, rejected.Message)
		default:
			s.log.Error("proponer anticipo", "error", err)
			sale.ReplyError(w, http.StatusBadGateway, "No pudimos preparar tu cita. Intenta otra vez.")
		}
		return
	}
	sale.Reply(w, http.StatusCreated, map[string]string{
		"folio": proposal.Folio, "proposal_id": proposal.ProposalID,
	})
}

func (s *Service) customerAppointment(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	s.replyAppointment(w, r, customer.InstallID)
}

func (s *Service) teamAppointment(w http.ResponseWriter, r *http.Request, team sale.Team) {
	s.replyAppointment(w, r, team.InstallID)
}

func (s *Service) replyAppointment(w http.ResponseWriter, r *http.Request, install uuid.UUID) {
	appointment, err := s.Appointment(r.Context(), install, r.PathValue("folio"))
	if errors.Is(err, ErrNotFound) {
		sale.ReplyError(w, http.StatusNotFound, "No encontramos ese folio.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, appointment)
}

func (s *Service) proposeCustomerRest(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	s.proposeRest(w, r, customer.InstallID, sale.CustomerScreen)
}

func (s *Service) proposeTeamRest(w http.ResponseWriter, r *http.Request, team sale.Team) {
	s.proposeRest(w, r, team.InstallID, sale.TeamScreen)
}

func (s *Service) proposeRest(w http.ResponseWriter, r *http.Request, install uuid.UUID, screen sale.Screen) {
	proposalID, err := s.ProposeRest(r.Context(), sale.Pass(r), install, r.PathValue("folio"), screen)
	switch {
	case errors.Is(err, ErrNotFound):
		sale.ReplyError(w, http.StatusNotFound, "No encontramos ese folio.")
	case errors.Is(err, ErrRestAlreadyPaid):
		sale.ReplyError(w, http.StatusConflict, "Esta cita ya está pagada")
	case errors.Is(err, ErrRestNotBooked):
		sale.ReplyError(w, http.StatusConflict, "Esta cita no está apartada")
	case errors.Is(err, ErrRestNoRemainder):
		sale.ReplyError(w, http.StatusConflict, "Esta cita no tiene resto pendiente.")
	case errors.Is(err, ErrInvalidAppointment):
		sale.ReplyError(w, http.StatusBadRequest, "Revisa el folio de tu cita.")
	case err != nil:
		var rejected *sale.RejectedError
		if errors.As(err, &rejected) {
			sale.ReplyError(w, http.StatusConflict, rejected.Message)
			return
		}
		s.log.Error("proponer resto", "error", err)
		sale.ReplyError(w, http.StatusBadGateway, "No pudimos preparar el resto. Intenta otra vez.")
	default:
		sale.Reply(w, http.StatusCreated, map[string]string{"proposal_id": proposalID})
	}
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidService):
		sale.ReplyError(w, http.StatusBadRequest, "Revisa el nombre, la duración y el precio del servicio.")
	case errors.Is(err, ErrInvalidRule):
		sale.ReplyError(w, http.StatusBadRequest, "Revisa el anticipo, los días y el horario.")
	case errors.Is(err, ErrServiceLimit):
		sale.ReplyError(w, http.StatusConflict, "Ya tienes 50 servicios activos.")
	case errors.Is(err, ErrNotFound):
		sale.ReplyError(w, http.StatusNotFound, "No encontramos ese servicio.")
	case errors.Is(err, ErrInvalidDate):
		sale.ReplyError(w, http.StatusBadRequest, "Elige una fecha válida.")
	case errors.Is(err, ErrInvalidWeek):
		sale.ReplyError(w, http.StatusBadRequest, "Elige el lunes de una semana pasada o de esta semana.")
	default:
		s.log.Error("configurar citas", "error", err)
		sale.ReplyError(w, http.StatusInternalServerError, "Algo falló. Intenta otra vez.")
	}
}

func parseID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid id: %w", err)
	}
	return id, nil
}
