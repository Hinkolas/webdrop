// Package session implements webdrop's one-shot transfer sessions: the state
// machine coupling one sender and one receiver around a single bounded relay
// pipe, plus the in-memory manager that owns their lifecycle.
package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hinkolas/webdrop/internal/relay"
)

// State is the session lifecycle state.
type State string

const (
	StateWaiting      State = "waiting"      // fewer than two peers connected
	StateReady        State = "ready"        // both peers connected, transfer not started
	StateTransferring State = "transferring" // upload in progress
	StateCompleted    State = "completed"
	StateFailed       State = "failed"
	StateExpired      State = "expired"
	StateCancelled    State = "cancelled"
)

// Terminal reports whether no further transitions are possible.
func (s State) Terminal() bool {
	switch s {
	case StateCompleted, StateFailed, StateExpired, StateCancelled:
		return true
	}
	return false
}

// Role identifies a session peer.
type Role string

const (
	RoleSender   Role = "sender"
	RoleReceiver Role = "receiver"
)

// Failure reasons, surfaced to clients in "failed" events and snapshots.
const (
	ReasonSenderGone   = "sender-disconnected"
	ReasonReceiverGone = "receiver-disconnected"
	ReasonSizeMismatch = "size-mismatch"
	ReasonStalled      = "stalled"
	ReasonPeerTimeout  = "peer-timeout"
	ReasonCancelled    = "cancelled"
	ReasonShutdown     = "server-shutdown"
)

var (
	ErrSlotTaken = errors.New("session: role already connected")
	ErrTerminal  = errors.New("session: session is finished")
	ErrBadToken  = errors.New("session: invalid sender token")
	ErrConflict  = errors.New("session: operation not allowed in current state")
)

// Meta describes the file being offered.
type Meta struct {
	FileName string
	FileSize int64
	MimeType string
}

// Config carries the tunables a session needs; the manager fills it from the
// service configuration.
type Config struct {
	TTL             time.Duration
	PeerTimeout     time.Duration // max wait for the second data connection
	StallTimeout    time.Duration // abort if no bytes delivered for this long
	BufferBytes     int
	ChunkBytes      int
	MaxFileSize     int64 // 0 = unlimited
	MaxSessions     int
	RemoveGrace     time.Duration // keep terminal sessions around for late SSE
	JanitorInterval time.Duration
}

const (
	progressBytesStep   = 1 << 20 // emit progress at least every MiB...
	progressMinInterval = 250 * time.Millisecond
)

// slot is one peer's SSE attachment. The context is the SSE request context:
// its cancellation is how peer disconnection is observed.
type slot struct {
	ctx    context.Context
	events chan Event
}

func (sl *slot) live() bool { return sl != nil && sl.ctx.Err() == nil }

// Session couples one sender and one receiver around a single relay pipe.
type Session struct {
	ID          string
	SenderToken string
	Meta        Meta
	CreatedAt   time.Time
	ExpiresAt   time.Time

	cfg  Config
	pipe *relay.Pipe

	bytesDelivered atomic.Int64

	mu               sync.Mutex
	state            State
	failReason       string
	slots            map[Role]*slot
	uploadStarted    bool
	downloadStarted  bool
	uploadDone       bool
	downloadDone     bool
	peerTimer        *time.Timer
	finished         chan struct{} // closed on terminal transition
	finishedClosed   bool
	terminalAt       time.Time
	lastProgressAt   time.Time
	lastProgressSent int64
}

func newSession(id, token string, meta Meta, cfg Config, now time.Time) *Session {
	return &Session{
		ID:          id,
		SenderToken: token,
		Meta:        meta,
		CreatedAt:   now,
		ExpiresAt:   now.Add(cfg.TTL),
		cfg:         cfg,
		pipe:        relay.NewPipe(cfg.BufferBytes, cfg.ChunkBytes),
		state:       StateWaiting,
		slots:       make(map[Role]*slot),
		finished:    make(chan struct{}),
	}
}

// legal state transitions; terminal states are reachable from any non-terminal
// state and are handled separately in terminalLocked.
var transitions = map[State][]State{
	StateWaiting: {StateReady, StateTransferring},
	StateReady:   {StateWaiting, StateTransferring},
}

func (s *Session) transitionLocked(to State) bool {
	if slices.Contains(transitions[s.state], to) {
		s.state = to
		return true
	}
	return false
}

// Attach registers a peer's SSE connection and returns its event channel plus
// a consistent snapshot to send first. The sender role requires the token. A
// slot held by a live connection is refused; a dead one (closed tab, dropped
// network) is silently reclaimed so refresh and reconnect work.
func (s *Session) Attach(ctx context.Context, role Role, token string) (<-chan Event, Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state.Terminal() {
		return nil, Snapshot{}, ErrTerminal
	}
	if role == RoleSender && token != s.SenderToken {
		return nil, Snapshot{}, ErrBadToken
	}
	if s.slots[role].live() {
		return nil, Snapshot{}, ErrSlotTaken
	}

	sl := &slot{ctx: ctx, events: make(chan Event, 32)}
	s.slots[role] = sl
	s.emitLocked(Event{Name: "peer-joined", Data: RoleData{Role: role}}, sl)
	s.syncPresenceLocked()
	s.emitStateLocked()
	return sl.events, s.snapshotLocked(), nil
}

// Detach removes a peer's SSE attachment, identified by its event channel so
// a stale handler never evicts a replacement connection.
func (s *Session) Detach(role Role, events <-chan Event) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sl := s.slots[role]
	if sl == nil || sl.events != events {
		return
	}
	delete(s.slots, role)
	if s.state.Terminal() {
		return
	}
	s.emitLocked(Event{Name: "peer-left", Data: RoleData{Role: role}}, nil)
	s.syncPresenceLocked()
	s.emitStateLocked()
}

// syncPresenceLocked keeps the pre-transfer waiting/ready oscillation in step
// with which peers are live. Once transferring, presence of the SSE streams is
// cosmetic: the data connections are the source of truth.
func (s *Session) syncPresenceLocked() {
	both := s.slots[RoleSender].live() && s.slots[RoleReceiver].live()
	switch {
	case s.state == StateWaiting && both:
		s.transitionLocked(StateReady)
	case s.state == StateReady && !both:
		s.transitionLocked(StateWaiting)
	}
}

// BeginUpload validates the sender token and moves the session into
// transferring, returning the pipe the upload handler writes into. If the
// receiver's data connection is not yet attached, a peer timeout is armed.
func (s *Session) BeginUpload(token string) (*relay.Pipe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if token != s.SenderToken {
		return nil, ErrBadToken
	}
	if s.state.Terminal() {
		return nil, ErrTerminal
	}
	if s.uploadStarted {
		return nil, ErrConflict
	}
	// Normally requires both peers present (ready); also allowed if the
	// receiver's download is already waiting even though its SSE dropped.
	if s.state != StateReady && !(s.state == StateWaiting && s.downloadStarted) {
		return nil, ErrConflict
	}
	s.uploadStarted = true
	if s.state == StateReady {
		s.transitionLocked(StateTransferring)
	} else {
		s.state = StateTransferring
	}
	s.syncPeerTimerLocked()
	go s.stallWatchdog()
	s.emitLocked(Event{Name: "transfer-started", Data: struct{}{}}, nil)
	s.emitStateLocked()
	return s.pipe, nil
}

// BeginDownload attaches the receiver's data connection and returns the pipe
// the download handler reads from. It may arrive before or after the upload;
// whichever side is first waits, guarded by the peer timeout.
func (s *Session) BeginDownload() (*relay.Pipe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state.Terminal() {
		return nil, ErrTerminal
	}
	if s.downloadStarted {
		return nil, ErrConflict
	}
	if s.state != StateReady && s.state != StateTransferring {
		return nil, ErrConflict
	}
	s.downloadStarted = true
	s.syncPeerTimerLocked()
	s.emitStateLocked()
	return s.pipe, nil
}

// syncPeerTimerLocked arms the peer timeout while exactly one data connection
// is attached and disarms it once both are.
func (s *Session) syncPeerTimerLocked() {
	if s.uploadStarted && s.downloadStarted {
		if s.peerTimer != nil {
			s.peerTimer.Stop()
			s.peerTimer = nil
		}
		return
	}
	if s.peerTimer == nil {
		s.peerTimer = time.AfterFunc(s.cfg.PeerTimeout, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.state.Terminal() || (s.uploadStarted && s.downloadStarted) {
				return
			}
			s.failLocked(ReasonPeerTimeout)
		})
	}
}

// stallWatchdog aborts the transfer if no bytes reach the receiver for
// StallTimeout. One goroutine per transfer; exits on any terminal transition.
func (s *Session) stallWatchdog() {
	interval := max(s.cfg.StallTimeout/4, 50*time.Millisecond)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	last := s.bytesDelivered.Load()
	lastChange := time.Now()
	for {
		select {
		case <-s.finished:
			return
		case <-ticker.C:
			cur := s.bytesDelivered.Load()
			if cur != last {
				last, lastChange = cur, time.Now()
				continue
			}
			if time.Since(lastChange) >= s.cfg.StallTimeout {
				s.mu.Lock()
				s.failLocked(ReasonStalled)
				s.mu.Unlock()
				return
			}
		}
	}
}

// ReportDelivered accounts bytes written to the receiver and emits throttled
// progress events (at least every MiB or 250ms, and always at 100%).
func (s *Session) ReportDelivered(n int64) {
	total := s.bytesDelivered.Add(n)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != StateTransferring {
		return
	}
	if total-s.lastProgressSent < progressBytesStep &&
		time.Since(s.lastProgressAt) < progressMinInterval &&
		total != s.Meta.FileSize {
		return
	}
	s.lastProgressSent = total
	s.lastProgressAt = time.Now()
	s.emitLocked(Event{Name: "progress", Data: ProgressData{Bytes: total, Total: s.Meta.FileSize}}, nil)
}

// FinishSide records the outcome of one data connection. The session
// completes only when both sides finished cleanly; failures are reported by
// the handlers via Fail, which carries the reason.
func (s *Session) FinishSide(role Role, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		return
	}
	if role == RoleSender {
		s.uploadDone = true
	} else {
		s.downloadDone = true
	}
	if s.uploadDone && s.downloadDone && s.state == StateTransferring {
		s.terminalLocked(StateCompleted, "")
	}
}

// Fail moves the session to failed with the given reason. Idempotent: the
// first terminal transition wins.
func (s *Session) Fail(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failLocked(reason)
}

func (s *Session) failLocked(reason string) {
	if s.state.Terminal() {
		return
	}
	s.terminalLocked(StateFailed, reason)
}

// Cancel is the sender-initiated teardown (button or pagehide beacon).
func (s *Session) Cancel(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if token != s.SenderToken {
		return ErrBadToken
	}
	if s.state.Terminal() {
		return nil // already over; cancelling twice is fine
	}
	s.terminalLocked(StateCancelled, ReasonCancelled)
	return nil
}

func (s *Session) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Terminal() {
		return
	}
	s.terminalLocked(StateExpired, "")
}

// terminalLocked performs the one-and-only terminal transition: fixes the
// state, tears down the pipe (except on clean completion), stops watchdogs,
// and pushes the terminal event plus a final snapshot to both peers.
func (s *Session) terminalLocked(to State, reason string) {
	s.state = to
	s.failReason = reason
	s.terminalAt = time.Now()
	if s.peerTimer != nil {
		s.peerTimer.Stop()
		s.peerTimer = nil
	}
	if !s.finishedClosed {
		s.finishedClosed = true
		close(s.finished)
	}

	switch to {
	case StateCompleted:
		s.emitLocked(Event{Name: "completed", Data: struct{}{}}, nil)
	case StateExpired:
		s.pipe.Abort(errors.New("session expired"))
		s.emitLocked(Event{Name: "expired", Data: struct{}{}}, nil)
	default: // failed, cancelled — both surface as "failed" to clients
		s.pipe.Abort(errors.New(reason))
		s.emitLocked(Event{Name: "failed", Data: ReasonData{Reason: reason}}, nil)
	}
	s.emitStateLocked()
}

// Done is closed once the session reaches a terminal state.
func (s *Session) Done() <-chan struct{} {
	return s.finished
}

// Snapshot returns the current observable state.
func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *Session) snapshotLocked() Snapshot {
	return Snapshot{
		ID:                s.ID,
		FileName:          s.Meta.FileName,
		FileSize:          s.Meta.FileSize,
		MimeType:          s.Meta.MimeType,
		State:             s.state,
		SenderConnected:   s.slots[RoleSender].live(),
		ReceiverConnected: s.slots[RoleReceiver].live(),
		UploadStarted:     s.uploadStarted,
		DownloadStarted:   s.downloadStarted,
		BytesDelivered:    s.bytesDelivered.Load(),
		FailReason:        s.failReason,
		ExpiresAt:         s.ExpiresAt,
	}
}

func (s *Session) emitStateLocked() {
	s.emitLocked(Event{Name: "state", Data: s.snapshotLocked()}, nil)
}

// emitLocked fans an event out to both peers (minus skip, so a joining peer
// does not hear about itself). Sends never block: a subscriber that cannot
// keep up loses events and resyncs from the snapshot on its next reconnect.
func (s *Session) emitLocked(ev Event, skip *slot) {
	for _, sl := range s.slots {
		if sl == skip {
			continue
		}
		select {
		case sl.events <- ev:
		default:
		}
	}
}
