package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"ryde-service/internal/model"
)

// DriverTripStore is what DriverTripService needs from the data layer.
// repository.DriverTripRepository satisfies it. Every method that takes a booking ID returns
// model.ErrBookingNotFound when the booking is not the driver's.
type DriverTripStore interface {
	// CurrentBooking returns the driver's booking in assigned, arrived or in_trip; nil when none.
	CurrentBooking(ctx context.Context, driverID string) (*model.CurrentBooking, error)
	// PassengerPoint returns the driver's booking with the passenger's latest stored point.
	PassengerPoint(ctx context.Context, bookingID, driverID string) (model.PassengerPointForDriver, error)
	// Arrive, Start and Complete store a trip step after the model rule for it passed under the lock.
	Arrive(ctx context.Context, a model.TripAction) (model.TripStep, error)
	Start(ctx context.Context, a model.TripAction) (model.TripStep, error)
	Complete(ctx context.Context, a model.TripAction) (model.CompletedTrip, error)
	// Cancel stores the driver's cancel (model.CheckDriverCancel, model.DriverCancelOutcomeFor).
	Cancel(ctx context.Context, req model.DriverCancelRequest) (model.DriverCancelResult, error)
}

// DriverTripService implements the Driver Trip part of api_contract/driver/driver_trip.yaml: the
// assigned booking, the passenger's position, arrived, start, complete and the driver's cancel. The
// driver is always the owner of the access token.
type DriverTripService struct {
	store  DriverTripStore
	cipher FieldEncrypter
	now    Clock
}

// NewDriverTripService returns a DriverTripService backed by the given store. cipher decrypts the
// passenger's stored points.
func NewDriverTripService(store DriverTripStore, cipher FieldEncrypter, now Clock) *DriverTripService {
	return &DriverTripService{store: store, cipher: cipher, now: clockOrDefault(now)}
}

// CurrentBooking returns the driver's assigned booking, or nil when there is none.
func (s *DriverTripService) CurrentBooking(ctx context.Context, driverID string) (*model.CurrentBooking, error) {
	return s.store.CurrentBooking(ctx, driverID)
}

// PassengerLocation returns where the passenger of the driver's booking is waiting. It returns
// model.ErrBookingNotFound, and model.ErrLocationSharingClosed unless the booking is assigned or
// arrived. A passenger who sent no point within model.PassengerLocationFresh is sharing: false.
func (s *DriverTripService) PassengerLocation(ctx context.Context, driverID, bookingID string) (model.PassengerPosition, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.PassengerPosition{}, err
	}
	found, err := s.store.PassengerPoint(ctx, bookingID, driverID)
	if err != nil {
		return model.PassengerPosition{}, err
	}
	if err := model.CheckLocationSharable(found.Booking.Status); err != nil {
		return model.PassengerPosition{}, err
	}
	if found.Last == nil || s.now().Sub(found.Last.ReceivedAt) > model.PassengerLocationFresh {
		return model.PassengerPosition{Sharing: false}, nil
	}
	point, err := decryptTripLocation(s.cipher, found.Last)
	if err != nil {
		return model.PassengerPosition{}, err
	}
	b := found.Booking
	distance := model.DistanceM(point.Point, model.LatLng{Lat: b.PickupLat, Lng: b.PickupLng})
	receivedAt := point.ReceivedAt
	return model.PassengerPosition{
		Sharing:           true,
		Point:             &point.Point,
		AccuracyM:         point.AccuracyM,
		DistanceToPickupM: &distance,
		UpdatedAt:         &receivedAt,
	}, nil
}

// Arrive marks the driver's booking arrived. It returns model.ErrInvalidInput for bad coordinates,
// model.ErrBookingNotFound, model.ErrInvalidStatus unless assigned, and a *model.TooFarError for
// model.ErrTooFarFromPickup.
func (s *DriverTripService) Arrive(ctx context.Context, driverID, bookingID string, position model.LatLng) (model.TripStep, error) {
	if err := checkTripPosition(bookingID, position); err != nil {
		return model.TripStep{}, err
	}
	return s.store.Arrive(ctx, model.TripAction{BookingID: bookingID, DriverID: driverID, Position: position, Now: s.now()})
}

// Start starts the trip. It returns model.ErrBookingNotFound and model.ErrInvalidStatus unless arrived.
func (s *DriverTripService) Start(ctx context.Context, driverID, bookingID string) (model.TripStep, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.TripStep{}, err
	}
	return s.store.Start(ctx, model.TripAction{BookingID: bookingID, DriverID: driverID, Now: s.now()})
}

// Complete ends the trip and records the payout. reason may be nil or passenger_got_off_early, which
// lifts the distance rule; the fare stays the same (plan T-18 D3). It returns model.ErrInvalidInput
// for bad coordinates or another reason, model.ErrBookingNotFound, model.ErrInvalidStatus unless
// in_trip, and a *model.TooFarError for model.ErrTooFarFromDestination.
func (s *DriverTripService) Complete(ctx context.Context, driverID, bookingID string, position model.LatLng,
	reason *model.CompleteReason) (model.CompletedTrip, error) {
	if err := checkTripPosition(bookingID, position); err != nil {
		return model.CompletedTrip{}, err
	}
	if reason != nil && *reason != model.CompleteReasonPassengerGotOffEarly {
		return model.CompletedTrip{}, fmt.Errorf("%w: reason must be %s or null", model.ErrInvalidInput,
			model.CompleteReasonPassengerGotOffEarly)
	}
	return s.store.Complete(ctx, model.TripAction{BookingID: bookingID, DriverID: driverID, Position: position,
		GotOffEarly: reason != nil, Now: s.now()})
}

// Cancel cancels the driver's booking. It returns model.ErrReasonRequired without a reason,
// model.ErrInvalidInput for a reason drivers may not give, and the errors of DriverTripStore.Cancel.
func (s *DriverTripService) Cancel(ctx context.Context, driverID, bookingID string, reason *string) (model.DriverCancelResult, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.DriverCancelResult{}, err
	}
	cancelReason, err := driverCancelReason(reason)
	if err != nil {
		return model.DriverCancelResult{}, err
	}
	return s.store.Cancel(ctx, model.DriverCancelRequest{BookingID: bookingID, DriverID: driverID, Reason: cancelReason, Now: s.now()})
}

// driverCancelReason requires one of model.DriverCancelReasons (plan T-18 A3).
func driverCancelReason(reason *string) (model.CancelReason, error) {
	if reason == nil || strings.TrimSpace(*reason) == "" {
		return "", model.ErrReasonRequired
	}
	r := model.CancelReason(strings.TrimSpace(*reason))
	if !slices.Contains(model.DriverCancelReasons, r) {
		allowed := make([]string, len(model.DriverCancelReasons))
		for i, a := range model.DriverCancelReasons {
			allowed[i] = string(a)
		}
		return "", fmt.Errorf("%w: reason must be one of %s", model.ErrInvalidInput, strings.Join(allowed, ", "))
	}
	return r, nil
}

// checkTripPosition checks the booking ID and the position a driver sends with a trip step.
func checkTripPosition(bookingID string, position model.LatLng) error {
	if err := checkBookingID(bookingID); err != nil {
		return err
	}
	if !validCoordinates(position.Lat, position.Lng) {
		return errInvalidCoordinates()
	}
	return nil
}
