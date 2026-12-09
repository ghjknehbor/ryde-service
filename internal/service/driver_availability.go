package service

import (
	"context"
	"time"

	"ryde-service/internal/model"
)

// DriverAvailabilityStore is what DriverAvailabilityService needs from the data layer.
// repository.DriverRepository satisfies it. Every method returns model.ErrDriverNotFound for an
// unknown or deleted driver.
type DriverAvailabilityStore interface {
	// GetDriverStatus returns the driver's availability with their latest offer and its booking.
	GetDriverStatus(ctx context.Context, driverID string) (model.DriverStatusView, error)
	// UpdateAvailability locks the driver row, asks decide for the next availability and stores it
	// when it differs from the current one. It returns the state after the call.
	UpdateAvailability(ctx context.Context, driverID string, decide model.AvailabilityDecider) (model.DriverState, error)
	// RecordDriverLocation locks the driver row, asks check whether point is accepted and stores it
	// as the driver's last position, and in the GPS trace of the booking the driver is on.
	RecordDriverLocation(ctx context.Context, driverID string, point model.DriverPoint, check model.DriverLocationCheck) error
}

// DriverLocation is one position sent by the driver app. Heading and speed are accepted by the
// contract but not stored (README G-25).
type DriverLocation struct {
	Point      model.LatLng
	RecordedAt time.Time // device clock
}

// DriverAvailabilityService implements api_contract/driver/driver_availability.yaml: going online
// or offline, the driver status and the driver's position.
type DriverAvailabilityService struct {
	store  DriverAvailabilityStore
	cipher FieldEncrypter
	now    Clock
}

// NewDriverAvailabilityService returns a DriverAvailabilityService backed by the given store. cipher
// encrypts the trip trace points (trip_locations lat/lng are "(enc)" columns).
func NewDriverAvailabilityService(store DriverAvailabilityStore, cipher FieldEncrypter, now Clock) *DriverAvailabilityService {
	return &DriverAvailabilityService{store: store, cipher: cipher, now: clockOrDefault(now)}
}

// SetAvailability puts the driver online (available) or offline and returns the resulting state.
// Asking for the state the driver is already in changes nothing. It returns
// model.ErrDriverSuspended, model.ErrPendingOffer or model.ErrActiveBooking as decided by
// model.NextAvailability.
func (s *DriverAvailabilityService) SetAvailability(ctx context.Context, driverID string, online bool) (model.DriverState, error) {
	return s.store.UpdateAvailability(ctx, driverID, func(state model.DriverState) (model.DriverAvailability, time.Time, error) {
		next, err := model.NextAvailability(state, online)
		return next, s.now(), err // timed under the row lock, like the passenger location
	})
}

// Status returns the driver's availability with the fields the contract sets for it (D7 of the
// rework plan): the pending offer, the booking waiting for payment or the current booking.
func (s *DriverAvailabilityService) Status(ctx context.Context, driverID string) (model.DriverStatusView, error) {
	view, err := s.store.GetDriverStatus(ctx, driverID)
	if err != nil {
		return model.DriverStatusView{}, err
	}
	return view.ForContract(), nil
}

// RecordLocation stores the driver's position and, while the driver is on a booking, adds it to that
// booking's GPS trace (encrypted). It returns model.ErrInvalidInput for bad
// coordinates or a recorded_at outside [now - 2 min, now + 1 min], and model.ErrDriverOffline,
// model.ErrTooManyRequests or model.ErrImplausibleLocation as decided by model.CheckDriverLocation.
func (s *DriverAvailabilityService) RecordLocation(ctx context.Context, driverID string, in DriverLocation) error {
	if err := validateLivePoint(in.Point, in.RecordedAt, s.now()); err != nil {
		return err
	}
	// Encrypted before the transaction, also when the driver is on no booking: the store decides
	// under the row lock whether a trace row is written, and encrypting is cheap.
	latEnc, lngEnc, err := encryptPosition(s.cipher, in.Point)
	if err != nil {
		return err
	}
	point := model.DriverPoint{Point: in.Point, LatEnc: latEnc, LngEnc: lngEnc, RecordedAt: in.RecordedAt}
	return s.store.RecordDriverLocation(ctx, driverID, point, func(state model.DriverState) (time.Time, error) {
		now := s.now() // under the row lock: a request that waited for it is timed when it gets it
		return now, model.CheckDriverLocation(state, in.Point, now)
	})
}
