package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/hinkolas/webdrop/internal/session"
)

const heartbeatInterval = 15 * time.Second

// events is the SSE stream carrying presence, state, and progress. The open
// connection itself is the peer's presence; its request context going away is
// how the session observes a disconnect.
func (a *api) events(w http.ResponseWriter, r *http.Request) {
	s, ok := a.manager.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown or expired session")
		return
	}

	role := session.Role(r.URL.Query().Get("role"))
	if role != session.RoleSender && role != session.RoleReceiver {
		writeError(w, http.StatusBadRequest, "role must be sender or receiver")
		return
	}

	ch, snap, err := s.Attach(r.Context(), role, r.URL.Query().Get("token"))
	switch {
	case errors.Is(err, session.ErrTerminal):
		// 204 is the one status that makes EventSource stop reconnecting.
		w.WriteHeader(http.StatusNoContent)
		return
	case errors.Is(err, session.ErrSlotTaken):
		writeError(w, http.StatusConflict, "this link is already open somewhere else")
		return
	case errors.Is(err, session.ErrBadToken):
		writeError(w, http.StatusForbidden, "invalid sender token")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	defer s.Detach(role, ch)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no") // tells nginx not to buffer this response
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	if _, err := fmt.Fprint(w, "retry: 3000\n\n"); err != nil {
		return
	}
	if err := writeEvent(w, session.Event{Name: "state", Data: snap}); err != nil {
		return
	}
	if err := rc.Flush(); err != nil {
		return
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": hb\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case ev := <-ch:
			if err := writeEvent(w, ev); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
			if isTerminalEvent(ev.Name) {
				// The client closes on terminal events; ending the stream
				// here stops EventSource from reconnecting in the meantime.
				return
			}
		}
	}
}

func writeEvent(w http.ResponseWriter, ev session.Event) error {
	data, err := json.Marshal(ev.Data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Name, data)
	return err
}

func isTerminalEvent(name string) bool {
	switch name {
	case "completed", "failed", "expired":
		return true
	}
	return false
}
