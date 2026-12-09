package model

import (
	"fmt"
	"math"
	"time"
)

// Trip rules of api_contract/driver/driver_trip.yaml (Driver Trip steps 2–5 and the driver cancel).
const (
	ArrivalRadiusM    = 100             // POST /arrived is accepted this close to the pickup point
	CompletionRadiusM = 300             // POST /complete without a reason is accepted this close to the destination
	NoShowWait        = 5 * time.Minute // a passenger_no_show cancel is accepted this long after arriving
	// PassengerLocationFresh is how old the passenger's last point may be for the driver to see it;
	// an older point means the passenger stopped sharing (sharing: false).
	PassengerLocationFresh = 60 * time.Second

	metresPerKM = 1000
	percent     = 100
)

// CompleteReason is why a trip may end away from the destination (CompleteTripRequestDto.reason).
type CompleteReason string

// CompleteReasonPassengerGotOffEarly lets the driver complete the trip anywhere.
const CompleteReasonPassengerGotOffEarly CompleteReason = "passenger_got_off_early"

// DriverCancelReasons are the cancel_reason values a driver may give (plan T-18 A3).
var DriverCancelReasons = []CancelReason{
	CancelReasonDriverEmergency, CancelReasonVehicleProblem, CancelReasonUnsafeSituation, CancelReasonPassengerNoShow,
}

// TooFarError rejects an arrival or a completion too far from its point. errors.Is matches Sentinel
// (ErrTooFarFromPickup or ErrTooFarFromDestination); DistanceM goes into the error body.
type TooFarError struct {
	Sentinel  error
	DistanceM int
}

func (e *TooFarError) Error() string {
	return fmt.Sprintf("%s (%d m away)", e.Sentinel, e.DistanceM)
}

func (e *TooFarError) Unwrap() error { return e.Sentinel }

// NoShowTooEarlyError rejects a passenger_no_show cancel before AllowedFrom. errors.Is(err,
// ErrNoShowTooEarly) is true for it; AllowedFrom goes into the error body.
type NoShowTooEarlyError struct {
	AllowedFrom time.Time
}

func (e *NoShowTooEarlyError) Error() string { return ErrNoShowTooEarly.Error() }
func (e *NoShowTooEarlyError) Unwrap() error { return ErrNoShowTooEarly }

// DistanceM is the haversine distance between a and b in whole metres, rounded.
func DistanceM(a, b LatLng) int {
	return int(math.Round(DistanceKM(a, b) * metresPerKM))
}

// NoShowAllowedFrom is when a passenger_no_show cancel becomes possible after arriving at arrivedAt.
func NoShowAllowedFrom(arrivedAt time.Time) time.Time {
	return arrivedAt.Add(NoShowWait)
}

// CheckArrival returns nil when the driver at position may mark the booking arrived: it is assigned
// and position is within ArrivalRadiusM of the pickup point. Otherwise ErrInvalidStatus or a
// TooFarError for ErrTooFarFromPickup.
func CheckArrival(b Booking, position LatLng) error {
	if b.Status != BookingStatusAssigned {
		return ErrInvalidStatus
	}
	if d := DistanceM(position, LatLng{Lat: b.PickupLat, Lng: b.PickupLng}); d > ArrivalRadiusM {
		return &TooFarError{Sentinel: ErrTooFarFromPickup, DistanceM: d}
	}
	return nil
}

// CheckStart returns nil when the trip of the booking may start (it is arrived), else ErrInvalidStatus.
func CheckStart(b Booking) error {
	if b.Status != BookingStatusArrived {
		return ErrInvalidStatus
	}
	return nil
}

// CheckCompletion returns nil when the driver at position may complete the booking: it is in_trip,
// and position is within CompletionRadiusM of the destination unless the passenger got off early.
// Otherwise ErrInvalidStatus or a TooFarError for ErrTooFarFromDestination.
func CheckCompletion(b Booking, position LatLng, gotOffEarly bool) error {
	if b.Status != BookingStatusInTrip {
		return ErrInvalidStatus
	}
	if gotOffEarly {
		return nil
	}
	if d := DistanceM(position, LatLng{Lat: b.DestLat, Lng: b.DestLng}); d > CompletionRadiusM {
		return &TooFarError{Sentinel: ErrTooFarFromDestination, DistanceM: d}
	}
	return nil
}

// CheckDriverCancel returns nil when the booking's driver may cancel it at now with reason. The
// status rule is the passenger's (CheckCancellable): ErrCannotCancelInTrip once the trip started,
// ErrInvalidStatus once it ended. passenger_no_show needs an arrival (ErrInvalidStatus before, plan
// T-18 A4) and NoShowWait after it (NoShowTooEarlyError).
func CheckDriverCancel(b Booking, reason CancelReason, now time.Time) error {
	if err := CheckCancellable(b.Status); err != nil {
		return err
	}
	if reason != CancelReasonPassengerNoShow {
		return nil
	}
	if b.Status != BookingStatusArrived || b.ArrivedAt == nil {
		return ErrInvalidStatus
	}
	if allowedFrom := NoShowAllowedFrom(*b.ArrivedAt); now.Before(allowedFrom) {
		return &NoShowTooEarlyError{AllowedFrom: allowedFrom}
	}
	return nil
}

// DriverCancelOutcome is what a driver cancel does to the booking.
type DriverCancelOutcome struct {
	Status     BookingStatus // draft, offering or cancelled
	Rematching bool          // a paid booking offered to the next driver at no extra cost
}

// DriverCancelOutcomeFor decides what a driver cancel with reason does to the booking
// (driver_trip.yaml, cancel): passenger_no_show ends it as cancelled; before payment
// (driver_accepted) a manual booking goes back to draft and an automatic one to offering; after
// payment (assigned, arrived) it is re-matched automatically.
func DriverCancelOutcomeFor(b Booking, reason CancelReason) DriverCancelOutcome {
	switch {
	case reason == CancelReasonPassengerNoShow:
		return DriverCancelOutcome{Status: BookingStatusCancelled}
	case b.Status == BookingStatusDriverAccepted && b.MatchMethod != nil && *b.MatchMethod == MatchMethodManual:
		return DriverCancelOutcome{Status: BookingStatusDraft}
	case b.Status == BookingStatusDriverAccepted:
		return DriverCancelOutcome{Status: BookingStatusOffering}
	}
	return DriverCancelOutcome{Status: BookingStatusOffering, Rematching: true}
}

// PayoutAmounts is the split of a trip fare between platform and driver, whole rupiah.
type PayoutAmounts struct {
	Gross      int64 // the fare the passenger paid
	BookingFee int64 // kept by the platform
	Commission int64 // the platform's share of the rest
	Net        int64 // paid to the driver: Gross - BookingFee - Commission
}

// CalculatePayout splits the fare of a completed trip: commission = commissionPct % of
// (fare − booking fee), rounded to the nearest rupiah (halves away from zero), and the driver gets
// the rest (plan T-18 A7, the formula of payouts.net_amount).
func CalculatePayout(fareTotal, bookingFee int64, commissionPct float64) PayoutAmounts {
	base := max(fareTotal-bookingFee, 0)
	commission := int64(math.Round(float64(base) * commissionPct / percent))
	return PayoutAmounts{Gross: fareTotal, BookingFee: bookingFee, Commission: commission, Net: base - commission}
}

// TripAction is a driver's step on one of their bookings at Now, at Position (arrived, start,
// complete; start has no position).
type TripAction struct {
	BookingID   string
	DriverID    string
	Position    LatLng
	GotOffEarly bool // complete only
	Now         time.Time
}

// TripStep is a booking after a trip step and when it happened.
type TripStep struct {
	BookingID string
	Status    BookingStatus
	At        time.Time
}

// CompletedTrip is a completed booking with the driver's payout.
type CompletedTrip struct {
	TripStep
	Payout PayoutAmounts
	// PayoutStatus is the stored payout's status: pending until payouts are sent (README G-2).
	PayoutStatus PayoutStatus
}

// DriverCancelRequest is a driver's cancellation of their booking at Now.
type DriverCancelRequest struct {
	BookingID string
	DriverID  string
	Reason    CancelReason
	Now       time.Time
}

// DriverCancelResult is a booking after the driver cancelled it.
type DriverCancelResult struct {
	BookingID          string
	Status             BookingStatus
	Rematching         bool
	DriverAvailability DriverAvailability
}

// CurrentBooking is the driver's assigned booking as GET /drivers/me/current-booking shows it.
type CurrentBooking struct {
	Booking   Booking
	Passenger OfferPassenger
}

// PassengerPointForDriver is the booking a driver asks the passenger's position for, with the
// passenger's latest stored point (nil when none), still encrypted.
type PassengerPointForDriver struct {
	Booking Booking
	Last    *TripLocation
}

// PassengerPosition is the passenger's position as the driver sees it. Sharing is false when no
// point arrived within PassengerLocationFresh; every other field is then nil.
type PassengerPosition struct {
	Sharing           bool
	Point             *LatLng
	AccuracyM         *float64
	DistanceToPickupM *int
	UpdatedAt         *time.Time // received_at of the point (server clock)
}

// DriverPoint is a driver position accepted by POST /drivers/me/location: the plain point for
// drivers.last_* and, for the trip trace in trip_locations, the encrypted coordinates and the
// device time (plan T-18 D4).
type DriverPoint struct {
	Point      LatLng
	LatEnc     string
	LngEnc     string
	RecordedAt time.Time
}
