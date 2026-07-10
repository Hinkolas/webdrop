package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/hinkolas/webdrop/internal/session"
)

type createRequest struct {
	FileName string `json:"fileName"`
	FileSize int64  `json:"fileSize"`
	MimeType string `json:"mimeType"`
}

type createResponse struct {
	SessionID   string `json:"sessionId"`
	SenderToken string `json:"senderToken"`
	ExpiresAt   string `json:"expiresAt"`
}

func (a *api) createSession(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	s, err := a.manager.Create(session.Meta{
		FileName: req.FileName,
		FileSize: req.FileSize,
		MimeType: req.MimeType,
	})
	switch {
	case errors.Is(err, session.ErrInvalidMeta):
		writeError(w, http.StatusBadRequest, "fileName must be non-empty and fileSize non-negative")
		return
	case errors.Is(err, session.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "file exceeds the maximum allowed size")
		return
	case errors.Is(err, session.ErrTooMany):
		writeError(w, http.StatusServiceUnavailable, "too many active sessions, try again later")
		return
	case err != nil:
		a.log.Error("create session", "error", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	writeJSON(w, http.StatusCreated, createResponse{
		SessionID:   s.ID,
		SenderToken: s.SenderToken,
		ExpiresAt:   s.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
	})
}

func (a *api) getSession(w http.ResponseWriter, r *http.Request) {
	s, ok := a.manager.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown or expired session")
		return
	}
	writeJSON(w, http.StatusOK, s.Snapshot())
}

func (a *api) cancelSession(w http.ResponseWriter, r *http.Request) {
	s, ok := a.manager.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown or expired session")
		return
	}
	if err := s.Cancel(r.URL.Query().Get("token")); errors.Is(err, session.ErrBadToken) {
		writeError(w, http.StatusForbidden, "invalid sender token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
