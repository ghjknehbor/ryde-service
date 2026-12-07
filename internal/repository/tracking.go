package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
)

const tripLocationColumns = `id, booking_id, actor_type, lat, lng, accuracy_m::float8, recorded_at, received_at`

// TrackingRepository reads the tracking state of a booking and stores passenger GPS points
// (table trip_locations) in PostgreSQL.
type TrackingRepository struct {
	pool *pgxpool.Pool
}

// NewTrackingRepository returns a repository that uses the given pool.
func NewTrackingRepository(pool *pgxpool.Pool) *TrackingRepository {
	return &TrackingRepository{pool: pool}
}

// GetTracking returns the passenger's booking and, when a driver is set, the driver with vehicle and
// last known position, from one snapshot. It returns model.ErrBookingNotFound when the booking does
// not exist or belongs to another passenger (also for an ID that is not a UUID). It loads facts only;
// which statuses may be tracked is decided by the service.
func (r *TrackingRepository) GetTracking(ctx context.Context, bookingID, passengerID string) (model.Tracking, error) {
	var tracking model.Tracking
	err := pgx.BeginTxFunc(ctx, r.pool, readSnapshot, func(tx pgx.Tx) error {
		booking, err := scanBooking(tx.QueryRow(ctx, bookingForPassengerQuery, bookingID, passengerID))
		if isNotFound(err) {
			return model.ErrBookingNotFound
		}
		if err != nil {
			return err
		}
		tracking.Booking = booking
		if booking.DriverID == nil {
			return nil
		}
		tracking.Driver, err = trackingDriver(ctx, tx, bookingID, *booking.DriverID)
		return err
	})
	if errors.Is(err, model.ErrBookingNotFound) {
		return model.Tracking{}, err
	}
	if err != nil {
		return model.Tracking{}, fmt.Errorf("repository: get tracking %s: %w", bookingID, err)
	}
	return tracking, nil
}

// RecordPassengerLocation stores one passenger point for the passenger's booking in one transaction.
// The booking row is locked first, so concurrent updates of one booking are decided one after the
// other and the update limit cannot be passed twice. build runs under the lock and sees the booking
// and the latest stored passenger point; it sets ReceivedAt of the row to insert. Its error is
// returned unchanged and nothing is stored. It returns model.ErrBookingNotFound for a booking that
// does not exist or belongs to another passenger.
func (r *TrackingRepository) RecordPassengerLocation(ctx context.Context, bookingID, passengerID string,
	build model.PassengerPointBuilder) error {
	var rejected error
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		booking, err := lockBooking(ctx, tx, bookingID, passengerID)
		if err != nil {
			return err
		}
		last, err := latestTripLocation(ctx, tx, bookingID, model.ActorTypePassenger)
		if err != nil {
			return err
		}
		point, err := build(booking, last)
		if err != nil {
			rejected = err
			return err
		}
		const insert = `
			INSERT INTO trip_locations (booking_id, actor_type, lat, lng, accuracy_m, recorded_at, received_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`
		_, err = tx.Exec(ctx, insert, bookingID, string(model.ActorTypePassenger), point.LatEnc, point.LngEnc,
			point.AccuracyM, point.RecordedAt, point.ReceivedAt)
		return err
	})
	switch {
	case rejected != nil:
		return rejected
	case errors.Is(err, model.ErrBookingNotFound):
		return err
	case err != nil:
		return fmt.Errorf("repository: record passenger location %s: %w", bookingID, err)
	}
	return nil
}

// latestTripLocation returns the latest point (by recorded_at) of one side of a booking, or nil when
// there is none. Served by trip_locations_trace_idx.
func latestTripLocation(ctx context.Context, tx pgx.Tx, bookingID string, actor model.ActorType) (*model.TripLocation, error) {
	const query = `SELECT ` + tripLocationColumns + `
		FROM trip_locations
		WHERE booking_id = $1 AND actor_type = $2
		ORDER BY recorded_at DESC
		LIMIT 1`
	var l model.TripLocation
	err := tx.QueryRow(ctx, query, bookingID, string(actor)).Scan(&l.ID, &l.BookingID, &l.ActorType, &l.LatEnc,
		&l.LngEnc, &l.AccuracyM, &l.RecordedAt, &l.ReceivedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// trackingDriver loads a booking's driver with their vehicle (bookingDriverColumns) and last known position.
func trackingDriver(ctx context.Context, tx pgx.Tx, bookingID, driverID string) (*model.TrackingDriver, error) {
	const query = `SELECT ` + bookingDriverColumns + `, d.last_lat::float8, d.last_lng::float8, d.last_seen_at` +
		bookingDriverFrom + ` WHERE d.id = $1`
	var d model.TrackingDriver
	var lat, lng *float64
	if err := scanBookingDriver(tx.QueryRow(ctx, query, driverID), bookingID, driverID, &d.BookingDriver,
		&lat, &lng, &d.PositionAt); err != nil {
		return nil, err
	}
	if lat != nil && lng != nil {
		d.Position = &model.LatLng{Lat: *lat, Lng: *lng}
	}
	return &d, nil
}
