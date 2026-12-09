package config_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"ryde-service/internal/config"
)

const (
	testDatabaseURL = "postgres://localhost/ryde"
	testMapsAPIKey  = "maps-key"

	testMidtransServerKey = "SB-Mid-server-test"
	testMidtransSigKey    = "signature-secret"
)

var (
	validSecret = strings.Repeat("s", 32)
	validKey    = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
)

func setEnv(t *testing.T, databaseURL, secret, key string) {
	t.Helper()
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("JWT_SECRET", secret)
	t.Setenv("DATA_ENCRYPTION_KEY", key)
	t.Setenv("GOOGLE_MAPS_API_KEY", testMapsAPIKey)
	t.Setenv("MIDTRANS_SERVER_KEY", testMidtransServerKey)
	t.Setenv("MIDTRANS_SIGNATURE_SECRET_KEY", testMidtransSigKey)
	t.Setenv("MIDTRANS_ENVIRONMENT", "")
	t.Setenv("GOOGLE_STREETVIEW_API_KEY", "")
	t.Setenv("GOOGLE_STREETVIEW_SIGNING_SECRET", "")
	t.Setenv("PORT", "")
	t.Setenv("GIN_MODE", "")
	t.Setenv("PROFILE_PHOTO_DIR", "")
	t.Setenv("PUBLIC_BASE_URL", "")
}

func TestLoad_Valid(t *testing.T) {
	setEnv(t, testDatabaseURL, validSecret, validKey)

	cfg, err := config.Load()

	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(cfg.JWTSecret) != validSecret || len(cfg.DataEncryptionKey) != 32 {
		t.Errorf("Load() = %+v, want the secret and the decoded 32-byte key", cfg)
	}
	if cfg.GoogleMapsAPIKey != testMapsAPIKey {
		t.Errorf("GoogleMapsAPIKey = %q, want %q", cfg.GoogleMapsAPIKey, testMapsAPIKey)
	}
	if cfg.Port != "8080" || cfg.GinMode != "debug" {
		t.Errorf("Port, GinMode = %q, %q; want the defaults 8080, debug", cfg.Port, cfg.GinMode)
	}
	if cfg.MidtransServerKey != testMidtransServerKey || cfg.MidtransSignatureSecretKey != testMidtransSigKey ||
		cfg.MidtransProduction {
		t.Errorf("Midtrans = %q, %q, production %v; want both keys and the sandbox default",
			cfg.MidtransServerKey, cfg.MidtransSignatureSecretKey, cfg.MidtransProduction)
	}
}

func TestLoad_MidtransEnvironment(t *testing.T) {
	tests := []struct {
		value          string
		wantProduction bool
		wantErr        error
	}{
		{value: "sandbox", wantProduction: false},
		{value: "production", wantProduction: true},
		{value: "live", wantErr: config.ErrBadMidtransEnv},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			setEnv(t, testDatabaseURL, validSecret, validKey)
			t.Setenv("MIDTRANS_ENVIRONMENT", tt.value)

			cfg, err := config.Load()

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("Load() error = %v, want %v", err, tt.wantErr)
			}
			if cfg.MidtransProduction != tt.wantProduction {
				t.Errorf("MidtransProduction = %v, want %v", cfg.MidtransProduction, tt.wantProduction)
			}
		})
	}
}

func TestLoad_MissingMidtransKey(t *testing.T) {
	for _, name := range []string{"MIDTRANS_SERVER_KEY", "MIDTRANS_SIGNATURE_SECRET_KEY"} {
		t.Run(name, func(t *testing.T) {
			setEnv(t, testDatabaseURL, validSecret, validKey)
			t.Setenv(name, "")

			_, err := config.Load()

			if !errors.Is(err, config.ErrMissingMidtransKey) {
				t.Errorf("Load() error = %v, want ErrMissingMidtransKey", err)
			}
		})
	}
}

func TestLoad_StreetView(t *testing.T) {
	const svKey = "sv-key"
	validSigningSecret := base64.URLEncoding.EncodeToString([]byte("signing-secret-bytes"))
	tests := []struct {
		name        string
		key         string
		secret      string
		wantEnabled bool
		wantErr     error
	}{
		{name: "neither: photos off", wantEnabled: false},
		{name: "both", key: svKey, secret: validSigningSecret, wantEnabled: true},
		{name: "key only", key: svKey, wantErr: config.ErrBadStreetView},
		{name: "secret only", secret: validSigningSecret, wantErr: config.ErrBadStreetView},
		{name: "secret not url-safe base64", key: svKey, secret: "not base64!", wantErr: config.ErrBadStreetView},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnv(t, testDatabaseURL, validSecret, validKey)
			t.Setenv("GOOGLE_STREETVIEW_API_KEY", tt.key)
			t.Setenv("GOOGLE_STREETVIEW_SIGNING_SECRET", tt.secret)

			cfg, err := config.Load()

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("Load() error = %v, want %v", err, tt.wantErr)
			}
			if cfg.StreetViewEnabled() != tt.wantEnabled {
				t.Errorf("StreetViewEnabled() = %v, want %v", cfg.StreetViewEnabled(), tt.wantEnabled)
			}
			if tt.wantEnabled && string(cfg.StreetViewSigningSecret) != "signing-secret-bytes" {
				t.Errorf("StreetViewSigningSecret = %q, want the decoded secret", cfg.StreetViewSigningSecret)
			}
			if err != nil && strings.Contains(err.Error(), tt.secret) && tt.secret != "" {
				t.Errorf("error %q leaks the secret", err)
			}
		})
	}
}

func TestLoad_MissingMapsAPIKey(t *testing.T) {
	setEnv(t, testDatabaseURL, validSecret, validKey)
	t.Setenv("GOOGLE_MAPS_API_KEY", "")

	_, err := config.Load()

	if !errors.Is(err, config.ErrMissingMapsAPIKey) {
		t.Errorf("Load() error = %v, want ErrMissingMapsAPIKey", err)
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name        string
		databaseURL string
		secret      string
		key         string
		wantErr     error
	}{
		{name: "missing database url", secret: validSecret, key: validKey, wantErr: config.ErrMissingDatabaseURL},
		{name: "missing jwt secret", databaseURL: testDatabaseURL, key: validKey, wantErr: config.ErrWeakJWTSecret},
		{name: "jwt secret 31 characters", databaseURL: testDatabaseURL, secret: validSecret[:31], key: validKey,
			wantErr: config.ErrWeakJWTSecret},
		{name: "missing encryption key", databaseURL: testDatabaseURL, secret: validSecret, wantErr: config.ErrBadEncryptionKey},
		{name: "encryption key not base64", databaseURL: testDatabaseURL, secret: validSecret, key: "not base64!",
			wantErr: config.ErrBadEncryptionKey},
		{name: "encryption key 16 bytes", databaseURL: testDatabaseURL, secret: validSecret,
			key: base64.StdEncoding.EncodeToString(make([]byte, 16)), wantErr: config.ErrBadEncryptionKey},
		{name: "encryption key 33 bytes", databaseURL: testDatabaseURL, secret: validSecret,
			key: base64.StdEncoding.EncodeToString(make([]byte, 33)), wantErr: config.ErrBadEncryptionKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnv(t, tt.databaseURL, tt.secret, tt.key)

			_, err := config.Load()

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Load() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
