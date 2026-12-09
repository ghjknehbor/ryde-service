package model

import "time"

// Passenger location sharing rules (passenger_tracking.yaml, POST /bookings/{id}/passenger-location).
const (
	PassengerLocationMinInterval = 5 * time.Second // at most one accepted point per booking in this time
	MaxPlausibleSpeedKMH         = 200.0           // a faster jump between two points is ignored
)

// Tracking is what the passenger's tracking screen is built from: the booking and, once a driver
// is set, that driver with their last known position.
type Tracking struct {
	Booking Booking
	Driver  *TrackingDriver
}

// TrackingDriver is the booking's driver with vehicle and last known position (drivers.last_*).
// The embedded ETAMin (offer ETA) is not used by tracking; the ETA is computed from Position.
type TrackingDriver struct {
	BookingDriver
	Position   *LatLng    // nil until the driver has sent a location
	PositionAt *time.Time // drivers.last_seen_at
}

// PassengerLocation is one position sent by the passenger app.
type PassengerLocation struct {
	Point      LatLng
	AccuracyM  *float64
	RecordedAt time.Time // device clock
}

// StoredPassengerLocation is a passenger point already stored for the booking, decrypted.
type StoredPassengerLocation struct {
	PassengerLocation
	ReceivedAt time.Time // server clock
}

// PassengerPointBuilder decides on a new passenger point for a booking that the store has locked,
// given the booking and the latest stored passenger point (nil if none). It returns the row to
// insert, or a domain error that rejects the point.
type PassengerPointBuilder func(booking Booking, last *TripLocation) (TripLocation, error)

// CheckTrackable returns nil when the passenger may track a booking in status: from assigned to
// completed (completed so the app sees the end and moves to rating). A booking that ended otherwise
// gives ErrTrackingClosed; one not assigned yet gives ErrInvalidStatus (plan T-13 D1).
func CheckTrackable(status BookingStatus) error {
	switch status {
	case BookingStatusAssigned, BookingStatusArrived, BookingStatusInTrip, BookingStatusCompleted:
		return nil
	case BookingStatusCancelled, BookingStatusExpired, BookingStatusNoDriver:
		return ErrTrackingClosed
	}
	return ErrInvalidStatus
}

// CheckLocationSharable returns nil while the passenger waits for pickup (assigned, arrived);
// every other status gives ErrLocationSharingClosed, as the contract says.
func CheckLocationSharable(status BookingStatus) error {
	if status == BookingStatusAssigned || status == BookingStatusArrived {
		return nil
	}
	return ErrLocationSharingClosed
}

// CheckPassengerLocation decides whether next is accepted after last (nil for the first point) at
// now: ErrTooManyRequests when last arrived less than PassengerLocationMinInterval ago (server
// clock), ErrImplausibleLocation when next was not recorded after last or the jump between them is
// faster than MaxPlausibleSpeedKMH. The speed uses the smaller of the device gap (recorded_at) and
// the server gap (received_at), so a client cannot widen the gap with made-up timestamps.
func CheckPassengerLocation(last *StoredPassengerLocation, next PassengerLocation, now time.Time) error {
	if last == nil {
		return nil
	}
	serverGap := now.Sub(last.ReceivedAt)
	if serverGap < PassengerLocationMinInterval {
		return ErrTooManyRequests
	}
	deviceGap := next.RecordedAt.Sub(last.RecordedAt)
	if deviceGap <= 0 {
		return ErrImplausibleLocation
	}
	if ImplausibleJump(last.Point, next.Point, min(deviceGap, serverGap)) {
		return ErrImplausibleLocation
	}
	return nil
}

// ImplausibleJump reports whether moving from one point to another within gap is faster than
// MaxPlausibleSpeedKMH. The one home of the speed rule for passenger and driver locations.
func ImplausibleJump(from, to LatLng, gap time.Duration) bool {
	return DistanceKM(from, to)/gap.Hours() > MaxPlausibleSpeedKMH
}
