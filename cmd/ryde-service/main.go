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
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/config"
	"ryde-service/internal/controller/booking"
	"ryde-service/internal/controller/driver"
	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/controller/system"
	"ryde-service/internal/database"
	"ryde-service/internal/maps"
	"ryde-service/internal/media"
	"ryde-service/internal/model"
	"ryde-service/internal/payment"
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

	controllers, workers, err := wire(cfg, pool)
	if err != nil {
		return err
	}

	// The workers (offer expiry, refunds) stop with ctx; run waits for them so no sweep is cut off
	// mid-transaction before pool.Close.
	var running sync.WaitGroup
	for _, w := range workers {
		running.Go(func() { w.Run(ctx) })
	}
	defer func() {
		stop()
		running.Wait()
	}()

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.NewRouter(controllers),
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

// wire builds repository -> service -> controller for every feature, plus the offer expiry worker.
// Passenger and driver each get their own AuthService, bound to their own table.
func wire(cfg config.Config, pool *pgxpool.Pool) (server.Controllers, []worker, error) {
	hasher := security.NewArgon2idHasher()
	tokens, err := security.NewTokenIssuer(cfg.JWTSecret, nil)
	if err != nil {
		return server.Controllers{}, nil, err
	}
	fieldCipher, err := security.NewFieldCipher(cfg.DataEncryptionKey)
	if err != nil {
		return server.Controllers{}, nil, err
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
		return server.Controllers{}, nil, err
	}
	driverAuth, err := newAuth(model.RoleDriver)
	if err != nil {
		return server.Controllers{}, nil, err
	}

	passengerService := service.NewPassengerService(repository.NewPassengerRepository(pool), hasher, passengerAuth, nil)
	driverRepo := repository.NewDriverRepository(pool)
	driverService := service.NewDriverService(driverRepo, hasher, fieldCipher, driverAuth, nil)
	driverAvailabilityService := service.NewDriverAvailabilityService(driverRepo, fieldCipher, nil)
	rideOfferService := service.NewRideOfferService(repository.NewRideOfferRepository(pool), nil)
	bookingRepo := repository.NewBookingRepository(pool)
	bookingService := service.NewBookingService(bookingRepo, maps.NewRoutesClient(cfg.GoogleMapsAPIKey, "", nil), nil)

	snapURL, apiBaseURL := payment.Endpoints(cfg.MidtransProduction)
	midtrans := payment.NewMidtransClient(payment.MidtransConfig{
		ServerKey:          cfg.MidtransServerKey,
		SignatureSecretKey: cfg.MidtransSignatureSecretKey,
		SnapURL:            snapURL,
		APIBaseURL:         apiBaseURL,
	}, nil)
	paymentRepo := repository.NewPaymentRepository(pool)
	paymentService := service.NewPaymentService(paymentRepo, midtrans, nil)

	trackingService := service.NewTrackingService(repository.NewTrackingRepository(pool), fieldCipher, nil)
	afterTripService := service.NewAfterTripService(repository.NewAfterTripRepository(pool), nil)
	driverTripService := service.NewDriverTripService(repository.NewDriverTripRepository(pool), fieldCipher, nil)

	placeService, err := newPlaceService(cfg)
	if err != nil {
		return server.Controllers{}, nil, err
	}

	photos, err := media.NewLocalPhotoStore(cfg.ProfilePhotoDir, cfg.PublicBaseURL+server.APIV1Prefix+media.PhotoRoute)
	if err != nil {
		return server.Controllers{}, nil, err
	}
	newProfiles := func(role model.Role) *service.ProfileService {
		return service.NewProfileService(repository.NewProfileRepository(pool, role), hasher, fieldCipher, photos, nil)
	}
	driverProfiles := service.NewDriverProfileService(repository.NewDriverRepository(pool), fieldCipher, nil)

	return server.Controllers{
			PassengerAuth:      passenger.NewAuthController(passengerService, passengerAuth),
			PassengerBooking:   passenger.NewBookingController(bookingService, passengerAuth),
			PassengerProfile:   passenger.NewProfileController(passengerService, newProfiles(model.RolePassenger), passengerAuth),
			PassengerPayment:   passenger.NewPaymentController(paymentService, passengerAuth),
			PassengerPlaces:    passenger.NewPlacesController(placeService, passengerAuth),
			PassengerTracking:  passenger.NewTrackingController(trackingService, passengerAuth),
			PassengerAfterTrip: passenger.NewAfterTripController(afterTripService, passengerAuth),
			DriverAuth:         driver.NewAuthController(driverService, driverAuth),
			DriverAvailability: driver.NewAvailabilityController(driverAvailabilityService, driverAuth),
			DriverOffer:        driver.NewOfferController(rideOfferService, driverAuth),
			DriverProfile:      driver.NewProfileController(driverProfiles, newProfiles(model.RoleDriver), driverAuth),
			DriverTrip:         driver.NewTripController(driverTripService, driverAuth),
			BookingCancel:      booking.NewCancelController(bookingService, driverTripService, passengerAuth, driverAuth),
			ProfilePhoto:       system.NewProfilePhotoController(photos),
			PaymentWebhook:     system.NewPaymentWebhookController(paymentService),
		}, []worker{
			service.NewOfferExpiryWorker(bookingRepo, nil),
			service.NewRefundWorker(paymentRepo, midtrans, nil),
		}, nil
}

// newPlaceService builds the place search on the Google Maps key. Entrance photos are on only
// when the Street View key and signing secret are configured; without them entrances come
// without photos. A typed nil signer must not reach the service, so the interface stays nil.
func newPlaceService(cfg config.Config) (*service.PlaceService, error) {
	finder := maps.NewPlacesClient(cfg.GoogleMapsAPIKey, maps.PlacesEndpoints{}, nil)
	if !cfg.StreetViewEnabled() {
		slog.Info("entrance photos off: Street View key and signing secret not set")
		return service.NewPlaceService(finder, nil), nil
	}
	signer, err := maps.NewStreetViewSigner(cfg.StreetViewAPIKey, cfg.StreetViewSigningSecret, "")
	if err != nil {
		return nil, err
	}
	return service.NewPlaceService(finder, signer), nil
}

// worker is a background loop that runs until its context is cancelled.
type worker interface {
	Run(ctx context.Context)
}
