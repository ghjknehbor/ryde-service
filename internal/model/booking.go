package model

import "time"

// Booking is one ride, from the draft to completion or cancellation (table bookings).
// The fare is fixed when the draft is created; amounts are whole rupiah.
type Booking struct {
	ID               string
	PassengerID      string
	DriverID         *string // set when a driver accepts; cleared if the booking goes back to draft or offering
	VehicleID        *string // snapshot of the vehicle used
	VehicleType      VehicleType
	PassengerCount   int
	MatchMethod      *MatchMethod // nil until the passenger starts matching
	MatchLastResult  *MatchResult // why the booking went back to draft; nil otherwise
	Status           BookingStatus
	PickupPlaceID    *string
	PickupPointLabel *string // entrance name, e.g. Main Lobby
	PickupLat        float64
	PickupLng        float64
	PickupNote       *string
	DestPlaceID      *string
	DestLabel        *string
	DestLat          float64
	DestLng          float64
	DistanceKM       float64
	DurationMin      int
	RoutePolyline    *string // encoded polyline, pickup to destination, from draft creation; nil before migration 0005
	FareSettingID    string
	FareBase         int64
	FareDistance     int64
	FareTime         int64
	BookingFee       int64
	FareTotal        int64 // charged up front
	DriverAcceptedAt *time.Time
	PaymentDueBy     *time.Time // 3 min after the driver accepted
	ExpiresAt        *time.Time // unpaid booking expires 15 min after creation
	PaidAt           *time.Time
	AssignedAt       *time.Time
	ArrivedAt        *time.Time
	StartedAt        *time.Time
	CompletedAt      *time.Time
	CancelledAt      *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Expired reports whether an unpaid booking has passed its expiry time at now.
func (b Booking) Expired(now time.Time) bool {
	return b.ExpiresAt != nil && !now.Before(*b.ExpiresAt)
}

// CheckPayable returns nil when the booking may be paid at now: a driver accepted it, the 3 minutes
// to pay (PaymentDueBy) and the 15 minutes of the booking (ExpiresAt) have not run out. Otherwise:
// ErrDriverNotAccepted before acceptance, ErrReservationExpired after the 3 minutes, ErrAlreadyPaid
// once assigned, and ErrInvalidStatus for an ended or expired booking.
func CheckPayable(b Booking, now time.Time) error {
	switch b.Status {
	case BookingStatusDraft, BookingStatusOffering:
		return ErrDriverNotAccepted
	case BookingStatusAssigned, BookingStatusArrived, BookingStatusInTrip, BookingStatusCompleted:
		return ErrAlreadyPaid
	case BookingStatusDriverAccepted:
		if b.Expired(now) {
			return ErrInvalidStatus
		}
		if b.PaymentDueBy == nil || !now.Before(*b.PaymentDueBy) {
			return ErrReservationExpired
		}
		return nil
	}
	return ErrInvalidStatus
}

// PaymentDeadline is when the checkout of a payable booking must close: the 3 minutes to pay, or the
// booking's own expiry if that comes first. Zero when neither is set.
func (b Booking) PaymentDeadline() time.Time {
	var deadline time.Time
	for _, t := range []*time.Time{b.PaymentDueBy, b.ExpiresAt} {
		if t != nil && (deadline.IsZero() || t.Before(deadline)) {
			deadline = *t
		}
	}
	return deadline
}

// BookingEvent is one status change of a booking (table booking_events, append-only).
type BookingEvent struct {
	ID         int64
	BookingID  string
	FromStatus *BookingStatus // nil for the first event
	ToStatus   BookingStatus
	ActorType  ActorType
	ActorID    *string // nil for system
	CreatedAt  time.Time
}

// TripLocation is one GPS point of a trip (table trip_locations), encrypted at rest.
type TripLocation struct {
	ID         int64
	BookingID  string
	ActorType  ActorType
	LatEnc     string    // AES-GCM ciphertext
	LngEnc     string    // AES-GCM ciphertext
	AccuracyM  *float64  // reported by the phone; nil when not sent
	RecordedAt time.Time // device clock
	ReceivedAt time.Time // server clock; update limits are checked against it
}

// Cancellation records who cancelled a booking and the fee (table cancellations).
type Cancellation struct {
	ID          string
	BookingID   string
	CancelledBy ActorType
	ActorID     *string
	Reason      CancelReason
	FeeAmount   int64
	CreatedAt   time.Time
}

// CancelFreeWindow is how long after assignment a passenger may cancel a paid booking without a fee
// (passenger_booking.yaml, cancel: "free within 2 minutes of assignment").
const CancelFreeWindow = 2 * time.Minute

// CancelRequest is a passenger's cancellation of their booking at Now.
type CancelRequest struct {
	BookingID   string
	PassengerID string
	Reason      CancelReason
	Now         time.Time
}

// CancelResult is a cancelled booking and the money involved, whole rupiah.
type CancelResult struct {
	BookingID string
	Status    BookingStatus
	Fee       int64 // kept from the payment
	Refund    int64 // returned to the passenger
}

// CheckCancellable returns nil when a booking in status may be cancelled: any status before the
// trip starts. A started or finished trip gives ErrCannotCancelInTrip; a booking that already ended
// otherwise (cancelled, expired, no_driver) gives ErrInvalidStatus.
func CheckCancellable(status BookingStatus) error {
	switch status {
	case BookingStatusDraft, BookingStatusOffering, BookingStatusDriverAccepted,
		BookingStatusAssigned, BookingStatusArrived:
		return nil
	case BookingStatusInTrip, BookingStatusCompleted:
		return ErrCannotCancelInTrip
	}
	return ErrInvalidStatus
}

// CancelCharge splits the paid amount of a booking cancelled at now into the fee kept and the
// refund. Nothing paid means nothing to split. The fee applies only to an assigned or arrived
// booking cancelled after CancelFreeWindow, and never exceeds what was paid.
func CancelCharge(b Booking, paid, cancelFee int64, now time.Time) (fee, refund int64) {
	if paid <= 0 {
		return 0, 0
	}
	charged := (b.Status == BookingStatusAssigned || b.Status == BookingStatusArrived) &&
		b.AssignedAt != nil && now.After(b.AssignedAt.Add(CancelFreeWindow))
	if charged {
		fee = min(cancelFee, paid)
	}
	return fee, paid - fee
}

// Rating is one side's rating of a finished trip (table ratings).
type Rating struct {
	ID        string
	BookingID string
	RaterType ActorType // passenger rates driver, driver rates passenger
	Stars     int       // 1-5
	Comment   *string
	CreatedAt time.Time
}

// BookingDetail is a booking as GET /bookings/{id} reads it: the booking, its pending offer (nil when
// none) and its driver (the accepted driver, else the driver of the pending offer; nil when none).
type BookingDetail struct {
	Booking      Booking
	PendingOffer *RideOffer
	Driver       *BookingDriver
}

// BookingDriver is a booking's driver with their vehicle, as shown to the passenger.
type BookingDriver struct {
	ID              string
	FullName        string
	RatingAvg       *float64
	ProfilePhotoURL *string
	VehicleMake     string
	VehicleModel    string
	VehicleColour   string
	PlateNumber     *string
	ETAMin          *int
}

// FirstName is the only part of the name shown to passengers.
func (d BookingDriver) FirstName() string {
	return firstName(d.FullName)
}
