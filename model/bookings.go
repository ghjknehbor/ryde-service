package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type Booking struct {
	ID               uuid.UUID      `db:"id"`
	PassengerID      uuid.UUID      `db:"passenger_id"`
	DriverID         *uuid.UUID     `db:"driver_id"`
	VehicleID        *uuid.UUID     `db:"vehicle_id"`
	VehicleType      VehicleType    `db:"vehicle_type"`
	PassengerCount   int16          `db:"passenger_count"`
	MatchMethod      MatchMethod    `db:"match_method"`
	Status           BookingStatus  `db:"status"`
	PickupPlaceID    *string        `db:"pickup_place_id"`
	PickupPointLabel *string        `db:"pickup_point_label"`
	PickupLat        pgtype.Numeric `db:"pickup_lat"`
	PickupLng        pgtype.Numeric `db:"pickup_lng"`
	PickupNote       *string        `db:"pickup_note"`
	DestPlaceID      *string        `db:"dest_place_id"`
	DestLabel        *string        `db:"dest_label"`
	DestLat          pgtype.Numeric `db:"dest_lat"`
	DestLng          pgtype.Numeric `db:"dest_lng"`
	DistanceKM       pgtype.Numeric `db:"distance_km"`
	DurationMin      int32          `db:"duration_min"`
	FareSettingID    uuid.UUID      `db:"fare_setting_id"`
	FareBase         int64          `db:"fare_base"`
	FareDistance     int64          `db:"fare_distance"`
	FareTime         int64          `db:"fare_time"`
	BookingFee       int64          `db:"booking_fee"`
	FareTotal        int64          `db:"fare_total"`
	ReservedUntil    *time.Time     `db:"reserved_until"`
	ExpiresAt        *time.Time     `db:"expires_at"`
	PaidAt           *time.Time     `db:"paid_at"`
	AssignedAt       *time.Time     `db:"assigned_at"`
	ArrivedAt        *time.Time     `db:"arrived_at"`
	StartedAt        *time.Time     `db:"started_at"`
	CompletedAt      *time.Time     `db:"completed_at"`
	CancelledAt      *time.Time     `db:"cancelled_at"`
	CreatedAt        time.Time      `db:"created_at"`
	UpdatedAt        time.Time      `db:"updated_at"`
}

type BookingEvent struct {
	ID         int64          `db:"id"`
	BookingID  uuid.UUID      `db:"booking_id"`
	FromStatus *BookingStatus `db:"from_status"`
	ToStatus   BookingStatus  `db:"to_status"`
	ActorType  ActorType      `db:"actor_type"`
	ActorID    *uuid.UUID     `db:"actor_id"`
	CreatedAt  time.Time      `db:"created_at"`
}

type TripLocation struct {
	ID         int64     `db:"id"`
	BookingID  uuid.UUID `db:"booking_id"`
	ActorType  ActorType `db:"actor_type"`
	Lat        string    `db:"lat"`
	Lng        string    `db:"lng"`
	RecordedAt time.Time `db:"recorded_at"`
}

type Cancellation struct {
	ID          uuid.UUID    `db:"id"`
	BookingID   uuid.UUID    `db:"booking_id"`
	CancelledBy ActorType    `db:"cancelled_by"`
	ActorID     *uuid.UUID   `db:"actor_id"`
	Reason      CancelReason `db:"reason"`
	FeeAmount   int64        `db:"fee_amount"`
	CreatedAt   time.Time    `db:"created_at"`
}

type Rating struct {
	ID        uuid.UUID `db:"id"`
	BookingID uuid.UUID `db:"booking_id"`
	RaterType ActorType `db:"rater_type"`
	Stars     int16     `db:"stars"`
	Comment   *string   `db:"comment"`
	CreatedAt time.Time `db:"created_at"`
}
