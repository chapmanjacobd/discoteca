package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func setPathResolvers(
	t *testing.T,
	home func() (string, error),
	config func() (string, error),
	cache func() (string, error),
	temp func() string,
) {
	t.Helper()

	oldHome := userHomeDirFunc
	oldConfig := userConfigDirFunc
	oldCache := userCacheDirFunc
	oldTemp := tempDirFunc
	t.Cleanup(func() {
		userHomeDirFunc = oldHome
		userConfigDirFunc = oldConfig
		userCacheDirFunc = oldCache
		tempDirFunc = oldTemp
	})

	userHomeDirFunc = home
	userConfigDirFunc = config
	userCacheDirFunc = cache
	tempDirFunc = temp
}

func setPlatform(t *testing.T, windows, mac bool) {
	t.Helper()

	oldWindows := IsWindows
	oldMac := IsMac
	t.Cleanup(func() {
		IsWindows = oldWindows
		IsMac = oldMac
	})

	IsWindows = windows
	IsMac = mac
}

func TestGetDirs(t *testing.T) {
	setPathResolvers(t, os.UserHomeDir, os.UserConfigDir, os.UserCacheDir, os.TempDir)

	tests := []struct {
		name string
		fn   func() string
	}{
		{"GetCattNowPlayingFile", GetCattNowPlayingFile},
		{"GetConfigDir", GetConfigDir},
		{"GetCacheDir", GetCacheDir},
		{"GetVoskModelDir", GetVoskModelDir},
		{"GetDownloadDir", GetDownloadDir},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.fn(); got == "" {
				t.Errorf("%s returned empty string", tt.name)
			}
		})
	}
}

func TestMpvLocations(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	config := filepath.Join(t.TempDir(), "config")
	setPathResolvers(
		t,
		func() (string, error) { return home, nil },
		func() (string, error) { return config, nil },
		func() (string, error) { return filepath.Join(t.TempDir(), "cache"), nil },
		func() string { return t.TempDir() },
	)

	tests := []struct {
		name       string
		windows    bool
		mac        bool
		wantSocket string
		wantLater  string
	}{
		{
			name:       "linux",
			wantSocket: filepath.Join(config, "mpv", "socket"),
			wantLater:  filepath.Join(config, "mpv", "watch_later"),
		},
		{
			name:       "macOS",
			mac:        true,
			wantSocket: filepath.Join(home, "Library", "Application Support", "mpv", "socket"),
			wantLater:  filepath.Join(home, "Library", "Application Support", "mpv", "watch_later"),
		},
		{
			name:       "Windows",
			windows:    true,
			wantSocket: filepath.Join(home, "AppData", "Roaming", "mpv", "socket"),
			wantLater:  filepath.Join(home, "AppData", "Roaming", "mpv", "watch_later"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setPlatform(t, tt.windows, tt.mac)

			if got := GetMpvWatchSocket(); got != tt.wantSocket {
				t.Errorf("GetMpvWatchSocket() = %q, want %q", got, tt.wantSocket)
			}
			if got := GetMpvWatchLaterDir(); got != tt.wantLater {
				t.Errorf("GetMpvWatchLaterDir() = %q, want %q", got, tt.wantLater)
			}
		})
	}
}

func TestXDGDirectories(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directory behavior is Linux-specific")
	}

	setPlatform(t, false, false)
	home := t.TempDir()
	absoluteConfig := filepath.Join(t.TempDir(), "config")
	absoluteCache := filepath.Join(t.TempDir(), "cache")
	tests := []struct {
		name       string
		configHome string
		cacheHome  string
		wantConfig string
		wantCache  string
	}{
		{
			name:       "absolute",
			configHome: absoluteConfig,
			cacheHome:  absoluteCache,
			wantConfig: absoluteConfig,
			wantCache:  absoluteCache,
		},
		{
			name:       "relative",
			configHome: "relative-config",
			cacheHome:  "relative-cache",
			wantConfig: filepath.Join(home, ".config"),
			wantCache:  filepath.Join(home, ".cache"),
		},
		{
			name:       "empty",
			wantConfig: filepath.Join(home, ".config"),
			wantCache:  filepath.Join(home, ".cache"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", tt.configHome)
			t.Setenv("XDG_CACHE_HOME", tt.cacheHome)
			t.Setenv("HOME", home)

			if got, want := GetConfigDir(), filepath.Join(tt.wantConfig, "disco"); got != want {
				t.Errorf("GetConfigDir() = %q, want %q", got, want)
			}
			if got, want := GetCacheDir(), filepath.Join(tt.wantCache, "disco"); got != want {
				t.Errorf("GetCacheDir() = %q, want %q", got, want)
			}
			if got, want := GetVoskModelDir(), filepath.Join(tt.wantCache, "vosk-model"); got != want {
				t.Errorf("GetVoskModelDir() = %q, want %q", got, want)
			}
			if got, want := GetMpvWatchSocket(), filepath.Join(tt.wantConfig, "mpv", "socket"); got != want {
				t.Errorf("GetMpvWatchSocket() = %q, want %q", got, want)
			}
			if got, want := GetMpvWatchLaterDir(), filepath.Join(tt.wantConfig, "mpv", "watch_later"); got != want {
				t.Errorf("GetMpvWatchLaterDir() = %q, want %q", got, want)
			}
		})
	}
}

func TestUserDirectoryFallbacks(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	temp := filepath.Join(t.TempDir(), "temp")
	tests := []struct {
		name       string
		windows    bool
		mac        bool
		wantConfig string
		wantCache  string
	}{
		{
			name:       "linux",
			wantConfig: filepath.Join(home, ".config"),
			wantCache:  filepath.Join(home, ".cache"),
		},
		{
			name:       "macOS",
			mac:        true,
			wantConfig: filepath.Join(home, "Library", "Application Support"),
			wantCache:  filepath.Join(home, "Library", "Caches"),
		},
		{
			name:       "Windows",
			windows:    true,
			wantConfig: filepath.Join(home, "AppData", "Roaming"),
			wantCache:  filepath.Join(home, "AppData", "Local"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setPlatform(t, tt.windows, tt.mac)
			setPathResolvers(
				t,
				func() (string, error) { return home, nil },
				func() (string, error) { return "", errors.New("config unavailable") },
				func() (string, error) { return "", errors.New("cache unavailable") },
				func() string { return temp },
			)

			if got, want := GetConfigDir(), filepath.Join(tt.wantConfig, "disco"); got != want {
				t.Errorf("GetConfigDir() = %q, want %q", got, want)
			}
			if got, want := GetCacheDir(), filepath.Join(tt.wantCache, "disco"); got != want {
				t.Errorf("GetCacheDir() = %q, want %q", got, want)
			}
		})
	}
}

func TestUserDirectoryFallbacksWithoutHome(t *testing.T) {
	temp := filepath.Join(t.TempDir(), "temp")
	setPlatform(t, false, false)
	setPathResolvers(
		t,
		func() (string, error) { return "", errors.New("home unavailable") },
		func() (string, error) { return "", errors.New("config unavailable") },
		func() (string, error) { return "", errors.New("cache unavailable") },
		func() string { return temp },
	)

	if got, want := GetConfigDir(), filepath.Join(temp, "disco", "config", "disco"); got != want {
		t.Errorf("GetConfigDir() = %q, want %q", got, want)
	}
	if got, want := GetCacheDir(), filepath.Join(temp, "disco", "cache", "disco"); got != want {
		t.Errorf("GetCacheDir() = %q, want %q", got, want)
	}
}

func TestDownloadDirectory(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "config")
	tests := []struct {
		name      string
		home      string
		homeError error
		want      string
	}{
		{
			name: "home directory",
			home: filepath.Join(t.TempDir(), "home"),
		},
		{
			name:      "config fallback on home error",
			homeError: errors.New("home unavailable"),
			want:      filepath.Join(configDir, "downloads"),
		},
		{
			name: "config fallback on empty home",
			want: filepath.Join(configDir, "downloads"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setPathResolvers(
				t,
				func() (string, error) { return tt.home, tt.homeError },
				func() (string, error) { return configDir, nil },
				func() (string, error) { return filepath.Join(t.TempDir(), "cache"), nil },
				os.TempDir,
			)

			want := tt.want
			if tt.homeError == nil && tt.home != "" {
				want = filepath.Join(tt.home, "Downloads", "disco")
			} else {
				want = filepath.Join(configDir, "disco", "downloads")
			}
			if got := GetDownloadDir(); got != want {
				t.Errorf("GetDownloadDir() = %q, want %q", got, want)
			}
		})
	}
}
