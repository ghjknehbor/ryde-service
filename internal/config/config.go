// Package config loads the service configuration from environment variables.
//
// It plays the role of application.yml / @ConfigurationProperties in Spring Boot,
// but stays explicit: one struct, filled once at startup and passed to whoever needs it.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"

	"ryde-service/internal/security"
)

// DotEnvFile is the local settings file read at startup, relative to the working directory.
const DotEnvFile = ".env"

const (
	envPort              = "PORT"
	envDatabaseURL       = "DATABASE_URL"
	envGinMode           = "GIN_MODE"
	envJWTSecret         = "JWT_SECRET"
	envDataEncryptionKey = "DATA_ENCRYPTION_KEY"

	defaultPort    = "8080"
	defaultGinMode = "debug"
	releaseGinMode = "release" // gin.ReleaseMode; production must set GIN_MODE to this
)

// Configuration errors, returned by Load so the service fails fast at startup.
var (
	ErrMissingDatabaseURL = errors.New("config: " + envDatabaseURL + " is required")
	ErrWeakJWTSecret      = fmt.Errorf("config: %s is required and must have at least %d characters", envJWTSecret, security.MinJWTSecretLength)
	ErrBadEncryptionKey   = fmt.Errorf("config: %s is required: base64 of exactly %d random bytes", envDataEncryptionKey, security.AES256KeyLen)
)

// Config holds every setting the service needs at startup.
type Config struct {
	Port              string
	DatabaseURL       string
	GinMode           string
	JWTSecret         []byte // HMAC key for access, setup and MFA tokens
	DataEncryptionKey []byte // AES-256 key for the (enc) columns: totp_secret, licence_number
}

// Load reads the configuration from the environment and applies defaults.
// It fails fast when a required value is missing or too weak.
func Load() (Config, error) {
	cfg := Config{
		Port:        getEnv(envPort, defaultPort),
		DatabaseURL: os.Getenv(envDatabaseURL),
		GinMode:     getEnv(envGinMode, defaultGinMode),
		JWTSecret:   []byte(os.Getenv(envJWTSecret)),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, ErrMissingDatabaseURL
	}
	if len(cfg.JWTSecret) < security.MinJWTSecretLength {
		return Config{}, ErrWeakJWTSecret
	}
	key, err := base64.StdEncoding.DecodeString(os.Getenv(envDataEncryptionKey))
	if err != nil || len(key) != security.AES256KeyLen {
		return Config{}, ErrBadEncryptionKey
	}
	cfg.DataEncryptionKey = key
	return cfg, nil
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}
