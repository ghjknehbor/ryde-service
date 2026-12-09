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
	// currentOfferQuery reads the driver's pending offer that is still inside its 60 s.
	// ride_offers_pending_driver_idx guarantees at most one pending offer per driver.
	currentOfferQuery = `SELECT ` + offerColumns + ` FROM ride_offers
		WHERE driver_id = $1 AND status = 'pending' AND expires_at > $2`

	// offerBookingQuery finds the booking of the driver's offer, so the booking can be locked before
	// the offer (lock order: booking, then offer, then driver). An offer never changes booking.
	offerBookingQuery = `SELECT booking_id FROM ride_offers WHERE id = $1 AND driver_id = $2`
	lockOfferQuery    = `SELECT ` + offerColumns + ` FROM ride_offers WHERE id = $1 FOR UPDATE`

	offerPassengerQuery = `SELECT full_name, rating_avg::float8 FROM passengers WHERE id = $1`
)

// RideOfferRepository answers ride offers for drivers: reads the pending offer and stores accepts
// and rejects. It shares BookingRepository's lock order: booking, then offer, then driver, then payment.
type RideOfferRepository struct {
	pool *pgxpool.Pool
}

// NewRideOfferRepository returns a repository that uses the given pool.
func NewRideOfferRepository(pool *pgxpool.Pool) *RideOfferRepository {
	return &RideOfferRepository{pool: pool}
}

// CurrentOffer returns the driver's pending offer that has not run out at now, with its booking
// and passenger; nil when there is none.
func (r *RideOfferRepository) CurrentOffer(ctx context.Context, driverID string, now time.Time) (*model.DriverOffer, error) {
	var current *model.DriverOffer
	err := pgx.BeginTxFunc(ctx, r.pool, readSnapshot, func(tx pgx.Tx) error {
		offer, err := scanOffer(tx.QueryRow(ctx, currentOfferQuery, driverID, now))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		booking, err := scanBooking(tx.QueryRow(ctx, bookingByIDQuery, offer.BookingID))
		if err != nil {
			return err
		}
		var passenger model.OfferPassenger
		if err := tx.QueryRow(ctx, offerPassengerQuery, booking.PassengerID).Scan(&passenger.FullName, &passenger.RatingAvg); err != nil {
			return err
		}
		current = &model.DriverOffer{Offer: offer, Booking: booking, Passenger: passenger}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("repository: current offer of driver %s: %w", driverID, err)
	}
	return current, nil
}

// AcceptOffer accepts the driver's pending offer in one transaction. The booking becomes
// driver_accepted with payment_due_by (model.PaymentDueAfterAccept) and the driver awaiting_payment.
// A booking that is already paid (a late payment being re-matched) is assigned at once: assigned,
// driver on_booking, no payment_due_by.
//
// It returns model.ErrOfferNotFound for an unknown offer or another driver's, and
// model.ErrOfferExpired, model.ErrOfferWithdrawn or model.ErrOfferAlreadyAnswered as decided by
// model.CheckOfferAnswerable, and model.ErrDriverSuspended for a suspended driver (nothing changes;
// the offer runs out as usual). Two of them are committed before they are returned: an offer past
// its 60 s is expired here as the offer worker would, and an offer of an unpaid booking past its own
// expiry is withdrawn with booking_expired; the driver is available again in both cases.
func (r *RideOfferRepository) AcceptOffer(ctx context.Context, reply model.OfferReply) (model.OfferAnswer, error) {
	return r.answer(ctx, reply, "accept", func(tx pgx.Tx, booking model.Booking, offer model.RideOffer) (model.OfferAnswer, error, error) {
		// Driver before payment, as in the lock order.
		if err := checkAcceptingDriver(ctx, tx, reply.DriverID); err != nil {
			return model.OfferAnswer{}, nil, err
		}
		paid, err := paidPayment(ctx, tx, booking.ID)
		if err != nil {
			return model.OfferAnswer{}, nil, err
		}
		if paid.ID == "" && booking.Expired(reply.Now) {
			return model.OfferAnswer{}, model.ErrOfferWithdrawn,
				withdrawPendingOffer(ctx, tx, booking.ID, withdrawBookingExpired, reply.Now)
		}
		answer, err := acceptOffer(ctx, tx, booking, offer, paid.ID != "", reply.Now)
		return answer, nil, err
	})
}

// RejectOffer rejects the driver's pending offer in one transaction, with the optional reason. The
// driver is available again and is never offered this booking again. A manual booking goes back to
// draft with match_last_result driver_rejected; an automatic booking stays offering without a
// pending offer, and the offer worker offers it to the next driver (StalledAutomaticBookings).
// It returns the errors of AcceptOffer but ErrDriverSuspended, with the same expiry committed
// before ErrOfferExpired.
func (r *RideOfferRepository) RejectOffer(ctx context.Context, reply model.OfferReply) (model.OfferAnswer, error) {
	return r.answer(ctx, reply, "reject", func(tx pgx.Tx, booking model.Booking, offer model.RideOffer) (model.OfferAnswer, error, error) {
		answer, err := rejectOffer(ctx, tx, booking, offer, reply)
		return answer, nil, err
	})
}

// offerAnswerer stores one kind of answer to an answerable offer whose booking and offer are
// locked. It returns the answer, or the reason the offer ended instead (committed, then returned),
// or a database error (rolled back).
type offerAnswerer func(tx pgx.Tx, booking model.Booking, offer model.RideOffer) (answer model.OfferAnswer, ended, err error)

// answer runs one answer in a transaction: lock the booking and the offer, end an offer that can no
// longer be answered (endIfUnanswerable), else store the answer with store.
func (r *RideOfferRepository) answer(ctx context.Context, reply model.OfferReply, action string, store offerAnswerer) (model.OfferAnswer, error) {
	var answer model.OfferAnswer
	var ended error // an offer ended in this transaction: committed, then returned
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		booking, offer, err := lockDriverOffer(ctx, tx, reply)
		if err != nil {
			return err
		}
		if ended, err = endIfUnanswerable(ctx, tx, booking, offer, reply.Now); ended != nil || err != nil {
			return err
		}
		answer, ended, err = store(tx, booking, offer)
		return err
	})
	if err := answerError(err, ended, action, reply.OfferID); err != nil {
		return model.OfferAnswer{}, err
	}
	return answer, nil
}

// lockDriverOffer locks the booking of the driver's offer, then the offer. An unknown offer or
// another driver's is model.ErrOfferNotFound.
func lockDriverOffer(ctx context.Context, tx pgx.Tx, reply model.OfferReply) (model.Booking, model.RideOffer, error) {
	var bookingID string
	err := tx.QueryRow(ctx, offerBookingQuery, reply.OfferID, reply.DriverID).Scan(&bookingID)
	if isNotFound(err) {
		return model.Booking{}, model.RideOffer{}, model.ErrOfferNotFound
	}
	if err != nil {
		return model.Booking{}, model.RideOffer{}, err
	}
	booking, err := lockBookingByID(ctx, tx, bookingID)
	if err != nil {
		return model.Booking{}, model.RideOffer{}, err
	}
	offer, err := scanOffer(tx.QueryRow(ctx, lockOfferQuery, reply.OfferID))
	return booking, offer, err
}

// checkAcceptingDriver locks the driver and refuses an accept by a suspended driver
// (model.ErrDriverSuspended; suspension is set in the database and does not end a pending offer,
// G-44). A driver with a pending offer is always offered; any other availability is broken data
// and refused, so a booking is never given to a driver whose availability would not follow.
func checkAcceptingDriver(ctx context.Context, tx pgx.Tx, driverID string) error {
	state, err := lockDriverState(ctx, tx, driverID)
	if err != nil {
		return err
	}
	if err := model.CheckDriverActive(state); err != nil {
		return err
	}
	if state.Availability != model.DriverAvailabilityOffered {
		return fmt.Errorf("driver %s is %s with a pending offer", driverID, state.Availability)
	}
	return nil
}

// endIfUnanswerable returns the reason the offer can no longer be answered, nil when it can. A
// pending offer past its 60 s is expired right here (expireOffer), so the answer and the stored
// state agree; the caller commits that before returning the reason.
func endIfUnanswerable(ctx context.Context, tx pgx.Tx, booking model.Booking, offer model.RideOffer, now time.Time) (reason, err error) {
	reason = model.CheckOfferAnswerable(offer, now)
	if reason == nil {
		return nil, nil
	}
	if !errors.Is(reason, model.ErrOfferExpired) || offer.Status != model.OfferStatusPending {
		return reason, nil
	}
	return reason, expireOffer(ctx, tx, offer.ID, offer.DriverID, booking.ID, booking.Status, booking.MatchMethod, now)
}

// acceptOffer stores an accept: offer accepted, booking driver_accepted for the driver, driver
// awaiting_payment. A paid booking then goes on to assigned (assignPaidBooking).
func acceptOffer(ctx context.Context, tx pgx.Tx, booking model.Booking, offer model.RideOffer, paid bool, now time.Time) (model.OfferAnswer, error) {
	if booking.Status != model.BookingStatusOffering {
		// A pending offer exists only while its booking is offering; anything else is broken data.
		return model.OfferAnswer{}, fmt.Errorf("booking %s is %s with a pending offer", booking.ID, booking.Status)
	}
	if err := answerOffer(ctx, tx, offer.ID, model.OfferStatusAccepted, nil, now); err != nil {
		return model.OfferAnswer{}, err
	}
	var dueBy *time.Time
	if !paid {
		due := model.PaymentDueAfterAccept(booking, now)
		dueBy = &due
	}
	const accept = `
		UPDATE bookings SET status = 'driver_accepted', driver_id = $2, driver_accepted_at = $3, payment_due_by = $4,
			match_last_result = NULL, updated_at = $3
		WHERE id = $1`
	if _, err := tx.Exec(ctx, accept, booking.ID, offer.DriverID, now, dueBy); err != nil {
		return model.OfferAnswer{}, err
	}
	if err := insertEvent(ctx, tx, booking.ID, &booking.Status, model.BookingStatusDriverAccepted,
		model.ActorTypeDriver, &offer.DriverID, now); err != nil {
		return model.OfferAnswer{}, err
	}
	const awaitPayment = `
		UPDATE drivers SET availability = 'awaiting_payment', availability_changed_at = $2, updated_at = $2
		WHERE id = $1 AND availability = 'offered'`
	if _, err := tx.Exec(ctx, awaitPayment, offer.DriverID, now); err != nil {
		return model.OfferAnswer{}, err
	}
	answer := model.OfferAnswer{OfferID: offer.ID, BookingID: booking.ID, Status: model.OfferStatusAccepted,
		DriverAvailability: model.DriverAvailabilityAwaitingPayment, PaymentDueBy: dueBy}
	if !paid {
		return answer, nil
	}
	booking.Status, booking.DriverID = model.BookingStatusDriverAccepted, &offer.DriverID
	answer.DriverAvailability = model.DriverAvailabilityOnBooking
	return answer, assignPaidBooking(ctx, tx, booking, now)
}

// rejectOffer stores a reject: offer rejected with the reason, driver available, and a manual
// booking back to draft with driver_rejected.
func rejectOffer(ctx context.Context, tx pgx.Tx, booking model.Booking, offer model.RideOffer, reply model.OfferReply) (model.OfferAnswer, error) {
	if err := answerOffer(ctx, tx, offer.ID, model.OfferStatusRejected, reply.Reason, reply.Now); err != nil {
		return model.OfferAnswer{}, err
	}
	if err := releaseDriver(ctx, tx, offer.DriverID, reply.Now, model.DriverAvailabilityOffered); err != nil {
		return model.OfferAnswer{}, err
	}
	answer := model.OfferAnswer{OfferID: offer.ID, BookingID: booking.ID, Status: model.OfferStatusRejected,
		DriverAvailability: model.DriverAvailabilityAvailable}
	manual := booking.MatchMethod != nil && *booking.MatchMethod == model.MatchMethodManual
	if booking.Status == model.BookingStatusOffering && manual {
		return answer, backToDraft(ctx, tx, booking.ID, booking.Status, model.MatchResultDriverRejected,
			model.ActorTypeDriver, &offer.DriverID, reply.Now)
	}
	// Automatic: updated_at puts the booking at the back of StalledAutomaticBookings' queue, like
	// OfferNextDriver does.
	_, err := tx.Exec(ctx, `UPDATE bookings SET updated_at = $2 WHERE id = $1`, booking.ID, reply.Now)
	return answer, err
}

// answerOffer records the driver's answer on the offer.
func answerOffer(ctx context.Context, tx pgx.Tx, offerID string, status model.OfferStatus, reason *string, now time.Time) error {
	const query = `UPDATE ride_offers SET status = $2, answered_at = $3, reject_reason = $4 WHERE id = $1`
	_, err := tx.Exec(ctx, query, offerID, string(status), now, reason)
	return err
}

// answerError turns the transaction's outcome into the error to return: the reason an offer ended
// (committed), a rule error unchanged, any other error wrapped.
func answerError(err, ended error, action, offerID string) error {
	switch {
	case err == nil:
		return ended
	case errors.Is(err, model.ErrOfferNotFound), errors.Is(err, model.ErrOfferExpired),
		errors.Is(err, model.ErrOfferWithdrawn), errors.Is(err, model.ErrOfferAlreadyAnswered),
		errors.Is(err, model.ErrDriverSuspended):
		return err
	}
	return fmt.Errorf("repository: %s offer %s: %w", action, offerID, err)
}
