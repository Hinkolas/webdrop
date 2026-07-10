// Package httpapi exposes the webdrop session API over HTTP: session CRUD,
// the SSE presence/progress streams, and the two streaming data endpoints
// that rendezvous on a session's relay pipe.
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/hinkolas/webdrop/internal/config"
	"github.com/hinkolas/webdrop/internal/session"
)

type api struct {
	manager *session.Manager
	cfg     config.Config
	log     *slog.Logger
}

// New assembles the full HTTP handler: routes plus logging, panic recovery,
// and (when configured) CORS middleware.
func New(m *session.Manager, cfg config.Config, log *slog.Logger) http.Handler {
	a := &api{manager: m, cfg: cfg, log: log}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("POST /api/sessions", a.createSession)
	mux.HandleFunc("GET /api/sessions/{id}", a.getSession)
	mux.HandleFunc("GET /api/sessions/{id}/events", a.events)
	mux.HandleFunc("POST /api/sessions/{id}/upload", a.upload)
	mux.HandleFunc("GET /api/sessions/{id}/download", a.download)
	mux.HandleFunc("POST /api/sessions/{id}/cancel", a.cancelSession)

	var h http.Handler = mux
	h = withCORS(cfg.AllowedOrigins, h)
	h = withRecovery(log, h)
	h = withLogging(log, h)
	return h
}
