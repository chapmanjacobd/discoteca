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

func validateDatabasePaths(databases []string) error {
	for _, dbPath := range databases {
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
	return nil
}

func validateBoundedSettings(c *Server) error {
	bounds := []struct {
		name  string
		value int
		min   int
		max   int
	}{
		{"port", c.Port, 1, 65535},
		{"max-concurrent-searches", c.MaxConcurrentSearches, 0, maxConcurrentSearches},
		{"max-concurrent-ffmpeg", c.MaxConcurrentFfmpeg, 0, maxConcurrentFFmpegJobs},
		{"max-limit", c.MaxLimit, 0, maxConfiguredResultLimit},
		{"db-cache-mb", c.DBCacheMB, 0, maxDBCacheMegabytes},
		{"rate-limit-per-minute", c.RateLimitPerMinute, 0, maxRequestsPerMinuteLimit},
		{"stream-rate-limit-per-minute", c.StreamRateLimitPerMinute, 0, maxRequestsPerMinuteLimit},
		{"health-rate-limit-per-minute", c.HealthRateLimitPerMinute, 0, maxRequestsPerMinuteLimit},
	}
	for _, bound := range bounds {
		if err := validateBoundedInt(bound.name, bound.value, bound.min, bound.max); err != nil {
			return err
		}
	}
	if c.SearchTimeout < 0 || c.SearchTimeout > maxSearchTimeout {
		return fmt.Errorf("--search-timeout must be between 0 and %s (got %s)", maxSearchTimeout, c.SearchTimeout)
	}
	return nil
}

func validateProxySettings(c *Server) error {
	if c.BehindProxy && !c.TrustedProxy {
		return errors.New("--behind-proxy requires --trusted-proxy")
	}
	if c.TrustedProxy && !c.BehindProxy {
		return errors.New("--trusted-proxy requires --behind-proxy")
	}
	return nil
}

func validateOptionalDirectory(flagName, path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		if flagName == "--upload-dir" && os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("%s %q is not accessible: %w", flagName, path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s %q is not a directory", flagName, path)
	}
	return nil
}

func validateMediaRoots(roots []string) error {
	for _, root := range roots {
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
	return nil
}

func (c *Server) validateConfig() error {
	if err := validateDatabasePaths(c.Databases); err != nil {
		return err
	}
	if err := validateHostBinding(c.Host); err != nil {
		return err
	}
	if err := validateBoundedSettings(c); err != nil {
		return err
	}
	if err := validateProxySettings(c); err != nil {
		return err
	}
	if err := c.validateKiwixConfig(); err != nil {
		return err
	}
	if err := c.validateZimanticConfig(); err != nil {
		return err
	}
	if err := validateOptionalDirectory("--public-dir", c.PublicDir); err != nil {
		return err
	}
	if err := validateMediaRoots(c.MediaRoots); err != nil {
		return err
	}
	return validateOptionalDirectory("--upload-dir", c.UploadDir)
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
		"max_concurrent_ffmpeg", c.MaxConcurrentFfmpeg,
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
				"host",
				c.Host,
			)
		} else {
			logging.Log.Info("Server is reachable from non-loopback hosts in read-only mode", "host", c.Host)
		}
	}
}
