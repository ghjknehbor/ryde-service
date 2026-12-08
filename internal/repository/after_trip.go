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
	// Unique index of 0001: one rating per side and booking.
	ratingsOnePerSideIdx = "ratings_one_per_side_idx"

	ratingColumns = `id, booking_id, rater_type, stars, comment, created_at`
	refundColumns = `id, payment_id, amount, reason, gateway_ref, status, created_at, updated_at`
)

// readCommitted is set explicitly for ratings: refreshDriverRating relies on each statement taking a
// fresh snapshot after the driver lock, which repeatable read would turn into serialization errors.
var readCommitted = pgx.TxOptions{IsoLevel: pgx.ReadCommitted}

// AfterTripRepository stores ratings and reads receipts and the booking history
// (api_contract/passenger/passenger_after_trip.yaml) in PostgreSQL.
// Lock order as in BookingRepository: booking, then driver.
type AfterTripRepository struct {
	pool *pgxpool.Pool
}

// NewAfterTripRepository returns a repository that uses the given pool.
func NewAfterTripRepository(pool *pgxpool.Pool) *AfterTripRepository {
	return &AfterTripRepository{pool: pool}
}

// CreatePassengerRating stores a passenger's rating of their booking's driver in one transaction and
// updates the driver's rating_avg and rating_count. The booking row is locked first; check runs under
// the lock with the booking and whether the passenger already rated it, and its error is returned
// unchanged with nothing stored. Two ratings sent at the same moment are decided one after the other;
// ratings_one_per_side_idx is the last guard and also gives model.ErrAlreadyRated. It returns
// model.ErrBookingNotFound for a booking that does not exist or belongs to another passenger.
func (r *AfterTripRepository) CreatePassengerRating(ctx context.Context, in model.PassengerRating,
	check model.RatingCheck) (model.Rating, error) {
	var rating model.Rating
	var rejected error
	err := pgx.BeginTxFunc(ctx, r.pool, readCommitted, func(tx pgx.Tx) error {
		booking, err := lockBooking(ctx, tx, in.BookingID, in.PassengerID)
		if err != nil {
			return err
		}
		rated, err := hasRated(ctx, tx, in.BookingID, model.ActorTypePassenger)
		if err != nil {
			return err
		}
		if err := check(booking, rated); err != nil {
			rejected = err
			return err
		}
		if booking.DriverID == nil {
			return fmt.Errorf("completed booking %s has no driver", booking.ID)
		}
		const insert = `
			INSERT INTO ratings (booking_id, rater_type, stars, comment, created_at)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING ` + ratingColumns
		rating, err = scanRating(tx.QueryRow(ctx, insert, in.BookingID, string(model.ActorTypePassenger), in.Stars,
			in.Comment, in.CreatedAt))
		if err != nil {
			return err
		}
		return refreshDriverRating(ctx, tx, *booking.DriverID, in.CreatedAt)
	})
	switch {
	case rejected != nil:
		return model.Rating{}, rejected
	case errors.Is(err, model.ErrBookingNotFound):
		return model.Rating{}, err
	case isUniqueViolationOn(err, ratingsOnePerSideIdx):
		return model.Rating{}, model.ErrAlreadyRated
	case err != nil:
		return model.Rating{}, fmt.Errorf("repository: rate booking %s: %w", in.BookingID, err)
	}
	return rating, nil
}

// GetReceipt returns the passenger's booking with its driver (only once assigned, else nil), its paid
// payment (nil when nothing was paid) and that payment's refunds, from one snapshot. It returns
// model.ErrBookingNotFound when the booking does not exist or belongs to another passenger. The
// driver of a booking never assigned is not loaded at all: the passenger never saw its plate, so it
// stays out of the data (T-14 security review). Which statuses have a receipt is decided by the service.
func (r *AfterTripRepository) GetReceipt(ctx context.Context, bookingID, passengerID string) (model.Receipt, error) {
	var receipt model.Receipt
	err := pgx.BeginTxFunc(ctx, r.pool, readSnapshot, func(tx pgx.Tx) error {
		booking, err := scanBooking(tx.QueryRow(ctx, bookingForPassengerQuery, bookingID, passengerID))
		if isNotFound(err) {
			return model.ErrBookingNotFound
		}
		if err != nil {
			return err
		}
		receipt.Booking = booking
		if booking.AssignedAt != nil && booking.DriverID != nil {
			if receipt.Driver, err = receiptDriver(ctx, tx, bookingID, *booking.DriverID); err != nil {
				return err
			}
		}
		if receipt.Payment, err = settledPayment(ctx, tx, bookingID); err != nil || receipt.Payment == nil {
			return err
		}
		receipt.Refunds, err = refundsOf(ctx, tx, receipt.Payment.ID)
		return err
	})
	if errors.Is(err, model.ErrBookingNotFound) {
		return model.Receipt{}, err
	}
	if err != nil {
		return model.Receipt{}, fmt.Errorf("repository: get receipt %s: %w", bookingID, err)
	}
	return receipt, nil
}

// ListForPassenger returns one page of the passenger's bookings, newest first (ties by ID), and how
// many match in total, from one snapshot. Served by bookings_passenger_history_idx.
func (r *AfterTripRepository) ListForPassenger(ctx context.Context, q model.BookingHistoryQuery) (model.BookingHistoryPage, error) {
	const filter = ` FROM bookings WHERE passenger_id = $1 AND ($2::booking_status IS NULL OR status = $2::booking_status)`
	const count = `SELECT COUNT(*)` + filter
	const list = `SELECT ` + bookingColumns + filter + ` ORDER BY created_at DESC, id DESC LIMIT $3 OFFSET $4`
	var status *string
	if q.Status != nil {
		s := string(*q.Status)
		status = &s
	}
	var page model.BookingHistoryPage
	err := pgx.BeginTxFunc(ctx, r.pool, readSnapshot, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, count, q.PassengerID, status).Scan(&page.Total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, list, q.PassengerID, status, q.Limit, q.Offset)
		if err != nil {
			return err
		}
		page.Bookings, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Booking, error) {
			return scanBooking(row)
		})
		return err
	})
	if err != nil {
		return model.BookingHistoryPage{}, fmt.Errorf("repository: booking history of %s: %w", q.PassengerID, err)
	}
	return page, nil
}

// hasRated reports whether one side has already rated the booking.
func hasRated(ctx context.Context, tx pgx.Tx, bookingID string, rater model.ActorType) (bool, error) {
	const query = `SELECT EXISTS (SELECT 1 FROM ratings WHERE booking_id = $1 AND rater_type = $2)`
	var rated bool
	err := tx.QueryRow(ctx, query, bookingID, string(rater)).Scan(&rated)
	return rated, err
}

// refreshDriverRating sets the driver's rating_avg and rating_count from every passenger rating of
// their bookings. Recomputing instead of folding the new rating into the stored average keeps
// NUMERIC(3,2) rounding from adding up. The driver row is locked first, so the aggregate (a new
// statement, a new snapshot) sees every rating committed before: two ratings of one driver at the
// same moment cannot lose each other.
func refreshDriverRating(ctx context.Context, tx pgx.Tx, driverID string, now time.Time) error {
	const lock = `SELECT 1 FROM drivers WHERE id = $1 FOR UPDATE`
	if _, err := tx.Exec(ctx, lock, driverID); err != nil {
		return err
	}
	const update = `
		UPDATE drivers d SET rating_avg = s.avg, rating_count = s.n, updated_at = $3
		FROM (
			SELECT ROUND(AVG(r.stars), 2) AS avg, COUNT(*) AS n
			FROM ratings r JOIN bookings b ON b.id = r.booking_id
			WHERE b.driver_id = $1 AND r.rater_type = $2
		) s
		WHERE d.id = $1`
	_, err := tx.Exec(ctx, update, driverID, string(model.ActorTypePassenger), now)
	return err
}

// receiptDriver loads the driver of an assigned booking with the vehicle the booking was assigned with
// (bookings.vehicle_id), not the driver's current vehicle: a receipt must not change, nor show a later
// car, when the driver changes vehicle. Paid assignment (assignPaidBooking) always sets vehicle_id.
func receiptDriver(ctx context.Context, tx pgx.Tx, bookingID, driverID string) (*model.BookingDriver, error) {
	const query = `SELECT ` + bookingDriverColumns + `
		FROM bookings b
		JOIN drivers d ON d.id = b.driver_id
		JOIN vehicles v ON v.id = b.vehicle_id
		WHERE b.id = $1`
	var d model.BookingDriver
	if err := scanBookingDriver(tx.QueryRow(ctx, query, bookingID), bookingID, driverID, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// settledPayment returns the booking's payment if it was ever paid (paid, refunded or partially
// refunded: paid_at is set), or nil.
func settledPayment(ctx context.Context, tx pgx.Tx, bookingID string) (*model.Payment, error) {
	const query = `SELECT ` + paymentColumns + ` FROM payments WHERE booking_id = $1 AND paid_at IS NOT NULL`
	p, err := scanPayment(tx.QueryRow(ctx, query, bookingID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// refundsOf returns every refund of a payment, oldest first.
func refundsOf(ctx context.Context, tx pgx.Tx, paymentID string) ([]model.Refund, error) {
	const query = `SELECT ` + refundColumns + ` FROM refunds WHERE payment_id = $1 ORDER BY created_at, id`
	rows, err := tx.Query(ctx, query, paymentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Refund, error) {
		var f model.Refund
		err := row.Scan(&f.ID, &f.PaymentID, &f.Amount, &f.Reason, &f.GatewayRef, &f.Status, &f.CreatedAt, &f.UpdatedAt)
		return f, err
	})
}

func scanRating(row pgx.Row) (model.Rating, error) {
	var r model.Rating
	err := row.Scan(&r.ID, &r.BookingID, &r.RaterType, &r.Stars, &r.Comment, &r.CreatedAt)
	return r, err
}
