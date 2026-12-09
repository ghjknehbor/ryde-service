package config_test

import (
	"errors"
	"testing"

	"ryde-service/internal/config"
)

func TestLoad_ProfilePhotoDefaults(t *testing.T) {
	setEnv(t, testDatabaseURL, validSecret, validKey)
	t.Setenv("PORT", "9090")

	cfg, err := config.Load()

	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ProfilePhotoDir != "data/profile-photos" || cfg.PublicBaseURL != "http://localhost:9090" {
		t.Errorf("dir, base URL = %q, %q; want data/profile-photos, http://localhost:9090", cfg.ProfilePhotoDir, cfg.PublicBaseURL)
	}
}

func TestLoad_ProfilePhotoSettings(t *testing.T) {
	setEnv(t, testDatabaseURL, validSecret, validKey)
	t.Setenv("PROFILE_PHOTO_DIR", "/var/lib/ryde/photos")
	t.Setenv("PUBLIC_BASE_URL", "https://api.ryde.example/")

	cfg, err := config.Load()

	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ProfilePhotoDir != "/var/lib/ryde/photos" || cfg.PublicBaseURL != "https://api.ryde.example" {
		t.Errorf("dir, base URL = %q, %q; want the settings, without the trailing slash", cfg.ProfilePhotoDir, cfg.PublicBaseURL)
	}
}

func TestLoad_PublicBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		ginMode string
		baseURL string
		wantErr error
	}{
		{name: "http outside release", baseURL: "http://192.168.1.10:8080"},
		{name: "behind a path prefix", baseURL: "https://example.com/ryde"},
		{name: "https in release", ginMode: "release", baseURL: "https://api.ryde.example"},
		{name: "missing in release", ginMode: "release", wantErr: config.ErrBadPublicBaseURL},
		{name: "http in release", ginMode: "release", baseURL: "http://api.ryde.example", wantErr: config.ErrBadPublicBaseURL},
		{name: "no scheme", baseURL: "api.ryde.example", wantErr: config.ErrBadPublicBaseURL},
		{name: "other scheme", baseURL: "ftp://api.ryde.example", wantErr: config.ErrBadPublicBaseURL},
		{name: "with query", baseURL: "https://api.ryde.example?x=1", wantErr: config.ErrBadPublicBaseURL},
		{name: "with fragment", baseURL: "https://api.ryde.example#x", wantErr: config.ErrBadPublicBaseURL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnv(t, testDatabaseURL, validSecret, validKey)
			t.Setenv("GIN_MODE", tt.ginMode)
			t.Setenv("PUBLIC_BASE_URL", tt.baseURL)

			_, err := config.Load()

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Load() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
