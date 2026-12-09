package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
)

const (
	// driverTripStatuses are the statuses of a booking the driver is on: paid, not finished. A driver
	// has at most one such booking, because assignment needs the driver awaiting_payment.
	driverTripStatuses = `('assigned', 'arrived', 'in_trip')`

	bookingForDriverQuery = `SELECT ` + bookingColumns + ` FROM bookings WHERE id = $1 AND driver_id = $2`

	currentBookingQuery = `SELECT ` + bookingColumns + ` FROM bookings
		WHERE driver_id = $1 AND status IN ` + driverTripStatuses + `
		ORDER BY assigned_at DESC
		LIMIT 1`

	// clearDriverColumns takes the driver off a booking that goes back to draft or offering, so a
	// receipt never shows a driver the passenger did not get (README G-9 done-when).
	clearDriverColumns = `driver_id = NULL, vehicle_id = NULL, driver_accepted_at = NULL, payment_due_by = NULL,
		assigned_at = NULL, arrived_at = NULL`
)

// DriverTripRepository stores the driver's trip steps (arrived, start, complete) and the driver's
// cancel. It shares BookingRepository's lock order: booking, then offer, then driver, then payment.
// A booking is the driver's when bookings.driver_id is the driver; any other is
// model.ErrBookingNotFound, also one the driver cancelled (the cancel clears driver_id).
type DriverTripRepository struct {
	pool *pgxpool.Pool
}

// NewDriverTripRepository returns a repository that uses the given pool.
func NewDriverTripRepository(pool *pgxpool.Pool) *DriverTripRepository {
	return &DriverTripRepository{pool: pool}
}

// CurrentBooking returns the driver's booking in assigned, arrived or in_trip with the passenger,
// or nil when there is none.
func (r *DriverTripRepository) CurrentBooking(ctx context.Context, driverID string) (*model.CurrentBooking, error) {
	var current *model.CurrentBooking
	err := pgx.BeginTxFunc(ctx, r.pool, readSnapshot, func(tx pgx.Tx) error {
		booking, err := scanBooking(tx.QueryRow(ctx, currentBookingQuery, driverID))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var passenger model.OfferPassenger
		if err := tx.QueryRow(ctx, offerPassengerQuery, booking.PassengerID).Scan(&passenger.FullName, &passenger.RatingAvg); err != nil {
			return err
		}
		current = &model.CurrentBooking{Booking: booking, Passenger: passenger}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("repository: current booking of driver %s: %w", driverID, err)
	}
	return current, nil
}

// PassengerPoint returns the driver's booking with the passenger's latest stored point, from one
// snapshot. It returns model.ErrBookingNotFound for a booking that is not the driver's. Which
// statuses may be read and how old a point may be is decided by the service.
func (r *DriverTripRepository) PassengerPoint(ctx context.Context, bookingID, driverID string) (model.PassengerPointForDriver, error) {
	var out model.PassengerPointForDriver
	err := pgx.BeginTxFunc(ctx, r.pool, readSnapshot, func(tx pgx.Tx) error {
		booking, err := scanBooking(tx.QueryRow(ctx, bookingForDriverQuery, bookingID, driverID))
		if isNotFound(err) {
			return model.ErrBookingNotFound
		}
		if err != nil {
			return err
		}
		out.Booking = booking
		out.Last, err = latestTripLocation(ctx, tx, bookingID, model.ActorTypePassenger)
		return err
	})
	if errors.Is(err, model.ErrBookingNotFound) {
		return model.PassengerPointForDriver{}, err
	}
	if err != nil {
		return model.PassengerPointForDriver{}, fmt.Errorf("repository: passenger point of booking %s: %w", bookingID, err)
	}
	return out, nil
}

// Arrive marks the driver's assigned booking arrived at a.Now when a.Position is within
// model.ArrivalRadiusM of the pickup (model.CheckArrival).
func (r *DriverTripRepository) Arrive(ctx context.Context, a model.TripAction) (model.TripStep, error) {
	return inDriverBooking(ctx, r.pool, a.BookingID, a.DriverID, "arrive", func(tx pgx.Tx, b model.Booking) (model.TripStep, error) {
		if err := model.CheckArrival(b, a.Position); err != nil {
			return model.TripStep{}, err
		}
		const query = `UPDATE bookings SET status = 'arrived', arrived_at = $2, updated_at = $2 WHERE id = $1`
		return moveTo(ctx, tx, b, query, model.BookingStatusArrived, a)
	})
}

// Start starts the trip of the driver's arrived booking at a.Now (model.CheckStart).
func (r *DriverTripRepository) Start(ctx context.Context, a model.TripAction) (model.TripStep, error) {
	return inDriverBooking(ctx, r.pool, a.BookingID, a.DriverID, "start", func(tx pgx.Tx, b model.Booking) (model.TripStep, error) {
		if err := model.CheckStart(b); err != nil {
			return model.TripStep{}, err
		}
		const query = `UPDATE bookings SET status = 'in_trip', started_at = $2, updated_at = $2 WHERE id = $1`
		return moveTo(ctx, tx, b, query, model.BookingStatusInTrip, a)
	})
}

// Complete completes the driver's in_trip booking at a.Now (model.CheckCompletion) in one
// transaction: booking completed, a pending payout of the fare (model.CalculatePayout with the
// booking's own fare setting), driver available again.
func (r *DriverTripRepository) Complete(ctx context.Context, a model.TripAction) (model.CompletedTrip, error) {
	return inDriverBooking(ctx, r.pool, a.BookingID, a.DriverID, "complete", func(tx pgx.Tx, b model.Booking) (model.CompletedTrip, error) {
		if err := model.CheckCompletion(b, a.Position, a.GotOffEarly); err != nil {
			return model.CompletedTrip{}, err
		}
		const query = `UPDATE bookings SET status = 'completed', completed_at = $2, updated_at = $2 WHERE id = $1`
		step, err := moveTo(ctx, tx, b, query, model.BookingStatusCompleted, a)
		if err != nil {
			return model.CompletedTrip{}, err
		}
		if err := releaseDriver(ctx, tx, a.DriverID, a.Now, model.DriverAvailabilityOnBooking); err != nil {
			return model.CompletedTrip{}, err
		}
		done := model.CompletedTrip{TripStep: step}
		done.Payout, done.PayoutStatus, err = insertTripPayout(ctx, tx, b, a.DriverID, a.Now)
		return done, err
	})
}

// Cancel cancels the driver's booking in one transaction (driver_trip.yaml, cancel): the driver is
// available again, a cancellations row records the reason without a fee (plan T-18 D1), and the
// booking moves as model.DriverCancelOutcomeFor decides. Going back to draft or offering takes the
// driver off the booking; offering is picked up by the offer worker (StalledAutomaticBookings), which
// offers it to the next driver, never this one again. A no-show refunds a paid amount in full.
// It returns model.ErrBookingNotFound, model.ErrCannotCancelInTrip, model.ErrInvalidStatus and
// *model.NoShowTooEarlyError as decided by model.CheckDriverCancel.
func (r *DriverTripRepository) Cancel(ctx context.Context, req model.DriverCancelRequest) (model.DriverCancelResult, error) {
	return inDriverBooking(ctx, r.pool, req.BookingID, req.DriverID, "cancel", func(tx pgx.Tx, b model.Booking) (model.DriverCancelResult, error) {
		if err := model.CheckDriverCancel(b, req.Reason, req.Now); err != nil {
			return model.DriverCancelResult{}, err
		}
		outcome := model.DriverCancelOutcomeFor(b, req.Reason)
		if err := releaseDriver(ctx, tx, req.DriverID, req.Now,
			model.DriverAvailabilityAwaitingPayment, model.DriverAvailabilityOnBooking); err != nil {
			return model.DriverCancelResult{}, err
		}
		const insertCancellation = `
			INSERT INTO cancellations (booking_id, cancelled_by, actor_id, reason, fee_amount, created_at)
			VALUES ($1, 'driver', $2, $3, 0, $4)`
		if _, err := tx.Exec(ctx, insertCancellation, b.ID, req.DriverID, string(req.Reason), req.Now); err != nil {
			return model.DriverCancelResult{}, err
		}
		if err := applyDriverCancel(ctx, tx, b, outcome.Status, req.Now); err != nil {
			return model.DriverCancelResult{}, err
		}
		if err := insertEvent(ctx, tx, b.ID, &b.Status, outcome.Status, model.ActorTypeDriver, &req.DriverID, req.Now); err != nil {
			return model.DriverCancelResult{}, err
		}
		return model.DriverCancelResult{BookingID: b.ID, Status: outcome.Status, Rematching: outcome.Rematching,
			DriverAvailability: model.DriverAvailabilityAvailable}, nil
	})
}

// applyDriverCancel moves the booking to the outcome of a driver cancel: cancelled with a full
// refund of what was paid, draft with driver_cancelled (manual, unpaid), or automatic offering
// without a driver (unpaid automatic, or a paid booking being re-matched).
func applyDriverCancel(ctx context.Context, tx pgx.Tx, b model.Booking, to model.BookingStatus, now time.Time) error {
	switch to {
	case model.BookingStatusCancelled:
		const cancel = `UPDATE bookings SET status = 'cancelled', cancelled_at = $2, updated_at = $2 WHERE id = $1`
		if _, err := tx.Exec(ctx, cancel, b.ID, now); err != nil {
			return err
		}
		return refundPaidInFull(ctx, tx, b.ID, model.RefundReasonDriverCancel, now)
	case model.BookingStatusDraft:
		const draft = `UPDATE bookings SET status = 'draft', match_last_result = 'driver_cancelled', ` +
			clearDriverColumns + `, updated_at = $2 WHERE id = $1`
		_, err := tx.Exec(ctx, draft, b.ID, now)
		return err
	}
	const offering = `UPDATE bookings SET status = 'offering', match_method = 'automatic', match_last_result = NULL, ` +
		clearDriverColumns + `, updated_at = $2 WHERE id = $1`
	_, err := tx.Exec(ctx, offering, b.ID, now)
	return err
}

// insertTripPayout records the pending payout of a completed trip and returns its amounts and status.
func insertTripPayout(ctx context.Context, tx pgx.Tx, b model.Booking, driverID string, now time.Time) (model.PayoutAmounts, model.PayoutStatus, error) {
	var commissionPct float64
	const fareSetting = `SELECT commission_pct::float8 FROM fare_settings WHERE id = $1`
	if err := tx.QueryRow(ctx, fareSetting, b.FareSettingID).Scan(&commissionPct); err != nil {
		return model.PayoutAmounts{}, "", err
	}
	p := model.CalculatePayout(b.FareTotal, b.BookingFee, commissionPct)
	const insert = `
		INSERT INTO payouts (booking_id, driver_id, gross_amount, booking_fee, commission_amount, net_amount,
			status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7, $7)
		RETURNING status`
	var status model.PayoutStatus
	err := tx.QueryRow(ctx, insert, b.ID, driverID, p.Gross, p.BookingFee, p.Commission, p.Net, now).Scan(&status)
	return p, status, err
}

// moveTo runs update (parameters: booking ID, time) for a trip step and appends the status event
// with the driver as actor.
func moveTo(ctx context.Context, tx pgx.Tx, b model.Booking, update string, to model.BookingStatus, a model.TripAction) (model.TripStep, error) {
	if _, err := tx.Exec(ctx, update, b.ID, a.Now); err != nil {
		return model.TripStep{}, err
	}
	if err := insertEvent(ctx, tx, b.ID, &b.Status, to, model.ActorTypeDriver, &a.DriverID, a.Now); err != nil {
		return model.TripStep{}, err
	}
	return model.TripStep{BookingID: b.ID, Status: to, At: a.Now}, nil
}

// inDriverBooking runs fn in a transaction with the driver's booking locked. A booking that is not
// the driver's is model.ErrBookingNotFound. Rule errors of fn are returned unchanged (and roll
// back); any other error is wrapped with the action.
func inDriverBooking[T any](ctx context.Context, pool *pgxpool.Pool, bookingID, driverID, action string,
	fn func(tx pgx.Tx, b model.Booking) (T, error)) (T, error) {
	var out T
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		booking, err := scanBooking(tx.QueryRow(ctx, bookingForDriverQuery+` FOR UPDATE`, bookingID, driverID))
		if isNotFound(err) {
			return model.ErrBookingNotFound
		}
		if err != nil {
			return err
		}
		out, err = fn(tx, booking)
		return err
	})
	if err == nil {
		return out, nil
	}
	var zero T
	for _, rule := range driverTripRuleErrors {
		if errors.Is(err, rule) {
			return zero, err
		}
	}
	return zero, fmt.Errorf("repository: %s booking %s: %w", action, bookingID, err)
}

// driverTripRuleErrors are the rule errors of the trip steps and the driver cancel, passed on unchanged.
var driverTripRuleErrors = []error{
	model.ErrBookingNotFound, model.ErrInvalidStatus, model.ErrCannotCancelInTrip,
	model.ErrTooFarFromPickup, model.ErrTooFarFromDestination, model.ErrNoShowTooEarly,
}
