package sale

import (
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

const maxBody = 16 << 10

//go:embed ui/sale.css ui/sale.js
var ui embed.FS

// Origins son las tres apps de SALE. Cada pantalla solo se puede abrir desde la suya.
type Origins struct {
	// Customer es SALE, donde paga el cliente.
	Customer string
	// Team es SALE Cobros.
	Team string
	// Merchant es SALE Negocio.
	Merchant string
}

// UI sirve sale.css y sale.js, los estilos y las funciones que comparten las pantallas.
func UI() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, ui, "ui/"+r.PathValue("file"))
	})
}

// Render dibuja una pantalla que solo se puede abrir desde origin. La plantilla recibe .SaleOrigin además de data.
func Render(w http.ResponseWriter, log *slog.Logger, pages *template.Template, page, origin string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	data["SaleOrigin"] = origin
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors "+origin)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if err := pages.ExecuteTemplate(w, page, data); err != nil {
		log.Error("dibujar la pantalla", "page", page, "error", err)
	}
}

// InstallID lee de la dirección para qué comercio se abrió la pantalla. No prueba nada: solo sirve para enseñar lo público.
func InstallID(r *http.Request) (uuid.UUID, error) {
	return uuid.Parse(r.URL.Query().Get("install_id"))
}

// Pass es el pase que manda sale.js en cada solicitud.
func Pass(r *http.Request) string {
	pass, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return pass
}

// AsMerchant le pregunta a SALE en cada solicitud: cerrar sesión o apagar el módulo cierra también la configuración.
func (c *Client) AsMerchant(log *slog.Logger, next func(http.ResponseWriter, *http.Request, Merchant)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		merchant, err := c.CheckMerchant(r.Context(), Pass(r))
		var rejected *RejectedError
		switch {
		case errors.As(err, &rejected):
			ReplyError(w, http.StatusUnauthorized, "Tu sesión venció. Vuelve a abrir el módulo desde tu panel.")
		case err != nil:
			log.Error("revisar el pase del comercio", "error", err)
			ReplyError(w, http.StatusBadGateway, "No pudimos abrir el módulo. Intenta otra vez.")
		default:
			next(w, r, merchant)
		}
	}
}

// ReplyProposal contesta lo que devolvió Propose, como lo espera propose de sale.js.
func ReplyProposal(w http.ResponseWriter, log *slog.Logger, proposalID string, err error) {
	var rejected *RejectedError
	switch {
	case errors.As(err, &rejected):
		ReplyError(w, http.StatusConflict, rejected.Message)
	case err != nil:
		log.Error("proponer", "error", err)
		ReplyError(w, http.StatusBadGateway, "No pudimos preparar tu pedido. Intenta otra vez.")
	default:
		Reply(w, http.StatusCreated, map[string]string{"proposal_id": proposalID})
	}
}

// ReadJSON lee un cuerpo chico. Si no se entiende, ya contestó el error.
func ReadJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(into); err != nil {
		ReplyError(w, http.StatusBadRequest, "No entendimos la solicitud.")
		return false
	}
	return true
}

// ReplyError contesta con un mensaje que la persona va a leer.
func ReplyError(w http.ResponseWriter, status int, message string) {
	Reply(w, status, map[string]string{"error": message})
}

func Reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
