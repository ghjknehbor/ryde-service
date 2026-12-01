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

	"ryde-service/internal/config"
	"ryde-service/internal/database"
	"ryde-service/internal/handler"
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

	// Wiring: repository -> service -> handler.
	passengerRepo := repository.NewPassengerRepository(pool)
	passengerService := service.NewPassengerService(passengerRepo, security.NewArgon2idHasher())
	passengerHandler := handler.NewPassengerHandler(passengerService)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.NewRouter(server.Handlers{Passenger: passengerHandler}),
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
