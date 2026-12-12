package config_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/config"
)

func TestGetMpvWatchSocket(t *testing.T) {
	got := config.GetMpvWatchSocket()
	if got == "" {
		t.Errorf("GetMpvWatchSocket returned empty string")
	}
}

func TestGetMpvWatchLaterDir(t *testing.T) {
	got := config.GetMpvWatchLaterDir()
	if got == "" {
		t.Errorf("GetMpvWatchLaterDir returned empty string")
	}
}

func TestGetDirs(t *testing.T) {
	tests := []struct {
		name string
		fn   func() string
	}{
		{"GetCattNowPlayingFile", config.GetCattNowPlayingFile},
		{"GetConfigDir", config.GetConfigDir},
		{"GetCacheDir", config.GetCacheDir},
		{"GetVoskModelDir", config.GetVoskModelDir},
		{"GetDownloadDir", config.GetDownloadDir},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.fn(); got == "" {
				t.Errorf("%s returned empty string", tt.name)
			}
		})
	}
}

func TestXDGDirectories(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directory behavior is Linux-specific")
	}

	configHome := filepath.Join(t.TempDir(), "config")
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))

	if got, want := config.GetConfigDir(), filepath.Join(configHome, "disco"); got != want {
		t.Errorf("GetConfigDir() = %q, want %q", got, want)
	}
	if got, want := config.GetCacheDir(), filepath.Join(cacheHome, "disco"); got != want {
		t.Errorf("GetCacheDir() = %q, want %q", got, want)
	}
	if got, want := config.GetVoskModelDir(), filepath.Join(cacheHome, "vosk-model"); got != want {
		t.Errorf("GetVoskModelDir() = %q, want %q", got, want)
	}
	if got, want := config.GetMpvWatchSocket(), filepath.Join(configHome, "mpv", "socket"); got != want {
		t.Errorf("GetMpvWatchSocket() = %q, want %q", got, want)
	}
	if got, want := config.GetMpvWatchLaterDir(), filepath.Join(configHome, "mpv", "watch_later"); got != want {
		t.Errorf("GetMpvWatchLaterDir() = %q, want %q", got, want)
	}
}

func TestUserDirectoriesFallbackToHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directory behavior is Linux-specific")
	}

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", home)

	if got, want := config.GetConfigDir(), filepath.Join(home, ".config", "disco"); got != want {
		t.Errorf("GetConfigDir() = %q, want %q", got, want)
	}
	if got, want := config.GetCacheDir(), filepath.Join(home, ".cache", "disco"); got != want {
		t.Errorf("GetCacheDir() = %q, want %q", got, want)
	}
}

func TestUserDirectoriesFallbackWithoutHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directory behavior is Linux-specific")
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")

	for name, got := range map[string]string{
		"config": config.GetConfigDir(),
		"cache":  config.GetCacheDir(),
	} {
		if got == "" || !filepath.IsAbs(got) {
			t.Errorf("%s directory = %q, want a non-empty absolute path", name, got)
		}
	}
}

func TestUserDirectoriesRejectRelativeXDGValues(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directory behavior is Linux-specific")
	}

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "relative-config")
	t.Setenv("XDG_CACHE_HOME", "relative-cache")
	t.Setenv("HOME", home)

	if got, want := config.GetConfigDir(), filepath.Join(home, ".config", "disco"); got != want {
		t.Errorf("GetConfigDir() = %q, want %q", got, want)
	}
	if got, want := config.GetCacheDir(), filepath.Join(home, ".cache", "disco"); got != want {
		t.Errorf("GetCacheDir() = %q, want %q", got, want)
	}
}
