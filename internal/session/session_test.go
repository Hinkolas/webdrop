package session

import (
	"context"
	"errors"
	"testing"
	"time"
)

func testCfg() Config {
	return Config{
		TTL:             time.Minute,
		PeerTimeout:     time.Second,
		StallTimeout:    time.Second,
		BufferBytes:     1 << 20,
		ChunkBytes:      64 << 10,
		MaxSessions:     10,
		RemoveGrace:     time.Minute,
		JanitorInterval: time.Hour,
	}
}

func testMeta() Meta {
	return Meta{FileName: "photo.jpg", FileSize: 1000, MimeType: "image/jpeg"}
}

func newTestSession(t *testing.T, cfg Config) *Session {
	t.Helper()
	return newSession("sess-id", "tok", testMeta(), cfg, time.Now())
}

// expectEvent drains ch until an event with the given name arrives.
func expectEvent(t *testing.T, ch <-chan Event, name string) Event {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Name == name {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q event", name)
		}
	}
}

// waitForState polls until the session reaches the wanted state.
func waitForState(t *testing.T, s *Session, want State) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.Snapshot().State == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("session state = %q, want %q", s.Snapshot().State, want)
}

func TestPresenceDrivesWaitingReady(t *testing.T) {
	s := newTestSession(t, testCfg())

	_, snap, err := s.Attach(t.Context(), RoleSender, "tok")
	if err != nil {
		t.Fatalf("attach sender: %v", err)
	}
	if snap.State != StateWaiting || !snap.SenderConnected {
		t.Fatalf("after sender attach: %+v", snap)
	}

	recvCtx, cancelRecv := context.WithCancel(context.Background())
	recvCh, snap, err := s.Attach(recvCtx, RoleReceiver, "")
	if err != nil {
		t.Fatalf("attach receiver: %v", err)
	}
	if snap.State != StateReady {
		t.Fatalf("after both attach, state = %q, want ready", snap.State)
	}

	// Receiver leaves pre-transfer: back to waiting, sender hears peer-left.
	cancelRecv()
	s.Detach(RoleReceiver, recvCh)
	if got := s.Snapshot().State; got != StateWaiting {
		t.Fatalf("after receiver detach, state = %q, want waiting", got)
	}
}

func TestAttachRules(t *testing.T) {
	s := newTestSession(t, testCfg())

	if _, _, err := s.Attach(context.Background(), RoleSender, "wrong"); !errors.Is(err, ErrBadToken) {
		t.Fatalf("bad token: got %v, want ErrBadToken", err)
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	if _, _, err := s.Attach(ctx1, RoleReceiver, ""); err != nil {
		t.Fatalf("first receiver: %v", err)
	}
	if _, _, err := s.Attach(context.Background(), RoleReceiver, ""); !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("second live receiver: got %v, want ErrSlotTaken", err)
	}

	// Dead slot is reclaimable (refresh / reconnect).
	cancel1()
	if _, _, err := s.Attach(context.Background(), RoleReceiver, ""); err != nil {
		t.Fatalf("reclaim dead receiver slot: %v", err)
	}
}

// attachBoth wires live sender and receiver SSE slots.
func attachBoth(t *testing.T, s *Session) (senderCh, recvCh <-chan Event) {
	t.Helper()
	ctx := context.Background()
	senderCh, _, err := s.Attach(ctx, RoleSender, "tok")
	if err != nil {
		t.Fatalf("attach sender: %v", err)
	}
	recvCh, _, err = s.Attach(ctx, RoleReceiver, "")
	if err != nil {
		t.Fatalf("attach receiver: %v", err)
	}
	return senderCh, recvCh
}

func TestHappyPathBothOrders(t *testing.T) {
	for _, uploadFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "upload-first", false: "download-first"}[uploadFirst], func(t *testing.T) {
			s := newTestSession(t, testCfg())
			senderCh, recvCh := attachBoth(t, s)

			begin := []func(){
				func() {
					if _, err := s.BeginUpload("tok"); err != nil {
						t.Fatalf("BeginUpload: %v", err)
					}
				},
				func() {
					if _, err := s.BeginDownload(); err != nil {
						t.Fatalf("BeginDownload: %v", err)
					}
				},
			}
			if !uploadFirst {
				begin[0], begin[1] = begin[1], begin[0]
			}
			begin[0]()
			begin[1]()

			expectEvent(t, recvCh, "transfer-started")

			// Move the full declared size through and finish both sides.
			s.ReportDelivered(testMeta().FileSize)
			ev := expectEvent(t, senderCh, "progress")
			if p := ev.Data.(ProgressData); p.Bytes != 1000 || p.Total != 1000 {
				t.Fatalf("progress = %+v", p)
			}
			s.FinishSide(RoleSender, nil)
			s.FinishSide(RoleReceiver, nil)

			expectEvent(t, senderCh, "completed")
			expectEvent(t, recvCh, "completed")
			if got := s.Snapshot().State; got != StateCompleted {
				t.Fatalf("state = %q, want completed", got)
			}
		})
	}
}

func TestPeerTimeoutWhenDownloadNeverComes(t *testing.T) {
	cfg := testCfg()
	cfg.PeerTimeout = 50 * time.Millisecond
	s := newTestSession(t, cfg)
	senderCh, _ := attachBoth(t, s)

	pipe, err := s.BeginUpload("tok")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}

	waitForState(t, s, StateFailed)
	ev := expectEvent(t, senderCh, "failed")
	if r := ev.Data.(ReasonData).Reason; r != ReasonPeerTimeout {
		t.Fatalf("reason = %q, want %q", r, ReasonPeerTimeout)
	}
	select {
	case <-pipe.Done():
	default:
		t.Fatal("pipe was not aborted on peer timeout")
	}
}

func TestPeerTimeoutDisarmedWhenBothAttach(t *testing.T) {
	cfg := testCfg()
	cfg.PeerTimeout = 50 * time.Millisecond
	cfg.StallTimeout = time.Minute // keep the stall watchdog out of this test
	s := newTestSession(t, cfg)
	attachBoth(t, s)

	if _, err := s.BeginUpload("tok"); err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if _, err := s.BeginDownload(); err != nil {
		t.Fatalf("BeginDownload: %v", err)
	}
	time.Sleep(120 * time.Millisecond) // well past the peer timeout
	if got := s.Snapshot().State; got != StateTransferring {
		t.Fatalf("state = %q, want transferring (timer should be disarmed)", got)
	}
}

func TestStallWatchdog(t *testing.T) {
	cfg := testCfg()
	cfg.StallTimeout = 100 * time.Millisecond
	s := newTestSession(t, cfg)
	_, recvCh := attachBoth(t, s)

	if _, err := s.BeginUpload("tok"); err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if _, err := s.BeginDownload(); err != nil {
		t.Fatalf("BeginDownload: %v", err)
	}

	waitForState(t, s, StateFailed)
	ev := expectEvent(t, recvCh, "failed")
	if r := ev.Data.(ReasonData).Reason; r != ReasonStalled {
		t.Fatalf("reason = %q, want %q", r, ReasonStalled)
	}
}

func TestBeginUploadGuards(t *testing.T) {
	s := newTestSession(t, testCfg())

	// No peers yet: not ready.
	if _, err := s.BeginUpload("tok"); !errors.Is(err, ErrConflict) {
		t.Fatalf("upload while waiting: got %v, want ErrConflict", err)
	}
	attachBoth(t, s)
	if _, err := s.BeginUpload("wrong"); !errors.Is(err, ErrBadToken) {
		t.Fatalf("upload with bad token: got %v, want ErrBadToken", err)
	}
	if _, err := s.BeginUpload("tok"); err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if _, err := s.BeginUpload("tok"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second upload: got %v, want ErrConflict", err)
	}
	if _, err := s.BeginDownload(); err != nil {
		t.Fatalf("BeginDownload: %v", err)
	}
	if _, err := s.BeginDownload(); !errors.Is(err, ErrConflict) {
		t.Fatalf("second download: got %v, want ErrConflict", err)
	}
}

func TestCancelPropagates(t *testing.T) {
	s := newTestSession(t, testCfg())
	_, recvCh := attachBoth(t, s)

	if err := s.Cancel("wrong"); !errors.Is(err, ErrBadToken) {
		t.Fatalf("cancel with bad token: got %v, want ErrBadToken", err)
	}
	if err := s.Cancel("tok"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := s.Cancel("tok"); err != nil {
		t.Fatalf("second cancel should be a no-op, got %v", err)
	}

	ev := expectEvent(t, recvCh, "failed")
	if r := ev.Data.(ReasonData).Reason; r != ReasonCancelled {
		t.Fatalf("reason = %q, want %q", r, ReasonCancelled)
	}
	if got := s.Snapshot().State; got != StateCancelled {
		t.Fatalf("state = %q, want cancelled", got)
	}
	if _, _, err := s.Attach(context.Background(), RoleReceiver, ""); !errors.Is(err, ErrTerminal) {
		t.Fatalf("attach to cancelled session: got %v, want ErrTerminal", err)
	}
}

func TestFailAbortsPipeOnce(t *testing.T) {
	s := newTestSession(t, testCfg())
	attachBoth(t, s)
	pipe, err := s.BeginUpload("tok")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}

	s.Fail(ReasonSizeMismatch)
	s.Fail(ReasonReceiverGone) // idempotent: first reason wins

	snap := s.Snapshot()
	if snap.State != StateFailed || snap.FailReason != ReasonSizeMismatch {
		t.Fatalf("snapshot = %+v, want failed/size-mismatch", snap)
	}
	if pipe.Err() == nil {
		t.Fatal("pipe was not aborted by Fail")
	}
}

func TestManagerCreateValidation(t *testing.T) {
	cfg := testCfg()
	cfg.MaxFileSize = 500
	cfg.MaxSessions = 2
	m := NewManager(cfg)
	defer m.Close()

	if _, err := m.Create(Meta{FileName: "  ", FileSize: 1}); !errors.Is(err, ErrInvalidMeta) {
		t.Fatalf("blank name: got %v, want ErrInvalidMeta", err)
	}
	if _, err := m.Create(Meta{FileName: "a", FileSize: -1}); !errors.Is(err, ErrInvalidMeta) {
		t.Fatalf("negative size: got %v, want ErrInvalidMeta", err)
	}
	if _, err := m.Create(Meta{FileName: "a", FileSize: 501}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized: got %v, want ErrTooLarge", err)
	}

	s1, err := m.Create(Meta{FileName: "a", FileSize: 1})
	if err != nil {
		t.Fatalf("create 1: %v", err)
	}
	if _, err := m.Create(Meta{FileName: "b", FileSize: 1}); err != nil {
		t.Fatalf("create 2: %v", err)
	}
	if _, err := m.Create(Meta{FileName: "c", FileSize: 1}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("over session cap: got %v, want ErrTooMany", err)
	}

	got, ok := m.Get(s1.ID)
	if !ok || got != s1 {
		t.Fatal("Get did not return the created session")
	}
	if len(s1.ID) < 20 || s1.ID == s1.SenderToken {
		t.Fatalf("suspicious id/token: %q %q", s1.ID, s1.SenderToken)
	}
}

func TestManagerSweepExpiryAndRemoval(t *testing.T) {
	cfg := testCfg()
	cfg.TTL = 10 * time.Millisecond
	cfg.RemoveGrace = 10 * time.Millisecond
	m := NewManager(cfg)
	defer m.Close()

	s, err := m.Create(Meta{FileName: "a", FileSize: 1})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	recvCh, _, err := s.Attach(context.Background(), RoleReceiver, "")
	if err != nil {
		t.Fatalf("attach: %v", err)
	}

	time.Sleep(20 * time.Millisecond)
	m.sweep(time.Now())
	expectEvent(t, recvCh, "expired")
	if got := s.Snapshot().State; got != StateExpired {
		t.Fatalf("state = %q, want expired", got)
	}

	// After the grace period a second sweep drops it entirely.
	time.Sleep(20 * time.Millisecond)
	m.sweep(time.Now())
	if _, ok := m.Get(s.ID); ok {
		t.Fatal("expired session was not removed after grace period")
	}
}

func TestManagerCloseFailsSessions(t *testing.T) {
	m := NewManager(testCfg())
	s, err := m.Create(Meta{FileName: "a", FileSize: 1})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	recvCh, _, err := s.Attach(context.Background(), RoleReceiver, "")
	if err != nil {
		t.Fatalf("attach: %v", err)
	}

	m.Close()
	ev := expectEvent(t, recvCh, "failed")
	if r := ev.Data.(ReasonData).Reason; r != ReasonShutdown {
		t.Fatalf("reason = %q, want %q", r, ReasonShutdown)
	}
	if _, err := m.Create(Meta{FileName: "b", FileSize: 1}); err == nil {
		t.Fatal("Create after Close should fail")
	}
}
