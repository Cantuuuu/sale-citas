package citas

import (
	"embed"
	"html/template"
	"net/http"

	"modulo/kit/sale"
)

//go:embed screens
var screenFiles embed.FS

var pages = template.Must(template.ParseFS(screenFiles, "screens/*.html"))

func (s *Service) registerScreens(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		s.publicScreen(w, r, "customer.html", s.origins.Customer)
	})
	mux.HandleFunc("GET /team", func(w http.ResponseWriter, r *http.Request) {
		s.publicScreen(w, r, "team.html", s.origins.Team)
	})
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, _ *http.Request) {
		sale.Render(w, s.log, pages, "settings.html", s.origins.Merchant, nil)
	})
	mux.HandleFunc("GET /{asset}", s.serveAsset)
}

func (s *Service) publicScreen(w http.ResponseWriter, r *http.Request, page, origin string) {
	if _, err := sale.InstallID(r); err != nil {
		http.NotFound(w, r)
		return
	}
	sale.Render(w, s.log, pages, page, origin, nil)
}

func (s *Service) serveAsset(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("asset") {
	case "settings.js", "customer.js", "team.js":
		http.ServeFileFS(w, r, screenFiles, "screens/"+r.PathValue("asset"))
	default:
		http.NotFound(w, r)
	}
}
