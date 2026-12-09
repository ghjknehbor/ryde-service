// Package config loads the service configuration from environment variables.
//
// It plays the role of application.yml / @ConfigurationProperties in Spring Boot,
// but stays explicit: one struct, filled once at startup and passed to whoever needs it.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"

	"github.com/joho/godotenv"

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
	envGoogleMapsAPIKey  = "GOOGLE_MAPS_API_KEY"
	envMidtransServerKey = "MIDTRANS_SERVER_KEY"
	envMidtransSigKey    = "MIDTRANS_SIGNATURE_SECRET_KEY"
	envMidtransEnv       = "MIDTRANS_ENVIRONMENT"
	envStreetViewAPIKey  = "GOOGLE_STREETVIEW_API_KEY"
	envStreetViewSecret  = "GOOGLE_STREETVIEW_SIGNING_SECRET"
	envProfilePhotoDir   = "PROFILE_PHOTO_DIR"
	envPublicBaseURL     = "PUBLIC_BASE_URL"

	defaultPort    = "8080"
	defaultGinMode = "debug"

	defaultProfilePhotoDir = "data/profile-photos"
	localBaseURLPrefix     = "http://localhost:" // + port: the default public base URL outside release mode
	schemeHTTP             = "http"
	schemeHTTPS            = "https"
	releaseGinMode         = "release" // gin.ReleaseMode; production must set GIN_MODE to this

	// MIDTRANS_ENVIRONMENT values.
	midtransSandbox    = "sandbox"
	midtransProduction = "production"
)

// Configuration errors, returned by Load and LoadDotEnv so the service fails fast at startup.
var (
	// ErrDotEnvSyntax replaces the parser's own error, which can quote file content (secrets) verbatim.
	ErrDotEnvSyntax       = errors.New("config: settings file has invalid syntax (expected KEY=value lines)")
	ErrMissingDatabaseURL = errors.New("config: " + envDatabaseURL + " is required")
	ErrWeakJWTSecret      = fmt.Errorf("config: %s is required and must have at least %d characters", envJWTSecret, security.MinJWTSecretLength)
	ErrBadEncryptionKey   = fmt.Errorf("config: %s is required: base64 of exactly %d random bytes", envDataEncryptionKey, security.AES256KeyLen)
	ErrMissingMapsAPIKey  = errors.New("config: " + envGoogleMapsAPIKey + " is required")
	ErrMissingMidtransKey = errors.New("config: " + envMidtransServerKey + " and " + envMidtransSigKey + " are required")
	ErrBadMidtransEnv     = errors.New("config: " + envMidtransEnv + " must be " + midtransSandbox + " or " + midtransProduction)
	ErrBadPublicBaseURL   = errors.New("config: " + envPublicBaseURL + " must be an absolute http(s) URL without query, " +
		"such as https://api.ryde.example; in release mode it is required and must be https")
	ErrBadStreetView = errors.New("config: set both " + envStreetViewAPIKey + " and " + envStreetViewSecret +
		" (the secret is the URL-safe base64 signing secret from the Google Cloud console), or neither")
)

// Config holds every setting the service needs at startup.
type Config struct {
	Port              string
	DatabaseURL       string
	GinMode           string
	JWTSecret         []byte // HMAC key for access, setup and MFA tokens
	DataEncryptionKey []byte // AES-256 key for the (enc) columns: totp_secret, licence_number
	GoogleMapsAPIKey  string // Google Routes API key for booking routes; never logged

	MidtransServerKey          string // Midtrans API key (Snap, refunds); never logged
	MidtransSignatureSecretKey string // checks the signature of Midtrans notifications; never logged
	MidtransProduction         bool   // false: the Midtrans sandbox

	// Street View entrance photos (optional; both set or neither). The key is put into image links
	// the app loads, so it must be a separate key restricted to the Street View Static API.
	StreetViewAPIKey        string // never logged
	StreetViewSigningSecret []byte // decoded URL signing secret; never logged

	// Profile photos (README decision D1): the directory on the local disk, and the public base URL
	// the service is reached at, from which the photo links are built.
	ProfilePhotoDir string
	PublicBaseURL   string // without a trailing slash
}

// StreetViewEnabled reports whether entrance photos are configured.
func (c Config) StreetViewEnabled() bool {
	return c.StreetViewAPIKey != ""
}

// DotEnvAllowed reports whether a settings file may be loaded: everywhere except release mode.
// It reads GIN_MODE from the real environment, before any file is loaded, so a file cannot switch it.
// This stops a stray .env next to a production binary from silently supplying secrets.
func DotEnvAllowed() bool {
	return os.Getenv(envGinMode) != releaseGinMode
}

// LoadDotEnv copies the KEY=value lines of the file at path into the environment, for local development.
// godotenv expands $VAR in unquoted and double-quoted values; single-quote a value that contains $.
// A variable that is already set, even to an empty string, is kept: real environment variables always win.
// It reports whether a file was loaded. A missing file is not an error (deployments set real variables
// and have no file); a file that exists but cannot be read or parsed is.
func LoadDotEnv(path string) (bool, error) {
	err := godotenv.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return false, fmt.Errorf("config: read %s: %w", path, err) // an OS error, no file content
	}
	if err != nil {
		return false, fmt.Errorf("%w: %s", ErrDotEnvSyntax, path) // never wrap the parser's error
	}
	return true, nil
}

// Load reads the configuration from the environment and applies defaults.
// It fails fast when a required value is missing or too weak.
func Load() (Config, error) {
	cfg := Config{
		Port:             getEnv(envPort, defaultPort),
		DatabaseURL:      os.Getenv(envDatabaseURL),
		GinMode:          getEnv(envGinMode, defaultGinMode),
		JWTSecret:        []byte(os.Getenv(envJWTSecret)),
		GoogleMapsAPIKey: os.Getenv(envGoogleMapsAPIKey),

		MidtransServerKey:          os.Getenv(envMidtransServerKey),
		MidtransSignatureSecretKey: os.Getenv(envMidtransSigKey),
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
	if cfg.GoogleMapsAPIKey == "" {
		return Config{}, ErrMissingMapsAPIKey
	}
	if cfg.MidtransServerKey == "" || cfg.MidtransSignatureSecretKey == "" {
		return Config{}, ErrMissingMidtransKey
	}
	switch getEnv(envMidtransEnv, midtransSandbox) {
	case midtransSandbox:
	case midtransProduction:
		cfg.MidtransProduction = true
	default:
		return Config{}, ErrBadMidtransEnv
	}
	if err := loadStreetView(&cfg); err != nil {
		return Config{}, err
	}
	cfg.ProfilePhotoDir = getEnv(envProfilePhotoDir, defaultProfilePhotoDir)
	if cfg.PublicBaseURL, err = loadPublicBaseURL(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// loadPublicBaseURL reads the URL clients reach the service at. Photo links are stored with it,
// so in release mode it must be set and use https; locally it defaults to http://localhost:<port>.
func loadPublicBaseURL(cfg Config) (string, error) {
	raw := os.Getenv(envPublicBaseURL)
	release := cfg.GinMode == releaseGinMode
	if raw == "" {
		if release {
			return "", ErrBadPublicBaseURL
		}
		return localBaseURLPrefix + cfg.Port, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Scheme != schemeHTTPS && (release || parsed.Scheme != schemeHTTP)) {
		return "", ErrBadPublicBaseURL
	}
	return strings.TrimRight(raw, "/"), nil
}

// loadStreetView reads the optional Street View settings: both or neither, and a secret that is
// valid URL-safe base64. The decoding error is not wrapped, so the secret never reaches a log.
func loadStreetView(cfg *Config) error {
	key, secret := os.Getenv(envStreetViewAPIKey), os.Getenv(envStreetViewSecret)
	if key == "" && secret == "" {
		return nil
	}
	decoded, err := base64.URLEncoding.DecodeString(secret)
	if key == "" || err != nil || len(decoded) == 0 {
		return ErrBadStreetView
	}
	cfg.StreetViewAPIKey, cfg.StreetViewSigningSecret = key, decoded
	return nil
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}
