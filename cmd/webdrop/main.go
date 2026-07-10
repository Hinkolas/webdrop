// Command webdrop runs the stateless file-relay server: an in-memory session
// broker that pipes an upload stream straight into a download stream through
// a small bounded buffer.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hinkolas/webdrop/internal/config"
	"github.com/hinkolas/webdrop/internal/httpapi"
	"github.com/hinkolas/webdrop/internal/session"
)

// version is injected at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	cfg, err := config.FromEnv()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	manager := session.NewManager(session.Config{
		TTL:          cfg.SessionTTL,
		PeerTimeout:  cfg.PeerTimeout,
		StallTimeout: cfg.StallTimeout,
		BufferBytes:  cfg.BufferBytes,
		ChunkBytes:   cfg.ChunkBytes,
		MaxFileSize:  cfg.MaxFileSize,
		MaxSessions:  cfg.MaxSessions,
		RemoveGrace:  time.Minute,
	})

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: httpapi.New(manager, cfg, logger),
		// Transfers and SSE streams are long-lived by design, so there are
		// deliberately no global Read/Write timeouts; slow-header clients are
		// bounded here and stalled transfers by the session watchdogs.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	errc := make(chan error, 1)
	go func() {
		logger.Info("webdrop server listening", "addr", cfg.Addr, "version", version,
			"buffer_bytes", cfg.BufferBytes, "max_file_size", cfg.MaxFileSize)
		errc <- srv.ListenAndServe()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errc:
		logger.Error("server exited", "error", err)
		os.Exit(1)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	// Fail live sessions first so connected SSE clients hear about it before
	// the listener drains.
	manager.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		logger.Error("shutdown", "error", err)
	}
}
