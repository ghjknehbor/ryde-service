package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"ryde-service/internal/model"
)

const (
	// recorded_at must lie within [now - maxRecordedBehind, now + maxRecordedAhead]: the apps send
	// live points every 5 s (driver) or 10 s (passenger), so an older point is stale or back-dated
	// (it would also stretch the time gap of the speed check), and a newer one is beyond clock skew.
	maxRecordedAhead  = time.Minute
	maxRecordedBehind = 2 * time.Minute

	// coordinateFormat writes a coordinate with the fewest digits that read back to the same float.
	coordinateFormat    = 'f'
	coordinatePrecision = -1
	coordinateBits      = 64
)

// TrackingStore is what TrackingService needs from the data layer. repository.TrackingRepository satisfies it.
type TrackingStore interface {
	GetTracking(ctx context.Context, bookingID, passengerID string) (model.Tracking, error)
	RecordPassengerLocation(ctx context.Context, bookingID, passengerID string, build model.PassengerPointBuilder) error
}

// TrackingView is the tracking state shown to the passenger.
type TrackingView struct {
	Booking model.Booking
	Driver  *model.TrackingDriver
	ETAMin  *int // nil when the driver's position is unknown
}

// TrackingService implements api_contract/passenger/passenger_tracking.yaml: driver tracking and
// the passenger's location while waiting for pickup.
type TrackingService struct {
	store  TrackingStore
	cipher FieldEncrypter
	now    Clock
}

// NewTrackingService returns a TrackingService backed by the given store. cipher encrypts the
// passenger's points at rest (trip_locations lat/lng are "(enc)" columns).
func NewTrackingService(store TrackingStore, cipher FieldEncrypter, now Clock) *TrackingService {
	return &TrackingService{store: store, cipher: cipher, now: clockOrDefault(now)}
}

// Tracking returns the driver's position, the ETA and the status of the passenger's booking.
// It returns model.ErrBookingNotFound, model.ErrTrackingClosed for a booking that ended without a
// trip, and model.ErrInvalidStatus before assignment. Every trackable status is assigned or later,
// so the plate number is always shown (same rule as showsPlate). Once the trip is completed the
// driver's position is no longer shown: the booking stays readable, but must not let a former
// passenger follow the driver (T-13 security review).
func (s *TrackingService) Tracking(ctx context.Context, passengerID, bookingID string) (TrackingView, error) {
	if err := checkBookingID(bookingID); err != nil {
		return TrackingView{}, err
	}
	tracking, err := s.store.GetTracking(ctx, bookingID, passengerID)
	if err != nil {
		return TrackingView{}, err
	}
	if err := model.CheckTrackable(tracking.Booking.Status); err != nil {
		return TrackingView{}, err
	}
	view := TrackingView{Booking: tracking.Booking, Driver: tracking.Driver, ETAMin: trackingETA(tracking)}
	if tracking.Booking.Status == model.BookingStatusCompleted && view.Driver != nil {
		driver := *view.Driver // copy, so the store's value is not changed
		driver.Position, driver.PositionAt = nil, nil
		view.Driver = &driver
	}
	return view, nil
}

// SharePassengerLocation stores the passenger's position for their booking while it is assigned or
// arrived. It returns model.ErrInvalidInput for bad coordinates, accuracy or a recorded_at outside
// [now - 2 min, now + 1 min], model.ErrBookingNotFound, model.ErrLocationSharingClosed outside pickup,
// model.ErrTooManyRequests within 5 s of the last accepted point and model.ErrImplausibleLocation
// for a jump faster than 200 km/h (model.CheckPassengerLocation).
func (s *TrackingService) SharePassengerLocation(ctx context.Context, passengerID, bookingID string, in model.PassengerLocation) error {
	if err := checkBookingID(bookingID); err != nil {
		return err
	}
	if err := validatePassengerLocation(in, s.now()); err != nil {
		return err
	}
	return s.store.RecordPassengerLocation(ctx, bookingID, passengerID,
		func(booking model.Booking, last *model.TripLocation) (model.TripLocation, error) {
			now := s.now() // under the booking lock: a request that waited for it is timed when it gets it
			if err := model.CheckLocationSharable(booking.Status); err != nil {
				return model.TripLocation{}, err
			}
			stored, err := s.decryptPoint(last)
			if err != nil {
				return model.TripLocation{}, err
			}
			if err := model.CheckPassengerLocation(stored, in, now); err != nil {
				return model.TripLocation{}, err
			}
			point, err := s.encryptPoint(in)
			point.ReceivedAt = now
			return point, err
		})
}

// trackingETA is the ETA in minutes for the booking's status (plan T-13 A2): to the pickup while
// assigned, to the destination in the trip, 0 once arrived or completed. nil when it needs the
// driver's position and that is unknown.
func trackingETA(t model.Tracking) *int {
	b := t.Booking
	var target model.LatLng
	switch b.Status {
	case model.BookingStatusAssigned:
		target = model.LatLng{Lat: b.PickupLat, Lng: b.PickupLng}
	case model.BookingStatusInTrip:
		target = model.LatLng{Lat: b.DestLat, Lng: b.DestLng}
	default:
		zero := 0
		return &zero
	}
	if t.Driver == nil || t.Driver.Position == nil {
		return nil
	}
	eta := model.ETAMinutes(model.DistanceKM(*t.Driver.Position, target), AverageSpeedKMH(b.VehicleType))
	return &eta
}

func validatePassengerLocation(in model.PassengerLocation, now time.Time) error {
	if err := validateLivePoint(in.Point, in.RecordedAt, now); err != nil {
		return err
	}
	if in.AccuracyM != nil && *in.AccuracyM < 0 {
		return fmt.Errorf("%w: accuracy_m must not be negative", model.ErrInvalidInput)
	}
	return nil
}

// validateLivePoint checks a position sent live by an app (passenger or driver): valid coordinates
// and a recorded_at within [now - maxRecordedBehind, now + maxRecordedAhead].
func validateLivePoint(point model.LatLng, recordedAt, now time.Time) error {
	if !validCoordinates(point.Lat, point.Lng) {
		return errInvalidCoordinates()
	}
	if recordedAt.After(now.Add(maxRecordedAhead)) {
		return fmt.Errorf("%w: recorded_at is in the future", model.ErrInvalidInput)
	}
	if recordedAt.Before(now.Add(-maxRecordedBehind)) {
		return fmt.Errorf("%w: recorded_at is too old; send live positions only", model.ErrInvalidInput)
	}
	return nil
}

func (s *TrackingService) encryptPoint(in model.PassengerLocation) (model.TripLocation, error) {
	latEnc, lngEnc, err := encryptPosition(s.cipher, in.Point)
	if err != nil {
		return model.TripLocation{}, err
	}
	return model.TripLocation{
		ActorType:  model.ActorTypePassenger,
		LatEnc:     latEnc,
		LngEnc:     lngEnc,
		AccuracyM:  in.AccuracyM,
		RecordedAt: in.RecordedAt,
	}, nil
}

// decryptPoint reads a stored point back; nil stays nil.
func (s *TrackingService) decryptPoint(l *model.TripLocation) (*model.StoredPassengerLocation, error) {
	return decryptTripLocation(s.cipher, l)
}

// decryptTripLocation reads a stored trip_locations point back; nil stays nil. Shared by the
// passenger's own location checks and the driver's view of the passenger (DriverTripService).
func decryptTripLocation(cipher FieldEncrypter, l *model.TripLocation) (*model.StoredPassengerLocation, error) {
	if l == nil {
		return nil, nil
	}
	lat, err := decryptCoordinate(cipher, l.LatEnc)
	if err != nil {
		return nil, err
	}
	lng, err := decryptCoordinate(cipher, l.LngEnc)
	if err != nil {
		return nil, err
	}
	return &model.StoredPassengerLocation{
		PassengerLocation: model.PassengerLocation{Point: model.LatLng{Lat: lat, Lng: lng}, AccuracyM: l.AccuracyM, RecordedAt: l.RecordedAt},
		ReceivedAt:        l.ReceivedAt,
	}, nil
}

// encryptPosition encrypts the coordinates of a point for trip_locations (lat/lng are "(enc)"
// columns). Shared by passenger and driver points.
func encryptPosition(cipher FieldEncrypter, p model.LatLng) (latEnc, lngEnc string, err error) {
	if latEnc, err = cipher.Encrypt(formatCoordinate(p.Lat)); err != nil {
		return "", "", fmt.Errorf("service: encrypt location: %w", err)
	}
	if lngEnc, err = cipher.Encrypt(formatCoordinate(p.Lng)); err != nil {
		return "", "", fmt.Errorf("service: encrypt location: %w", err)
	}
	return latEnc, lngEnc, nil
}

func decryptCoordinate(cipher FieldEncrypter, enc string) (float64, error) {
	plain, err := cipher.Decrypt(enc)
	if err != nil {
		return 0, fmt.Errorf("service: decrypt location: %w", err)
	}
	v, err := strconv.ParseFloat(plain, coordinateBits)
	if err != nil {
		// Not wrapped: the parse error quotes the decrypted value, which must not reach the log.
		return 0, errors.New("service: stored location is not a number")
	}
	return v, nil
}

func formatCoordinate(v float64) string {
	return strconv.FormatFloat(v, coordinateFormat, coordinatePrecision, coordinateBits)
}
