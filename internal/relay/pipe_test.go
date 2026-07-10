package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 31)
	}
	return b
}

// readAll drains the pipe with a small buffer to exercise leftover handling.
func readAll(t *testing.T, p *Pipe, bufSize int) ([]byte, error) {
	t.Helper()
	var out bytes.Buffer
	buf := make([]byte, bufSize)
	for {
		n, err := p.Read(context.Background(), buf)
		out.Write(buf[:n])
		if err != nil {
			if err == io.EOF {
				return out.Bytes(), nil
			}
			return out.Bytes(), err
		}
	}
}

func TestRoundTripSmallReads(t *testing.T) {
	p := NewPipe(256, 64)
	want := pattern(1000)

	go func() {
		if _, err := p.Write(context.Background(), want); err != nil {
			t.Errorf("Write: %v", err)
		}
		p.CloseWrite()
	}()

	got, err := readAll(t, p, 7)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("data mismatch: got %d bytes, want %d", len(got), len(want))
	}
}

func TestBackpressureBlocksAtBufferSize(t *testing.T) {
	p := NewPipe(256, 64) // 4 slots

	// Filling the buffer exactly must not block.
	done := make(chan struct{})
	go func() {
		defer close(done)
		if n, err := p.Write(context.Background(), pattern(256)); err != nil || n != 256 {
			t.Errorf("fill write: n=%d err=%v", n, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("write of exactly bufferBytes blocked")
	}

	// One more byte must block until released by its context.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	n, err := p.Write(ctx, []byte{1})
	if n != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("overflow write: n=%d err=%v, want blocked until deadline", n, err)
	}
}

func TestAbortReleasesBlockedWriter(t *testing.T) {
	p := NewPipe(64, 64)
	if _, err := p.Write(context.Background(), pattern(64)); err != nil {
		t.Fatalf("fill: %v", err)
	}

	errc := make(chan error, 1)
	go func() {
		_, err := p.Write(context.Background(), []byte{1})
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond) // let the writer block
	p.Abort(errors.New("receiver gone"))

	select {
	case err := <-errc:
		if !errors.Is(err, ErrAborted) {
			t.Fatalf("writer got %v, want ErrAborted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked writer was not released by Abort")
	}
}

func TestAbortReleasesBlockedReader(t *testing.T) {
	p := NewPipe(64, 64)
	errc := make(chan error, 1)
	go func() {
		_, err := p.Read(context.Background(), make([]byte, 32))
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	p.Abort(errors.New("sender gone"))

	select {
	case err := <-errc:
		if !errors.Is(err, ErrAborted) {
			t.Fatalf("reader got %v, want ErrAborted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked reader was not released by Abort")
	}
}

func TestContextCancelReleasesReader(t *testing.T) {
	p := NewPipe(64, 64)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := p.Read(ctx, make([]byte, 32))
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("reader got %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked reader was not released by context cancel")
	}
}

func TestReadDrainsBufferThenEOF(t *testing.T) {
	p := NewPipe(256, 64)
	want := pattern(200)
	if _, err := p.Write(context.Background(), want); err != nil {
		t.Fatalf("write: %v", err)
	}
	p.CloseWrite()

	got, err := readAll(t, p, 64)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("drained data does not match written data")
	}
}

func TestZeroByteStream(t *testing.T) {
	p := NewPipe(64, 64)
	p.CloseWrite()
	n, err := p.Read(context.Background(), make([]byte, 8))
	if n != 0 || err != io.EOF {
		t.Fatalf("got n=%d err=%v, want 0, io.EOF", n, err)
	}
}

func TestWriteAfterCloseWrite(t *testing.T) {
	p := NewPipe(64, 64)
	p.CloseWrite()
	if _, err := p.Write(context.Background(), []byte{1}); err != io.ErrClosedPipe {
		t.Fatalf("got %v, want io.ErrClosedPipe", err)
	}
}

func TestAbortWinsOverBufferedData(t *testing.T) {
	p := NewPipe(256, 64)
	if _, err := p.Write(context.Background(), pattern(128)); err != nil {
		t.Fatalf("write: %v", err)
	}
	p.Abort(errors.New("failed"))
	if _, err := p.Read(context.Background(), make([]byte, 32)); !errors.Is(err, ErrAborted) {
		t.Fatalf("got %v, want ErrAborted even with data buffered", err)
	}
}

func TestConcurrentAbortAndCloseWrite(t *testing.T) {
	for range 100 {
		p := NewPipe(64, 64)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); p.CloseWrite() }()
		go func() { defer wg.Done(); p.Abort(errors.New("a")) }()
		go func() { defer wg.Done(); p.Abort(errors.New("b")) }()
		wg.Wait()
		if err := p.Err(); !errors.Is(err, ErrAborted) {
			t.Fatalf("Err() = %v, want ErrAborted", err)
		}
	}
}
