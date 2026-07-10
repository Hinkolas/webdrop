package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hinkolas/webdrop/internal/config"
	"github.com/hinkolas/webdrop/internal/session"
)

func newTestServer(t *testing.T) (*httptest.Server, config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.BufferBytes = 256 << 10 // small buffer so transfers exercise backpressure
	mgr := session.NewManager(session.Config{
		TTL:             time.Minute,
		PeerTimeout:     5 * time.Second,
		StallTimeout:    5 * time.Second,
		BufferBytes:     cfg.BufferBytes,
		ChunkBytes:      cfg.ChunkBytes,
		MaxFileSize:     cfg.MaxFileSize,
		MaxSessions:     cfg.MaxSessions,
		RemoveGrace:     time.Minute,
		JanitorInterval: time.Hour,
	})
	t.Cleanup(mgr.Close)
	ts := httptest.NewServer(New(mgr, cfg, slog.New(slog.DiscardHandler)))
	t.Cleanup(ts.Close)
	return ts, cfg
}

type sseEvent struct {
	name string
	data string
}

// openSSE connects to an events stream and feeds parsed events to a channel.
func openSSE(t *testing.T, ctx context.Context, url string) <-chan sseEvent {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("sse request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("sse connect: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("sse connect: status %d", resp.StatusCode)
	}

	ch := make(chan sseEvent, 64)
	go func() {
		defer resp.Body.Close()
		defer close(ch)
		var ev sseEvent
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ev.data = strings.TrimPrefix(line, "data: ")
			case line == "" && ev.name != "":
				ch <- ev
				ev = sseEvent{}
			}
		}
	}()
	return ch
}

func expectSSE(t *testing.T, ch <-chan sseEvent, name string) sseEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("sse stream closed while waiting for %q", name)
			}
			if ev.name == name {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for sse event %q", name)
		}
	}
}

func createTestSession(t *testing.T, ts *httptest.Server, name string, size int64) createResponse {
	t.Helper()
	body, _ := json.Marshal(createRequest{FileName: name, FileSize: size, MimeType: "application/octet-stream"})
	resp, err := http.Post(ts.URL+"/api/sessions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: status %d", resp.StatusCode)
	}
	var created createResponse
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("create: decode: %v", err)
	}
	return created
}

func TestEndToEndTransfer(t *testing.T) {
	ts, _ := newTestServer(t)

	payload := make([]byte, 1<<20+12345) // bigger than the pipe buffer
	for i := range payload {
		payload[i] = byte(i * 7)
	}
	created := createTestSession(t, ts, "héllo file.bin", int64(len(payload)))

	base := ts.URL + "/api/sessions/" + created.SessionID
	senderEvents := openSSE(t, t.Context(), base+"/events?role=sender&token="+created.SenderToken)
	receiverEvents := openSSE(t, t.Context(), base+"/events?role=receiver")

	// Both attached: everyone observes the ready state.
	for {
		ev := expectSSE(t, senderEvents, "state")
		var snap struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal([]byte(ev.data), &snap); err != nil {
			t.Fatalf("bad state payload: %v", err)
		}
		if snap.State == "ready" {
			break
		}
	}

	// Receiver accepts first (download blocks on the empty pipe), then the
	// sender uploads.
	type downloadResult struct {
		status      int
		body        []byte
		disposition string
		err         error
	}
	downloadDone := make(chan downloadResult, 1)
	go func() {
		resp, err := http.Get(base + "/download")
		if err != nil {
			downloadDone <- downloadResult{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		downloadDone <- downloadResult{
			status:      resp.StatusCode,
			body:        body,
			disposition: resp.Header.Get("Content-Disposition"),
			err:         err,
		}
	}()

	uploadResp, err := http.Post(base+"/upload?token="+created.SenderToken,
		"application/octet-stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer uploadResp.Body.Close()
	if uploadResp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(uploadResp.Body)
		t.Fatalf("upload: status %d: %s", uploadResp.StatusCode, msg)
	}

	dl := <-downloadDone
	if dl.err != nil {
		t.Fatalf("download: %v", dl.err)
	}
	if dl.status != http.StatusOK {
		t.Fatalf("download: status %d", dl.status)
	}
	if !bytes.Equal(dl.body, payload) {
		t.Fatalf("downloaded %d bytes, want %d identical bytes", len(dl.body), len(payload))
	}
	if !strings.Contains(dl.disposition, "filename*=UTF-8''h%C3%A9llo%20file.bin") {
		t.Fatalf("content-disposition = %q", dl.disposition)
	}

	expectSSE(t, senderEvents, "completed")
	expectSSE(t, receiverEvents, "completed")

	// A late SSE connect to the finished session gets 204: the signal that
	// stops EventSource from reconnecting.
	resp, err := http.Get(base + "/events?role=receiver")
	if err != nil {
		t.Fatalf("late sse: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("late sse: status %d, want 204", resp.StatusCode)
	}
}

func TestUploadRejections(t *testing.T) {
	ts, _ := newTestServer(t)
	created := createTestSession(t, ts, "a.bin", 4)
	base := ts.URL + "/api/sessions/" + created.SessionID

	// Content-Length mismatch is rejected before touching the session.
	resp, err := http.Post(base+"/upload?token="+created.SenderToken,
		"application/octet-stream", strings.NewReader("way too long"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("length mismatch: status %d, want 400", resp.StatusCode)
	}

	// Correct length but wrong token.
	openSSE(t, t.Context(), base+"/events?role=sender&token="+created.SenderToken)
	openSSE(t, t.Context(), base+"/events?role=receiver")
	resp, err = http.Post(base+"/upload?token=nope", "application/octet-stream", strings.NewReader("1234"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad token: status %d, want 403", resp.StatusCode)
	}
}

func TestSecondReceiverConflict(t *testing.T) {
	ts, _ := newTestServer(t)
	created := createTestSession(t, ts, "a.bin", 4)
	url := ts.URL + "/api/sessions/" + created.SessionID + "/events?role=receiver"

	openSSE(t, t.Context(), url)
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("second receiver: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second receiver: status %d, want 409", resp.StatusCode)
	}
}

func TestReceiverDisconnectFailsTransfer(t *testing.T) {
	ts, _ := newTestServer(t)
	payload := make([]byte, 8<<20) // far larger than the 256KiB test buffer
	created := createTestSession(t, ts, "big.bin", int64(len(payload)))
	base := ts.URL + "/api/sessions/" + created.SessionID

	senderEvents := openSSE(t, t.Context(), base+"/events?role=sender&token="+created.SenderToken)
	openSSE(t, t.Context(), base+"/events?role=receiver")
	expectSSE(t, senderEvents, "peer-joined")

	// Receiver starts the download but drops after the first chunk.
	dlCtx, cancelDownload := context.WithCancel(t.Context())
	dlStarted := make(chan struct{})
	go func() {
		req, _ := http.NewRequestWithContext(dlCtx, http.MethodGet, base+"/download", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		buf := make([]byte, 32<<10)
		resp.Body.Read(buf)
		close(dlStarted)
		<-dlCtx.Done()
	}()

	go func() {
		<-dlStarted
		cancelDownload()
	}()

	resp, err := http.Post(base+"/upload?token="+created.SenderToken,
		"application/octet-stream", bytes.NewReader(payload))
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("upload succeeded although the receiver disconnected")
		}
	}

	ev := expectSSE(t, senderEvents, "failed")
	var reason struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(ev.data), &reason); err != nil {
		t.Fatalf("bad failed payload: %v", err)
	}
	if reason.Reason != session.ReasonReceiverGone {
		t.Fatalf("reason = %q, want %q", reason.Reason, session.ReasonReceiverGone)
	}
}

func TestContentDisposition(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"plain.txt", `attachment; filename="plain.txt"; filename*=UTF-8''plain.txt`},
		{"héllo wörld.pdf", `attachment; filename="h_llo w_rld.pdf"; filename*=UTF-8''h%C3%A9llo%20w%C3%B6rld.pdf`},
		{`we"ird\name`, `attachment; filename="we_ird_name"; filename*=UTF-8''we%22ird%5Cname`},
		{"日本語.zip", `attachment; filename="___.zip"; filename*=UTF-8''%E6%97%A5%E6%9C%AC%E8%AA%9E.zip`},
		{"賢い", `attachment; filename="download"; filename*=UTF-8''%E8%B3%A2%E3%81%84`},
	}
	for _, tt := range tests {
		if got := contentDisposition(tt.name); got != tt.want {
			t.Errorf("contentDisposition(%q)\n got %s\nwant %s", tt.name, got, tt.want)
		}
	}
}

func TestHealthz(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("healthz: %d %q", resp.StatusCode, body)
	}
}
