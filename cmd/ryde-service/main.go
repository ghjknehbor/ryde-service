// Command ryde-service starts the ride-hailing backend HTTP server.
//
// main is the composition root: it builds every dependency by hand and passes it
// down through constructors. This replaces Spring's @Autowired / component scanning.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/config"
	"ryde-service/internal/database"
	"ryde-service/internal/handler"
	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/security"
	"ryde-service/internal/server"
	"ryde-service/internal/service"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		slog.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

// run holds the real startup logic so deferred cleanups (pool.Close) run before exit.
func run() error {
	// ctx is cancelled on Ctrl+C or SIGTERM, which triggers the graceful shutdown below.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := loadSettingsFile(); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	gin.SetMode(cfg.GinMode)

	pool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	handlers, err := wireHandlers(cfg, pool)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.NewRouter(handlers),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	serverErr := make(chan error, 1)
	go func() {
		slog.Info("http server listening", "addr", srv.Addr)
		serverErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		slog.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// loadSettingsFile loads .env for local runs. In release mode the file is never read; if one is
// present there, a warning says so. Logs show the path only, never values.
func loadSettingsFile() error {
	if !config.DotEnvAllowed() {
		if _, err := os.Stat(config.DotEnvFile); err == nil {
			slog.Warn("settings file ignored in release mode", "path", config.DotEnvFile)
		}
		return nil
	}
	loaded, err := config.LoadDotEnv(config.DotEnvFile)
	if err != nil {
		return err
	}
	if loaded {
		slog.Info("loaded settings file; variables already set were kept", "path", config.DotEnvFile)
	}
	return nil
}

// wireHandlers builds repository -> service -> handler for every feature.
// Passenger and driver each get their own AuthService, bound to their own table.
func wireHandlers(cfg config.Config, pool *pgxpool.Pool) (server.Handlers, error) {
	hasher := security.NewArgon2idHasher()
	tokens, err := security.NewTokenIssuer(cfg.JWTSecret, nil)
	if err != nil {
		return server.Handlers{}, err
	}
	fieldCipher, err := security.NewFieldCipher(cfg.DataEncryptionKey)
	if err != nil {
		return server.Handlers{}, err
	}

	newAuth := func(role model.Role) (*service.AuthService, error) {
		return service.NewAuthService(role, service.AuthDeps{
			Accounts:      repository.NewAccountRepository(pool, role),
			RefreshTokens: repository.NewRefreshTokenRepository(pool, role),
			Tokens:        tokens,
			Hasher:        hasher,
			TOTP:          security.NewTOTP(),
			Cipher:        fieldCipher,
		})
	}
	passengerAuth, err := newAuth(model.RolePassenger)
	if err != nil {
		return server.Handlers{}, err
	}
	driverAuth, err := newAuth(model.RoleDriver)
	if err != nil {
		return server.Handlers{}, err
	}

	passengerService := service.NewPassengerService(repository.NewPassengerRepository(pool), hasher, passengerAuth, nil)
	driverService := service.NewDriverService(repository.NewDriverRepository(pool), hasher, fieldCipher, driverAuth, nil)

	return server.Handlers{
		Passenger:     handler.NewPassengerHandler(passengerService),
		Driver:        handler.NewDriverHandler(driverService),
		PassengerAuth: handler.NewAuthHandler(passengerAuth),
		DriverAuth:    handler.NewAuthHandler(driverAuth),
	}, nil
}
