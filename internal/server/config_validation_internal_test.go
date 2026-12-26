package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func validTestServerConfig(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "library.db")
	if err := os.WriteFile(dbPath, []byte("db"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &Server{
		Databases:                []string{dbPath},
		Host:                     "127.0.0.1",
		Port:                     5555,
		SearchTimeout:            15 * time.Second,
		MaxConcurrentSearches:    4,
		MaxConcurrentFfmpeg:      2,
		MaxLimit:                 1000,
		DBCacheMB:                256,
		RateLimitPerMinute:       6000,
		StreamRateLimitPerMinute: 6000,
		HealthRateLimitPerMinute: 120,
		KiwixPort:                8181,
		ZimanticPort:             0,
	}
}

func TestValidateConfigValid(t *testing.T) {
	cmd := validTestServerConfig(t)
	if err := cmd.validateConfig(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestValidateConfigRejectsInvalidSettings(t *testing.T) {
	dir := t.TempDir()
	mediaDir := filepath.Join(dir, "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(dir, "file.notdir")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(dir, "missing")

	tests := []struct {
		name   string
		mutate func(*Server)
		want   string
	}{
		{"missing database", func(s *Server) { s.Databases = []string{missingPath} }, "not accessible"},
		{"database is directory", func(s *Server) { s.Databases = []string{mediaDir} }, "directory"},
		{"host with whitespace", func(s *Server) { s.Host = " 127.0.0.1" }, "invalid --host"},
		{"host with scheme", func(s *Server) { s.Host = "http://localhost" }, "invalid --host"},
		{"invalid port zero", func(s *Server) { s.Port = 0 }, "--port"},
		{"invalid port high", func(s *Server) { s.Port = 70000 }, "--port"},
		{"negative search timeout", func(s *Server) { s.SearchTimeout = -time.Second }, "--search-timeout"},
		{"excessive search timeout", func(s *Server) { s.SearchTimeout = 2 * time.Hour }, "--search-timeout"},
		{"negative max searches", func(s *Server) { s.MaxConcurrentSearches = -1 }, "--max-concurrent-searches"},
		{"excessive max searches", func(s *Server) { s.MaxConcurrentSearches = 9999 }, "--max-concurrent-searches"},
		{"negative max ffmpeg", func(s *Server) { s.MaxConcurrentFfmpeg = -1 }, "--max-concurrent-ffmpeg"},
		{"excessive max ffmpeg", func(s *Server) { s.MaxConcurrentFfmpeg = 999 }, "--max-concurrent-ffmpeg"},
		{"negative max limit", func(s *Server) { s.MaxLimit = -1 }, "--max-limit"},
		{"excessive max limit", func(s *Server) { s.MaxLimit = 2_000_000 }, "--max-limit"},
		{"negative db cache", func(s *Server) { s.DBCacheMB = -1 }, "--db-cache-mb"},
		{"excessive db cache", func(s *Server) { s.DBCacheMB = 99_999 }, "--db-cache-mb"},
		{"negative rate limit", func(s *Server) { s.RateLimitPerMinute = -1 }, "--rate-limit-per-minute"},
		{
			"excessive shadow rate limit",
			func(s *Server) { s.StreamRateLimitPerMinute = 2_000_000 },
			"--stream-rate-limit-per-minute",
		},
		{
			"behind proxy without trusted proxy",
			func(s *Server) { s.BehindProxy = true },
			"--behind-proxy requires --trusted-proxy",
		},
		{
			"trusted proxy without behind proxy",
			func(s *Server) { s.TrustedProxy = true },
			"--trusted-proxy requires --behind-proxy",
		},
		{"invalid kiwix port", func(s *Server) { s.KiwixPort = 70000 }, "--kiwix-port"},
		{"invalid zimantic port", func(s *Server) { s.ZimanticPort = -1 }, "--zimantic-port"},
		{"missing media root", func(s *Server) { s.MediaRoots = []string{missingPath} }, "--media-roots"},
		{"media root is file", func(s *Server) { s.MediaRoots = []string{filePath} }, "not a directory"},
		{"empty media root", func(s *Server) { s.MediaRoots = []string{" "} }, "must not be empty"},
		{"missing public dir", func(s *Server) { s.PublicDir = missingPath }, "--public-dir"},
		{"public dir is file", func(s *Server) { s.PublicDir = filePath }, "not a directory"},
		{"upload dir is file", func(s *Server) { s.UploadDir = filePath }, "--upload-dir"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := validTestServerConfig(t)
			tc.mutate(cmd)
			err := cmd.validateConfig()
			if err == nil {
				t.Fatal("validateConfig() succeeded, want error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
}

func TestValidateFlagReturnsNilAndDoesNotListen(t *testing.T) {
	cmd := validTestServerConfig(t)
	cmd.Validate = true
	if err := cmd.Run(context.Background()); err != nil {
		t.Fatalf("Run(validate) error = %v", err)
	}
}

func TestValidateConfigAcceptsMediaRootAndProxyPair(t *testing.T) {
	cmd := validTestServerConfig(t)
	cmd.MediaRoots = []string{t.TempDir()}
	cmd.BehindProxy = true
	cmd.TrustedProxy = true
	if err := cmd.validateConfig(); err != nil {
		t.Fatalf("valid production-style config rejected: %v", err)
	}
}

func TestAvailableDiskBytes(t *testing.T) {
	free, ok := availableDiskBytes(t.TempDir())
	if !ok {
		t.Skip("disk free reporting is unavailable on this platform")
	}
	if free == 0 {
		t.Fatal("availableDiskBytes returned zero for temp directory")
	}
}
