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
	LatEnc     string // AES-GCM ciphertext
	LngEnc     string // AES-GCM ciphertext
	RecordedAt time.Time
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

// Rating is one side's rating of a finished trip (table ratings).
type Rating struct {
	ID        string
	BookingID string
	RaterType ActorType // passenger rates driver, driver rates passenger
	Stars     int       // 1-5
	Comment   *string
	CreatedAt time.Time
}

type BookingDetail struct {
	Booking      Booking
	PendingOffer *RideOffer
	Driver       *BookingDriver
}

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

func (d BookingDriver) FirstName() string {
	return firstName(d.FullName)
}
