package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/hinkolas/webdrop/internal/relay"
	"github.com/hinkolas/webdrop/internal/session"
)

// upload streams the sender's request body into the session pipe. The
// response is written only once the session is terminal, so a 200 means the
// receiver really got every byte.
func (a *api) upload(w http.ResponseWriter, r *http.Request) {
	s, ok := a.manager.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown or expired session")
		return
	}
	if r.ContentLength < 0 {
		writeError(w, http.StatusBadRequest, "Content-Length is required")
		return
	}
	if r.ContentLength != s.Meta.FileSize {
		writeError(w, http.StatusBadRequest, "Content-Length does not match the declared file size")
		return
	}

	pipe, err := s.BeginUpload(r.URL.Query().Get("token"))
	switch {
	case errors.Is(err, session.ErrBadToken):
		writeError(w, http.StatusForbidden, "invalid sender token")
		return
	case errors.Is(err, session.ErrTerminal):
		writeError(w, http.StatusGone, "session is finished")
		return
	case err != nil:
		writeError(w, http.StatusConflict, "transfer cannot start in the current session state")
		return
	}

	body := http.MaxBytesReader(w, r.Body, s.Meta.FileSize)
	buf := make([]byte, a.cfg.ChunkBytes)
	var received int64
	var copyErr error
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			received += int64(n)
			if _, werr := pipe.Write(r.Context(), buf[:n]); werr != nil {
				copyErr = werr
				break
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			copyErr = rerr
			break
		}
	}

	var maxBytesErr *http.MaxBytesError
	switch {
	case copyErr == nil && received == s.Meta.FileSize:
		pipe.CloseWrite()
		s.FinishSide(session.RoleSender, nil)
	case copyErr == nil, errors.As(copyErr, &maxBytesErr):
		// Body ended early, or kept going past the declared size.
		s.Fail(session.ReasonSizeMismatch)
		s.FinishSide(session.RoleSender, errSizeMismatch)
		writeError(w, http.StatusBadRequest, "uploaded bytes do not match the declared file size")
		return
	case errors.Is(copyErr, relay.ErrAborted):
		// Someone else already failed the session (receiver gone, stall,
		// cancel); just report its reason.
		s.FinishSide(session.RoleSender, copyErr)
		writeError(w, http.StatusConflict, "transfer failed: "+s.Snapshot().FailReason)
		return
	default:
		// Reading the sender's own body failed: the sender is gone. Nobody
		// is listening for this response.
		s.Fail(session.ReasonSenderGone)
		s.FinishSide(session.RoleSender, copyErr)
		return
	}

	// Clean upload; hold the response until the receiver's side settles.
	select {
	case <-s.Done():
	case <-r.Context().Done():
		return
	}
	if snap := s.Snapshot(); snap.State != session.StateCompleted {
		writeError(w, http.StatusBadGateway, "transfer failed: "+snap.FailReason)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var errSizeMismatch = errors.New("httpapi: size mismatch")

// download streams the session pipe to the receiver as a native browser
// download. Headers are deferred until the first byte (or clean EOF) arrives,
// so a transfer that dies before it starts yields a real error status instead
// of a doomed download entry.
func (a *api) download(w http.ResponseWriter, r *http.Request) {
	s, ok := a.manager.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "unknown or expired session")
		return
	}

	pipe, err := s.BeginDownload()
	switch {
	case errors.Is(err, session.ErrTerminal):
		writeError(w, http.StatusGone, "session is finished")
		return
	case err != nil:
		writeError(w, http.StatusConflict, "download cannot start in the current session state")
		return
	}

	wroteHeader := false
	ensureHeader := func() {
		if wroteHeader {
			return
		}
		wroteHeader = true
		mime := s.Meta.MimeType
		if mime == "" {
			mime = "application/octet-stream"
		}
		h := w.Header()
		h.Set("Content-Type", mime)
		h.Set("Content-Length", strconv.FormatInt(s.Meta.FileSize, 10))
		h.Set("Content-Disposition", contentDisposition(s.Meta.FileName))
		h.Set("Cache-Control", "no-store, no-transform")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Accel-Buffering", "no") // tells nginx not to buffer/spool this response
		w.WriteHeader(http.StatusOK)
	}

	buf := make([]byte, a.cfg.ChunkBytes)
	var sent int64
	for {
		n, rerr := pipe.Read(r.Context(), buf)
		if n > 0 {
			ensureHeader()
			if _, werr := w.Write(buf[:n]); werr != nil {
				s.Fail(session.ReasonReceiverGone)
				s.FinishSide(session.RoleReceiver, werr)
				return
			}
			sent += int64(n)
			s.ReportDelivered(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if !wroteHeader {
				// Nothing sent yet: give the (hidden iframe) client a real
				// error instead of an empty failed download.
				writeError(w, http.StatusConflict, "transfer failed: "+s.Snapshot().FailReason)
			}
			if !errors.Is(rerr, relay.ErrAborted) {
				s.Fail(session.ReasonReceiverGone)
			}
			s.FinishSide(session.RoleReceiver, rerr)
			return
		}
	}

	if sent != s.Meta.FileSize {
		// Cannot happen while the upload side enforces the declared size,
		// but never report a truncated stream as success.
		s.Fail(session.ReasonSizeMismatch)
		s.FinishSide(session.RoleReceiver, errSizeMismatch)
		return
	}
	ensureHeader() // zero-byte files: headers only, clean empty download
	s.FinishSide(session.RoleReceiver, nil)
}

// contentDisposition builds the RFC 6266 dual form: a conservative ASCII
// fallback plus the RFC 5987 UTF-8 form every current browser prefers.
func contentDisposition(name string) string {
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s",
		asciiFallback(name), rfc5987Encode(name))
}

func asciiFallback(name string) string {
	fallback := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	if strings.Trim(fallback, "_ ") == "" {
		return "download"
	}
	return fallback
}

func rfc5987Encode(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if isAttrChar(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// isAttrChar reports whether c is an RFC 5987 attr-char, allowed to appear
// unescaped in the filename* value.
func isAttrChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}
