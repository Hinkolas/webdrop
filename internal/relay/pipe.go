// Package relay provides the bounded in-memory pipe that couples an upload
// request to a download response without touching disk. Memory in flight is
// strictly bounded: data travels as fixed-size chunks through a buffered
// channel, so the buffer capacity is the hard ceiling.
package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

// ErrAborted is the base error for pipes torn down via Abort. Match it with
// errors.Is regardless of the abort reason.
var ErrAborted = errors.New("relay: pipe aborted")

// Pipe is a one-way, context-aware, bounded byte pipe.
//
// Concurrency contract: one writer goroutine (Write, CloseWrite) and one
// reader goroutine (Read). Abort may be called from any goroutine, any number
// of times. CloseWrite and Abort never race with each other: they act on
// separate channels.
type Pipe struct {
	chunkSize int

	ch   chan []byte   // data; closed by CloseWrite
	done chan struct{} // closed by Abort

	closeOnce sync.Once
	abortOnce sync.Once
	wclosed   atomic.Bool

	errMu sync.Mutex
	err   error

	leftover []byte // partially consumed chunk, owned by the reader
}

// NewPipe returns a pipe holding at most bufferBytes in flight, moved in
// chunks of chunkBytes.
func NewPipe(bufferBytes, chunkBytes int) *Pipe {
	if chunkBytes < 1 {
		panic("relay: chunkBytes must be positive")
	}
	slots := max(bufferBytes/chunkBytes, 1)
	return &Pipe{
		chunkSize: chunkBytes,
		ch:        make(chan []byte, slots),
		done:      make(chan struct{}),
	}
}

// Write copies b into the pipe, blocking while the buffer is full. A blocked
// Write is released by ctx cancellation or Abort. Returns the number of bytes
// consumed.
func (p *Pipe) Write(ctx context.Context, b []byte) (int, error) {
	if p.wclosed.Load() {
		return 0, io.ErrClosedPipe
	}
	written := 0
	for len(b) > 0 {
		// Prefer reporting an abort over racing it against free buffer slots.
		select {
		case <-p.done:
			return written, p.Err()
		default:
		}
		n := min(len(b), p.chunkSize)
		chunk := make([]byte, n)
		copy(chunk, b[:n])
		select {
		case p.ch <- chunk:
			written += n
			b = b[n:]
		case <-p.done:
			return written, p.Err()
		case <-ctx.Done():
			return written, ctx.Err()
		}
	}
	return written, nil
}

// Read fills b from the pipe, blocking while it is empty. After CloseWrite it
// drains buffered data and then returns io.EOF; after Abort it returns the
// abort reason immediately, discarding anything still buffered.
func (p *Pipe) Read(ctx context.Context, b []byte) (int, error) {
	if len(p.leftover) > 0 {
		n := copy(b, p.leftover)
		p.leftover = p.leftover[n:]
		return n, nil
	}
	select {
	case <-p.done:
		return 0, p.Err()
	default:
	}
	select {
	case chunk, ok := <-p.ch:
		if !ok {
			return 0, io.EOF
		}
		n := copy(b, chunk)
		p.leftover = chunk[n:]
		return n, nil
	case <-p.done:
		return 0, p.Err()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// CloseWrite signals a clean end of stream: the reader drains what is
// buffered, then sees io.EOF.
func (p *Pipe) CloseWrite() {
	p.closeOnce.Do(func() {
		p.wclosed.Store(true)
		close(p.ch)
	})
}

// Abort tears the pipe down, releasing any blocked reader and writer with err
// wrapped in ErrAborted. Only the first call's error wins.
func (p *Pipe) Abort(err error) {
	p.abortOnce.Do(func() {
		if err == nil {
			err = errors.New("no reason given")
		}
		p.errMu.Lock()
		p.err = fmt.Errorf("%w: %w", ErrAborted, err)
		p.errMu.Unlock()
		close(p.done)
	})
}

// Err returns the abort reason, or nil if the pipe has not been aborted.
func (p *Pipe) Err() error {
	p.errMu.Lock()
	defer p.errMu.Unlock()
	return p.err
}

// Done is closed once the pipe has been aborted.
func (p *Pipe) Done() <-chan struct{} {
	return p.done
}
