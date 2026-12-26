package server

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/logging"
)

const (
	maxSearchTimeout          = time.Hour
	maxConcurrentSearches     = 1024
	maxConcurrentFFmpegJobs   = 256
	maxConfiguredResultLimit  = 1_000_000
	maxDBCacheMegabytes       = 65536
	maxRequestsPerMinuteLimit = 1_000_000
)

var hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$`)

func validateHostBinding(host string) error {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		// Empty host defaults to loopback.
		return nil
	}
	if trimmed != host {
		return fmt.Errorf("invalid --host %q: leading or trailing whitespace", host)
	}
	if strings.ContainsAny(trimmed, " \t\r\n/\\") {
		return fmt.Errorf("invalid --host %q", host)
	}
	candidate := strings.Trim(trimmed, "[]")
	if ip := net.ParseIP(candidate); ip != nil {
		return nil
	}
	if strings.Contains(candidate, ":") {
		return fmt.Errorf("invalid --host %q", host)
	}
	if len(candidate) > 253 || !hostnamePattern.MatchString(candidate) {
		return fmt.Errorf("invalid --host %q", host)
	}
	return nil
}

func validateBoundedInt(name string, value, minValue, maxValue int) error {
	if value < minValue || value > maxValue {
		return fmt.Errorf("--%s must be between %d and %d (got %d)", name, minValue, maxValue, value)
	}
	return nil
}

func (c *Server) validateConfig() error {
	for _, dbPath := range c.Databases {
		if strings.TrimSpace(dbPath) == "" {
			return errors.New("database path must not be empty")
		}
		info, err := os.Stat(dbPath)
		if err != nil {
			return fmt.Errorf("database %q is not accessible: %w", dbPath, err)
		}
		if info.IsDir() {
			return fmt.Errorf("database %q is a directory", dbPath)
		}
	}

	if err := validateHostBinding(c.Host); err != nil {
		return err
	}
	if err := validateBoundedInt("port", c.Port, 1, 65535); err != nil {
		return err
	}
	if err := validateBoundedInt("max-concurrent-searches", c.MaxConcurrentSearches, 0, maxConcurrentSearches); err != nil {
		return err
	}
	if err := validateBoundedInt("max-concurrent-ffmpeg", c.MaxConcurrentFFmpeg, 0, maxConcurrentFFmpegJobs); err != nil {
		return err
	}
	if err := validateBoundedInt("max-limit", c.MaxLimit, 0, maxConfiguredResultLimit); err != nil {
		return err
	}
	if err := validateBoundedInt("db-cache-mb", c.DBCacheMB, 0, maxDBCacheMegabytes); err != nil {
		return err
	}
	for _, limit := range []struct {
		name  string
		value int
	}{
		{"rate-limit-per-minute", c.RateLimitPerMinute},
		{"stream-rate-limit-per-minute", c.StreamRateLimitPerMinute},
		{"health-rate-limit-per-minute", c.HealthRateLimitPerMinute},
	} {
		if err := validateBoundedInt(limit.name, limit.value, 0, maxRequestsPerMinuteLimit); err != nil {
			return err
		}
	}
	if c.SearchTimeout < 0 || c.SearchTimeout > maxSearchTimeout {
		return fmt.Errorf("--search-timeout must be between 0 and %s (got %s)", maxSearchTimeout, c.SearchTimeout)
	}
	if c.BehindProxy && !c.TrustedProxy {
		return errors.New("--behind-proxy requires --trusted-proxy")
	}
	if c.TrustedProxy && !c.BehindProxy {
		return errors.New("--trusted-proxy requires --behind-proxy")
	}
	if err := c.validateKiwixConfig(); err != nil {
		return err
	}
	if err := c.validateZimanticConfig(); err != nil {
		return err
	}
	if c.PublicDir != "" {
		info, err := os.Stat(c.PublicDir)
		if err != nil {
			return fmt.Errorf("--public-dir %q is not accessible: %w", c.PublicDir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("--public-dir %q is not a directory", c.PublicDir)
		}
	}
	for _, root := range c.MediaRoots {
		if strings.TrimSpace(root) == "" {
			return errors.New("--media-roots entries must not be empty")
		}
		info, err := os.Stat(root)
		if err != nil {
			return fmt.Errorf("--media-roots entry %q is not accessible: %w", root, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("--media-roots entry %q is not a directory", root)
		}
	}
	if c.UploadDir != "" {
		if info, err := os.Stat(c.UploadDir); err == nil && !info.IsDir() {
			return fmt.Errorf("--upload-dir %q is not a directory", c.UploadDir)
		}
	}
	return nil
}

func availableDiskBytes(path string) (uint64, bool) {
	if path == "" {
		return 0, false
	}
	free, ok := platformAvailableDiskBytes(path)
	if !ok {
		return 0, false
	}
	return free, true
}

func (c *Server) logStartupInfo() {
	diskFreeParts := make([]string, 0, 3)
	addDisk := func(label, dir string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		if free, ok := availableDiskBytes(dir); ok {
			diskFreeParts = append(diskFreeParts, fmt.Sprintf("%s=%.2fGiB", label, float64(free)/(1<<30)))
		}
	}
	if len(c.Databases) > 0 {
		addDisk("database", filepath.Dir(c.Databases[0]))
	}
	addDisk("upload", c.UploadDir)
	addDisk("download", c.DownloadDir)

	logging.Log.Info(
		"Server configuration",
		"platform", runtime.GOOS,
		"arch", runtime.GOARCH,
		"go_version", runtime.Version(),
		"cpu_count", runtime.NumCPU(),
		"gomaxprocs", runtime.GOMAXPROCS(0),
		"host", c.Host,
		"port", c.Port,
		"databases", strings.Join(c.Databases, ", "),
		"media_roots", strings.Join(c.MediaRoots, ", "),
		"read_only", c.ReadOnly,
		"dev", c.Dev,
		"upload_enabled", c.UploadDir != "",
		"download_dir", c.DownloadDir,
		"max_concurrent_searches", c.MaxConcurrentSearches,
		"max_concurrent_ffmpeg", c.MaxConcurrentFFmpeg,
		"search_timeout", c.SearchTimeout.String(),
		"rate_limit_per_minute", c.RateLimitPerMinute,
		"stream_rate_limit_per_minute", c.StreamRateLimitPerMinute,
		"health_rate_limit_per_minute", c.HealthRateLimitPerMinute,
		"disk_free", strings.Join(diskFreeParts, ", "),
	)
	if !isLoopbackHost(c.Host) && c.Host != "" {
		if !c.ReadOnly {
			logging.Log.Warn(
				"Server is reachable from non-loopback hosts with write operations enabled; use --read-only on untrusted networks",
				"host", c.Host,
			)
		} else {
			logging.Log.Info("Server is reachable from non-loopback hosts in read-only mode", "host", c.Host)
		}
	}
}
