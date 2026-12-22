package config_test

import (
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/config"
)

func TestPublicDirectories(t *testing.T) {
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
