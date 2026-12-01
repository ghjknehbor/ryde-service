// Package config loads the service configuration from environment variables.
//
// It plays the role of application.yml / @ConfigurationProperties in Spring Boot,
// but stays explicit: one struct, filled once at startup and passed to whoever needs it.
package config

import (
	"errors"
	"os"
)

const (
	envPort        = "PORT"
	envDatabaseURL = "DATABASE_URL"
	envGinMode     = "GIN_MODE"

	defaultPort    = "8080"
	defaultGinMode = "debug"
)

// ErrMissingDatabaseURL is returned when DATABASE_URL is not set.
var ErrMissingDatabaseURL = errors.New("config: " + envDatabaseURL + " is required")

// Config holds every setting the service needs at startup.
type Config struct {
	Port        string
	DatabaseURL string
	GinMode     string
}

// Load reads the configuration from the environment and applies defaults.
// It fails fast when a required value is missing.
func Load() (Config, error) {
	cfg := Config{
		Port:        getEnv(envPort, defaultPort),
		DatabaseURL: os.Getenv(envDatabaseURL),
		GinMode:     getEnv(envGinMode, defaultGinMode),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, ErrMissingDatabaseURL
	}
	return cfg, nil
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}
