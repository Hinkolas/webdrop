package session

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
	ErrTooLarge    = errors.New("session: file exceeds the maximum size")
	ErrTooMany     = errors.New("session: too many concurrent sessions")
	ErrInvalidMeta = errors.New("session: invalid file metadata")
)

// Manager owns all live sessions. Everything is in memory; a terminal session
// lingers for RemoveGrace so late SSE reconnects get a definitive answer
// instead of a 404, then the janitor drops it.
type Manager struct {
	cfg Config

	mu       sync.Mutex
	sessions map[string]*Session
	closed   bool

	stop chan struct{}
	done chan struct{}
}

func NewManager(cfg Config) *Manager {
	if cfg.JanitorInterval <= 0 {
		cfg.JanitorInterval = 30 * time.Second
	}
	m := &Manager{
		cfg:      cfg,
		sessions: make(map[string]*Session),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go m.janitor()
	return m
}

// Create validates the offered file and registers a new waiting session.
func (m *Manager) Create(meta Meta) (*Session, error) {
	meta.FileName = strings.TrimSpace(meta.FileName)
	if meta.FileName == "" || meta.FileSize < 0 {
		return nil, ErrInvalidMeta
	}
	if m.cfg.MaxFileSize > 0 && meta.FileSize > m.cfg.MaxFileSize {
		return nil, fmt.Errorf("%w (%d bytes, max %d)", ErrTooLarge, meta.FileSize, m.cfg.MaxFileSize)
	}

	id, err := randomID()
	if err != nil {
		return nil, err
	}
	token, err := randomID()
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrTerminal
	}
	if len(m.sessions) >= m.cfg.MaxSessions {
		return nil, ErrTooMany
	}
	s := newSession(id, token, meta, m.cfg, time.Now())
	m.sessions[id] = s
	return s, nil
}

func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return s, ok
}

// Close aborts every live session (clients see failed{server-shutdown}) and
// stops the janitor. Called on graceful shutdown before the HTTP drain so the
// failure events still reach connected SSE clients.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()

	for _, s := range sessions {
		s.Fail(ReasonShutdown)
	}
	close(m.stop)
	<-m.done
}

func (m *Manager) janitor() {
	defer close(m.done)
	ticker := time.NewTicker(m.cfg.JanitorInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.sweep(time.Now())
		}
	}
}

func (m *Manager) sweep(now time.Time) {
	m.mu.Lock()
	var expired []*Session
	for id, s := range m.sessions {
		s.mu.Lock()
		terminal, terminalAt := s.state.Terminal(), s.terminalAt
		s.mu.Unlock()
		switch {
		case terminal && now.Sub(terminalAt) > m.cfg.RemoveGrace:
			delete(m.sessions, id)
		case !terminal && now.After(s.ExpiresAt):
			expired = append(expired, s)
		}
	}
	m.mu.Unlock()

	// expire outside the manager lock; sessions take their own lock
	for _, s := range expired {
		s.expire()
	}
}

func randomID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("session: generating id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
