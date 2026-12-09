package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"ryde-service/internal/model"
)

const (
	// driverSinceColumn is when the driver (alias d) entered their availability. A driver whose
	// availability never changed has been offline since the account was created, so created_at
	// stands in for availability_changed_at (the contract's since is never null).
	driverSinceColumn = `COALESCE(d.availability_changed_at, d.created_at)`

	// lockDriverStateQuery locks a driver row for an availability or location change. Parallel
	// requests of one driver wait for each other, so two locations within 2 s cannot both pass.
	lockDriverStateQuery = `
		SELECT d.status, d.availability, ` + driverSinceColumn + `, d.last_lat::float8, d.last_lng::float8, d.last_seen_at
		FROM drivers d
		WHERE d.id = $1 AND d.deleted_at IS NULL
		FOR UPDATE`

	// driverStatusQuery reads the availability with the offer that matches it: the pending offer
	// while offered, otherwise the latest accepted offer and its booking. model.DriverStatusView
	// ForContract drops what the availability does not show.
	driverStatusQuery = `
		SELECT d.availability, ` + driverSinceColumn + `, o.id, o.expires_at, o.booking_id, b.payment_due_by
		FROM drivers d
		LEFT JOIN LATERAL (
			SELECT id, booking_id, expires_at
			FROM ride_offers
			WHERE driver_id = d.id
				AND status = (CASE WHEN d.availability = 'offered' THEN 'pending' ELSE 'accepted' END)::offer_status
			ORDER BY sent_at DESC
			LIMIT 1
		) o ON TRUE
		LEFT JOIN bookings b ON b.id = o.booking_id
		WHERE d.id = $1 AND d.deleted_at IS NULL`

	updateAvailabilityQuery = `
		UPDATE drivers SET availability = $2, availability_changed_at = $3, updated_at = $3
		WHERE id = $1`

	// updateDriverLocationQuery leaves updated_at alone: a position every 5 s is not a change of
	// the account, and last_seen_at already records it.
	updateDriverLocationQuery = `
		UPDATE drivers SET last_lat = $2, last_lng = $3, last_seen_at = $4
		WHERE id = $1`

	// insertDriverTraceQuery adds the point to the GPS trace of the booking the driver is on, if any
	// (plan T-18 D4; trip_locations: "driver: whole booking"). No such booking inserts nothing.
	insertDriverTraceQuery = `
		INSERT INTO trip_locations (booking_id, actor_type, lat, lng, recorded_at, received_at)
		SELECT id, 'driver', $2, $3, $4, $5 FROM bookings
		WHERE driver_id = $1 AND status IN ` + driverTripStatuses
)

// GetDriverStatus returns the driver's availability with their pending offer or the accepted
// offer and its booking. It returns model.ErrDriverNotFound for an unknown or deleted driver.
func (r *DriverRepository) GetDriverStatus(ctx context.Context, driverID string) (model.DriverStatusView, error) {
	var v model.DriverStatusView
	err := r.pool.QueryRow(ctx, driverStatusQuery, driverID).Scan(&v.Availability, &v.Since, &v.OfferID,
		&v.OfferExpiresAt, &v.BookingID, &v.PaymentDueBy)
	if isNotFound(err) {
		return model.DriverStatusView{}, model.ErrDriverNotFound
	}
	if err != nil {
		return model.DriverStatusView{}, fmt.Errorf("repository: driver status %s: %w", driverID, err)
	}
	return v, nil
}

// UpdateAvailability locks the driver row, asks decide for the next availability and stores it with
// its time when it differs from the current one. It returns the state after the call, the error of
// decide unchanged, and model.ErrDriverNotFound for an unknown or deleted driver.
func (r *DriverRepository) UpdateAvailability(ctx context.Context, driverID string, decide model.AvailabilityDecider) (model.DriverState, error) {
	var state model.DriverState
	var rejected error
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		state, err = lockDriverState(ctx, tx, driverID)
		if err != nil {
			return err
		}
		next, at, err := decide(state)
		if err != nil {
			rejected = err
			return err
		}
		if next == state.Availability {
			return nil
		}
		if _, err := tx.Exec(ctx, updateAvailabilityQuery, driverID, string(next), at); err != nil {
			return err
		}
		state.Availability, state.Since = next, &at
		return nil
	})
	if err := driverStateError(err, rejected, "update availability", driverID); err != nil {
		return model.DriverState{}, err
	}
	return state, nil
}

// RecordDriverLocation locks the driver row, asks check whether point is accepted and stores it as
// the driver's last position with the time check returns. While the driver is on a booking
// (assigned, arrived, in_trip) the encrypted point is also added to that booking's GPS trace. It
// returns the error of check unchanged, and model.ErrDriverNotFound for an unknown or deleted driver.
func (r *DriverRepository) RecordDriverLocation(ctx context.Context, driverID string, point model.DriverPoint, check model.DriverLocationCheck) error {
	var rejected error
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		state, err := lockDriverState(ctx, tx, driverID)
		if err != nil {
			return err
		}
		at, err := check(state)
		if err != nil {
			rejected = err
			return err
		}
		if _, err := tx.Exec(ctx, updateDriverLocationQuery, driverID, point.Point.Lat, point.Point.Lng, at); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, insertDriverTraceQuery, driverID, point.LatEnc, point.LngEnc, point.RecordedAt, at)
		return err
	})
	return driverStateError(err, rejected, "record location", driverID)
}

// lockDriverState locks and reads the driver row (lockDriverStateQuery). A missing or deleted
// driver is model.ErrDriverNotFound.
func lockDriverState(ctx context.Context, tx pgx.Tx, driverID string) (model.DriverState, error) {
	var s model.DriverState
	var lat, lng *float64
	err := tx.QueryRow(ctx, lockDriverStateQuery, driverID).Scan(&s.AccountStatus, &s.Availability, &s.Since,
		&lat, &lng, &s.LastSeenAt)
	if isNotFound(err) {
		return model.DriverState{}, model.ErrDriverNotFound
	}
	if err != nil {
		return model.DriverState{}, err
	}
	if lat != nil && lng != nil {
		s.Position = &model.LatLng{Lat: *lat, Lng: *lng}
	}
	return s, nil
}

// driverStateError passes a rule rejection and ErrDriverNotFound on unchanged and wraps any other
// database error with the action.
func driverStateError(err, rejected error, action, driverID string) error {
	switch {
	case err == nil:
		return nil
	case rejected != nil:
		return rejected
	case errors.Is(err, model.ErrDriverNotFound):
		return err
	}
	return fmt.Errorf("repository: %s for driver %s: %w", action, driverID, err)
}
