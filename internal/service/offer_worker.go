package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"ryde-service/internal/model"
)

const (
	// OfferSweepInterval is how often the worker looks for expired offers. An offer is answered
	// at most this much later than its 60 s.
	OfferSweepInterval = 5 * time.Second
	// offerSweepBatch caps the work of one sweep so a backlog cannot block a tick for long.
	offerSweepBatch = 100
)

// OfferExpiryStore is what OfferExpiryWorker needs from the data layer. repository.BookingRepository satisfies it.
type OfferExpiryStore interface {
	ExpireDueOffers(ctx context.Context, now time.Time, limit int) (int, error)
	StalledAutomaticBookings(ctx context.Context, limit int) ([]model.Booking, error)
	OfferNextDriver(ctx context.Context, s model.DriverSearch, now, offerExpiresAt time.Time) (model.OfferPlaced, error)
}

// OfferExpiryWorker ends offers nobody answered within OfferTTL and keeps automatic matching going:
//   - manual booking: back to draft with match_last_result driver_no_response, the passenger picks again;
//   - automatic booking: offered to the next eligible driver, or ended as no_driver when nobody is left.
//
// It runs inside the service process. The store skips rows another instance has locked, so
// several instances may run the worker at once.
type OfferExpiryWorker struct {
	store    OfferExpiryStore
	now      Clock
	interval time.Duration
}

// NewOfferExpiryWorker returns a worker that sweeps every OfferSweepInterval.
func NewOfferExpiryWorker(store OfferExpiryStore, now Clock) *OfferExpiryWorker {
	return &OfferExpiryWorker{store: store, now: clockOrDefault(now), interval: OfferSweepInterval}
}

// Run sweeps until ctx is cancelled. Errors are logged and the next tick tries again.
func (w *OfferExpiryWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.Sweep(ctx)
		}
	}
}

// Sweep does one round: expire due offers, then offer stalled automatic bookings to the next driver.
// Run calls it on every tick; tests call it directly.
func (w *OfferExpiryWorker) Sweep(ctx context.Context) {
	now := w.now()
	if _, err := w.store.ExpireDueOffers(ctx, now, offerSweepBatch); err != nil {
		slog.ErrorContext(ctx, "offer worker: expire offers", "error", err)
	}
	stalled, err := w.store.StalledAutomaticBookings(ctx, offerSweepBatch)
	if err != nil {
		slog.ErrorContext(ctx, "offer worker: list stalled bookings", "error", err)
		return
	}
	for _, booking := range stalled {
		_, err := w.store.OfferNextDriver(ctx, DriverSearchFor(booking, now), now, now.Add(OfferTTL))
		switch {
		case err == nil, errors.Is(err, model.ErrInvalidStatus):
			// Offered, or another instance or the passenger got there first.
		case errors.Is(err, model.ErrNoDriverAvailable):
			slog.InfoContext(ctx, "offer worker: no driver left", "booking_id", booking.ID)
		default:
			slog.ErrorContext(ctx, "offer worker: offer next driver", "booking_id", booking.ID, "error", err)
		}
	}
}
