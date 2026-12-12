// Package config centralizes discoteca's platform-specific configuration paths.
package config

import (
	"os"
	"path/filepath"
	"runtime"
)

var (
	IsWindows = runtime.GOOS == "windows"
	IsMac     = runtime.GOOS == "darwin"

	userHomeDirFunc   = os.UserHomeDir
	userConfigDirFunc = os.UserConfigDir
	userCacheDirFunc  = os.UserCacheDir
	tempDirFunc       = os.TempDir
)

func GetMpvWatchSocket() string {
	if IsWindows {
		return filepath.Join(userHomeDir(), "AppData", "Roaming", "mpv", "socket")
	}
	if IsMac {
		return filepath.Join(userHomeDir(), "Library", "Application Support", "mpv", "socket")
	}
	return filepath.Join(userConfigBaseDir(), "mpv", "socket")
}

func GetMpvWatchLaterDir() string {
	if IsWindows {
		return filepath.Join(userHomeDir(), "AppData", "Roaming", "mpv", "watch_later")
	}
	if IsMac {
		return filepath.Join(userHomeDir(), "Library", "Application Support", "mpv", "watch_later")
	}
	return filepath.Join(userConfigBaseDir(), "mpv", "watch_later")
}

func GetCattNowPlayingFile() string {
	return filepath.Join(tempDirFunc(), "catt_playing")
}

func GetConfigDir() string {
	return filepath.Join(userConfigBaseDir(), "disco")
}

// GetCacheDir returns the application cache directory.
func GetCacheDir() string {
	return filepath.Join(userCacheBaseDir(), "disco")
}

// GetVoskModelDir returns the default location for the Vosk model.
func GetVoskModelDir() string {
	return filepath.Join(userCacheBaseDir(), "vosk-model")
}

// GetDownloadDir returns the default directory for downloaded media.
func GetDownloadDir() string {
	home, err := userHomeDirFunc()
	if err == nil && home != "" {
		return filepath.Join(home, "Downloads", "disco")
	}
	return filepath.Join(GetConfigDir(), "downloads")
}

func userHomeDir() string {
	home, err := userHomeDirFunc()
	if err == nil && home != "" {
		return home
	}
	return filepath.Join(tempDirFunc(), "disco", "home")
}

func userConfigBaseDir() string {
	dir, err := userConfigDirFunc()
	if err == nil && filepath.IsAbs(dir) {
		return dir
	}
	return fallbackUserDir("config")
}

func userCacheBaseDir() string {
	dir, err := userCacheDirFunc()
	if err == nil && filepath.IsAbs(dir) {
		return dir
	}
	return fallbackUserDir("cache")
}

func fallbackUserDir(kind string) string {
	home, err := userHomeDirFunc()
	if err == nil && home != "" {
		if IsWindows {
			if kind == "config" {
				return filepath.Join(home, "AppData", "Roaming")
			}
			return filepath.Join(home, "AppData", "Local")
		}
		if IsMac {
			if kind == "config" {
				return filepath.Join(home, "Library", "Application Support")
			}
			return filepath.Join(home, "Library", "Caches")
		}
		if kind == "config" {
			return filepath.Join(home, ".config")
		}
		return filepath.Join(home, ".cache")
	}
	return filepath.Join(tempDirFunc(), "disco", kind)
}
