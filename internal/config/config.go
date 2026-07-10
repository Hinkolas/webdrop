// Package config loads the service configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds every tunable of the webdrop server. All values come from
// WEBDROP_* environment variables; unset variables fall back to defaults that
// suit a small deployment.
type Config struct {
	Addr           string        // WEBDROP_ADDR, listen address
	BufferBytes    int           // WEBDROP_BUFFER_BYTES, max bytes in flight per transfer
	ChunkBytes     int           // fixed; the unit the relay pipe moves data in
	SessionTTL     time.Duration // WEBDROP_SESSION_TTL, lifetime of an unclaimed session
	PeerTimeout    time.Duration // WEBDROP_PEER_TIMEOUT, max wait for the second data connection
	StallTimeout   time.Duration // WEBDROP_STALL_TIMEOUT, abort after this long without delivered bytes
	MaxFileSize    int64         // WEBDROP_MAX_FILE_SIZE, 0 = unlimited
	MaxSessions    int           // WEBDROP_MAX_SESSIONS, concurrent session cap
	AllowedOrigins []string      // WEBDROP_ALLOWED_ORIGINS, comma-separated; empty = same-origin only
}

func Default() Config {
	return Config{
		Addr:         ":8080",
		BufferBytes:  4 << 20,
		ChunkBytes:   64 << 10,
		SessionTTL:   time.Hour,
		PeerTimeout:  30 * time.Second,
		StallTimeout: 60 * time.Second,
		MaxFileSize:  4 << 30,
		MaxSessions:  100,
	}
}

// FromEnv returns the default configuration overridden by any WEBDROP_*
// variables present in the environment.
func FromEnv() (Config, error) {
	cfg := Default()
	var err error

	if v := os.Getenv("WEBDROP_ADDR"); v != "" {
		cfg.Addr = v
	}
	if cfg.BufferBytes, err = intEnv("WEBDROP_BUFFER_BYTES", cfg.BufferBytes); err != nil {
		return cfg, err
	}
	if cfg.SessionTTL, err = durationEnv("WEBDROP_SESSION_TTL", cfg.SessionTTL); err != nil {
		return cfg, err
	}
	if cfg.PeerTimeout, err = durationEnv("WEBDROP_PEER_TIMEOUT", cfg.PeerTimeout); err != nil {
		return cfg, err
	}
	if cfg.StallTimeout, err = durationEnv("WEBDROP_STALL_TIMEOUT", cfg.StallTimeout); err != nil {
		return cfg, err
	}
	if cfg.MaxFileSize, err = int64Env("WEBDROP_MAX_FILE_SIZE", cfg.MaxFileSize); err != nil {
		return cfg, err
	}
	if cfg.MaxSessions, err = intEnv("WEBDROP_MAX_SESSIONS", cfg.MaxSessions); err != nil {
		return cfg, err
	}
	if v := os.Getenv("WEBDROP_ALLOWED_ORIGINS"); v != "" {
		for o := range strings.SplitSeq(v, ",") {
			if o = strings.TrimSpace(o); o != "" {
				cfg.AllowedOrigins = append(cfg.AllowedOrigins, o)
			}
		}
	}

	if cfg.BufferBytes < cfg.ChunkBytes {
		return cfg, fmt.Errorf("config: WEBDROP_BUFFER_BYTES must be at least %d", cfg.ChunkBytes)
	}
	if cfg.MaxSessions < 1 {
		return cfg, fmt.Errorf("config: WEBDROP_MAX_SESSIONS must be positive")
	}
	return cfg, nil
}

func intEnv(name string, def int) (int, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def, fmt.Errorf("config: %s: %w", name, err)
	}
	return n, nil
}

func int64Env(name string, def int64) (int64, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def, fmt.Errorf("config: %s: %w", name, err)
	}
	return n, nil
}

func durationEnv(name string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(name)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def, fmt.Errorf("config: %s: %w", name, err)
	}
	return d, nil
}
