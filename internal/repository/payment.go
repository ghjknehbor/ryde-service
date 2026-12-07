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

const paymentColumns = `id, booking_id, gateway, gateway_ref, method, amount, status, paid_at, created_at, updated_at`

// PaymentRepository stores payments, gateway notifications and refunds. Its transactions lock in the
// order of BookingRepository: booking, then offer, then driver, then payment, then refund.
type PaymentRepository struct {
	pool *pgxpool.Pool
}

// NewPaymentRepository returns a repository that uses the given pool.
func NewPaymentRepository(pool *pgxpool.Pool) *PaymentRepository {
	return &PaymentRepository{pool: pool}
}

// PreparePayment opens a new checkout attempt for the passenger's driver_accepted booking: the
// booking's one payment row is (re)set to pending with the next gateway order ID and the fare total.
// It returns model.ErrBookingNotFound, model.ErrAlreadyPaid, model.ErrDriverNotAccepted,
// model.ErrInvalidStatus for an ended or expired booking, and model.ErrReservationExpired when the
// 3 minutes to pay have passed: the driver is then released and the booking is back in draft with
// payment_timeout, committed, as the contract describes.
func (r *PaymentRepository) PreparePayment(ctx context.Context, req model.PaymentPrepare) (model.PaymentAttempt, error) {
	var attempt model.PaymentAttempt
	released := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		booking, err := lockBooking(ctx, tx, req.BookingID, req.PassengerID)
		if err != nil {
			return err
		}
		paid, err := paidPayment(ctx, tx, booking.ID)
		if err != nil {
			return err
		}
		if paid.ID != "" {
			return model.ErrAlreadyPaid
		}
		if err := model.CheckPayable(booking, req.Now); err != nil {
			if !errors.Is(err, model.ErrReservationExpired) {
				return err
			}
			released = true
			return releaseUnpaidReservation(ctx, tx, booking, req.Now)
		}
		payment, err := upsertPendingPayment(ctx, tx, booking, req)
		if err != nil {
			return err
		}
		attempt = model.PaymentAttempt{Payment: payment, DueBy: booking.PaymentDeadline()}
		return nil
	})
	switch {
	case errors.Is(err, model.ErrBookingNotFound), errors.Is(err, model.ErrAlreadyPaid),
		errors.Is(err, model.ErrDriverNotAccepted), errors.Is(err, model.ErrInvalidStatus):
		return model.PaymentAttempt{}, err
	case err != nil:
		return model.PaymentAttempt{}, fmt.Errorf("repository: prepare payment %s: %w", req.BookingID, err)
	case released:
		return model.PaymentAttempt{}, model.ErrReservationExpired
	}
	return attempt, nil
}

// ApplyPaymentEvent applies a signature-checked gateway notification once, in one transaction: the
// event is recorded first (a repeated event ID changes nothing), then a paid outcome marks the
// payment paid and moves the booking on (plan A6), and a failed or expired one closes a pending
// payment. Events that cannot be applied (unknown or superseded order, amount mismatch) are recorded
// and reported in the note; only database failures are errors.
func (r *PaymentRepository) ApplyPaymentEvent(ctx context.Context, ev model.PaymentEvent) (model.PaymentEventNote, error) {
	var note model.PaymentEventNote
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		eventID, fresh, err := recordWebhookEvent(ctx, tx, ev)
		if err != nil {
			return err
		}
		if !fresh {
			note = model.NoteDuplicate
			return nil
		}
		var paymentID *string
		note, paymentID, err = applyEvent(ctx, tx, ev)
		if err != nil {
			return err
		}
		const processed = `UPDATE payment_webhook_events SET payment_id = $2, processed_at = $3 WHERE id = $1`
		_, err = tx.Exec(ctx, processed, eventID, paymentID, ev.Now)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("repository: apply payment event %s: %w", ev.EventID, err)
	}
	return note, nil
}

// recordWebhookEvent stores the event and reports false when its ID was stored before.
func recordWebhookEvent(ctx context.Context, tx pgx.Tx, ev model.PaymentEvent) (string, bool, error) {
	const insert = `
		INSERT INTO payment_webhook_events (gateway, event_id, payload_hash, signature_ok, received_at)
		VALUES ($1, $2, $3, TRUE, $4)
		ON CONFLICT (gateway, event_id) DO NOTHING
		RETURNING id`
	var id string
	err := tx.QueryRow(ctx, insert, string(ev.Gateway), ev.EventID, ev.PayloadHash, ev.Now).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

// applyEvent locks the booking, then its payment, and applies the event's outcome. It returns the
// payment the event belongs to, nil when there is none.
func applyEvent(ctx context.Context, tx pgx.Tx, ev model.PaymentEvent) (model.PaymentEventNote, *string, error) {
	if ev.BookingID == "" {
		return model.NoteUnknownOrder, nil, nil
	}
	booking, err := lockBookingByID(ctx, tx, ev.BookingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.NoteUnknownOrder, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	payment, err := lockPayment(ctx, tx, booking.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.NoteUnknownOrder, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	paymentID := &payment.ID
	if payment.GatewayRef == nil || *payment.GatewayRef != ev.OrderID {
		if ev.Outcome == model.PaymentOutcomePaid {
			return model.NoteStaleOrderPaid, paymentID, nil
		}
		return model.NoteStaleOrder, paymentID, nil
	}

	switch ev.Outcome {
	case model.PaymentOutcomePaid:
		note, err := applyPaid(ctx, tx, booking, payment, ev)
		return note, paymentID, err
	case model.PaymentOutcomeFailed, model.PaymentOutcomeExpired:
		note, err := closePendingPayment(ctx, tx, payment, ev)
		return note, paymentID, err
	}
	return model.NoteNoChange, paymentID, nil
}

// closePendingPayment marks a pending payment failed or expired. The booking does not change: the
// passenger may open another checkout while the driver still waits.
func closePendingPayment(ctx context.Context, tx pgx.Tx, payment model.Payment, ev model.PaymentEvent) (model.PaymentEventNote, error) {
	if payment.Status != model.PaymentStatusPending {
		return model.NoteNoChange, nil
	}
	status := model.PaymentStatusFailed
	if ev.Outcome == model.PaymentOutcomeExpired {
		status = model.PaymentStatusExpired
	}
	const query = `UPDATE payments SET status = $2, updated_at = $3 WHERE id = $1`
	if _, err := tx.Exec(ctx, query, payment.ID, string(status), ev.Now); err != nil {
		return "", err
	}
	return model.NotePaymentClosed, nil
}

// applyPaid records the money and moves the booking on (plan A6). Money that arrived is never
// ignored: a payment marked failed or expired before is still marked paid.
func applyPaid(ctx context.Context, tx pgx.Tx, booking model.Booking, payment model.Payment, ev model.PaymentEvent) (model.PaymentEventNote, error) {
	switch {
	case payment.Status == model.PaymentStatusPaid || payment.Status == model.PaymentStatusRefunded ||
		payment.Status == model.PaymentStatusPartiallyRefunded:
		return model.NoteAlreadyPaid, nil
	case !ev.AmountOK || ev.Amount != payment.Amount:
		return model.NoteAmountMismatch, nil
	}
	const markPaid = `UPDATE payments SET status = 'paid', method = $2, paid_at = $3, updated_at = $3 WHERE id = $1`
	if _, err := tx.Exec(ctx, markPaid, payment.ID, ev.Method, ev.Now); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE bookings SET paid_at = $2, updated_at = $2 WHERE id = $1`, booking.ID, ev.Now); err != nil {
		return "", err
	}

	if booking.Expired(ev.Now) {
		// Past its 15 minutes the booking counts as ended even while no job has marked it
		// expired yet (README G-9), as in CheckPayable and draftOf: no assignment, no re-match.
		return model.NoteRefundedClosed, insertRefund(ctx, tx, payment.ID, payment.Amount, model.RefundReasonBookingClosed, ev.Now)
	}
	switch booking.Status {
	case model.BookingStatusDriverAccepted:
		return model.NoteAssigned, assignPaidBooking(ctx, tx, booking, ev.Now)
	case model.BookingStatusDraft:
		return rematchLatePayment(ctx, tx, booking, payment, ev.Now)
	case model.BookingStatusOffering:
		return model.NotePaidWhileOffering, nil
	}
	return model.NoteRefundedClosed, insertRefund(ctx, tx, payment.ID, payment.Amount, model.RefundReasonBookingClosed, ev.Now)
}

// assignPaidBooking assigns a paid driver_accepted booking: the booking keeps the driver's vehicle,
// and the driver moves from awaiting_payment to on_booking.
func assignPaidBooking(ctx context.Context, tx pgx.Tx, booking model.Booking, now time.Time) error {
	const assign = `
		UPDATE bookings SET status = 'assigned', assigned_at = $2, updated_at = $2,
			vehicle_id = (SELECT v.id FROM vehicles v WHERE v.driver_id = bookings.driver_id)
		WHERE id = $1`
	if _, err := tx.Exec(ctx, assign, booking.ID, now); err != nil {
		return err
	}
	const onBooking = `
		UPDATE drivers SET availability = 'on_booking', availability_changed_at = $2, updated_at = $2
		WHERE id = $1 AND availability = 'awaiting_payment'`
	if _, err := tx.Exec(ctx, onBooking, booking.DriverID, now); err != nil {
		return err
	}
	return insertEvent(ctx, tx, booking.ID, &booking.Status, model.BookingStatusAssigned, model.ActorTypeSystem, nil, now)
}

// rematchLatePayment handles money that arrived after the driver was released (the booking is draft
// again): the booking goes to automatic offering without a pending offer, which is exactly what the
// offer worker picks up next (StalledAutomaticBookings, then OfferNextDriver, which ends it as
// no_driver with a full refund when nobody accepts). When the passenger has another active booking
// meanwhile, matching is not possible: no_driver and a full refund right away.
func rematchLatePayment(ctx context.Context, tx pgx.Tx, booking model.Booking, payment model.Payment, now time.Time) (model.PaymentEventNote, error) {
	err := ensureNoOtherActiveBooking(ctx, tx, booking.PassengerID, booking.ID)
	if errors.Is(err, model.ErrActiveBookingExists) {
		automatic := model.MatchMethodAutomatic
		if err := markNoDriver(ctx, tx, booking.ID, booking.Status, &automatic, model.ActorTypeSystem, nil, now); err != nil {
			return "", err
		}
		return model.NoteNoDriverRefunded, insertRefund(ctx, tx, payment.ID, payment.Amount, model.RefundReasonNoDriver, now)
	}
	if err != nil {
		return "", err
	}
	const offering = `
		UPDATE bookings SET status = 'offering', match_method = 'automatic', match_last_result = NULL, updated_at = $2
		WHERE id = $1`
	if _, err := tx.Exec(ctx, offering, booking.ID, now); err != nil {
		return "", err
	}
	return model.NoteRematching, insertEvent(ctx, tx, booking.ID, &booking.Status, model.BookingStatusOffering,
		model.ActorTypeSystem, nil, now)
}

// releaseUnpaidReservation ends a driver_accepted booking whose 3 minutes to pay have passed: the
// driver goes back to available and the booking back to draft with payment_timeout.
func releaseUnpaidReservation(ctx context.Context, tx pgx.Tx, booking model.Booking, now time.Time) error {
	if booking.DriverID != nil {
		if err := releaseDriver(ctx, tx, *booking.DriverID, now, model.DriverAvailabilityAwaitingPayment); err != nil {
			return err
		}
	}
	const backToDraft = `
		UPDATE bookings SET status = 'draft', match_last_result = 'payment_timeout', driver_id = NULL,
			vehicle_id = NULL, driver_accepted_at = NULL, payment_due_by = NULL, updated_at = $2
		WHERE id = $1`
	if _, err := tx.Exec(ctx, backToDraft, booking.ID, now); err != nil {
		return err
	}
	return insertEvent(ctx, tx, booking.ID, &booking.Status, model.BookingStatusDraft, model.ActorTypeSystem, nil, now)
}

// upsertPendingPayment sets the booking's payment row to a new pending attempt, creating it the first
// time. The previous attempt's order ID is overwritten (plan D7: one row per booking).
func upsertPendingPayment(ctx context.Context, tx pgx.Tx, booking model.Booking, req model.PaymentPrepare) (model.Payment, error) {
	current, err := lockPayment(ctx, tx, booking.ID)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return model.Payment{}, err
	}
	orderID, err := model.NextOrderID(booking.ID, current.GatewayRef)
	if err != nil {
		return model.Payment{}, err
	}

	const update = `
		UPDATE payments SET gateway = $2, gateway_ref = $3, amount = $4, status = 'pending', method = NULL,
			paid_at = NULL, updated_at = $5
		WHERE booking_id = $1
		RETURNING ` + paymentColumns
	const insert = `
		INSERT INTO payments (booking_id, gateway, gateway_ref, amount, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'pending', $5, $5)
		RETURNING ` + paymentColumns
	query := insert
	if exists {
		query = update
	}
	return scanPayment(tx.QueryRow(ctx, query, booking.ID, string(req.Gateway), orderID, booking.FareTotal, req.Now))
}

// paidPayment locks and returns the booking's payment when it is paid. Without a paid payment it
// returns a zero Payment (Amount 0), so callers can treat "nothing paid" like any amount.
func paidPayment(ctx context.Context, tx pgx.Tx, bookingID string) (model.Payment, error) {
	p, err := lockPayment(ctx, tx, bookingID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && p.Status != model.PaymentStatusPaid) {
		return model.Payment{}, nil
	}
	return p, err
}

// lockPayment locks and returns the booking's one payment row (plan D7), whatever its status.
// No payment yet is pgx.ErrNoRows.
func lockPayment(ctx context.Context, tx pgx.Tx, bookingID string) (model.Payment, error) {
	const query = `SELECT ` + paymentColumns + ` FROM payments WHERE booking_id = $1 FOR UPDATE`
	return scanPayment(tx.QueryRow(ctx, query, bookingID))
}

// PendingRefunds returns up to limit pending refunds, oldest first, with the order ID of their
// payment. It takes no lock: the gateway call must not run inside a transaction, so two instances can
// pick the same refund. The refund ID is the gateway's refund_key, which makes the second call a
// no-op, and RecordRefundResult records only the first result.
func (r *PaymentRepository) PendingRefunds(ctx context.Context, limit int) ([]model.RefundJob, error) {
	const query = `
		SELECT r.id, p.gateway_ref, r.amount, r.reason
		FROM refunds r
		JOIN payments p ON p.id = r.payment_id
		WHERE r.status = 'pending' AND p.gateway_ref IS NOT NULL
		ORDER BY r.created_at
		LIMIT $1`
	rows, err := r.pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("repository: pending refunds: %w", err)
	}
	jobs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.RefundJob, error) {
		var j model.RefundJob
		err := row.Scan(&j.RefundID, &j.OrderID, &j.Amount, &j.Reason)
		return j, err
	})
	if err != nil {
		return nil, fmt.Errorf("repository: pending refunds: %w", err)
	}
	return jobs, nil
}

// RecordRefundResult records the gateway's answer to a pending refund: succeeded, or failed for
// good. A refund that is no longer pending is left alone. On success the payment becomes refunded,
// or partially_refunded while its succeeded refunds add up to less than the amount paid.
// Lock order: payment, then refund.
func (r *PaymentRepository) RecordRefundResult(ctx context.Context, refundID string, succeeded bool, now time.Time) error {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		const lockPayment = `
			SELECT p.id FROM payments p JOIN refunds r ON r.payment_id = p.id WHERE r.id = $1
			FOR UPDATE OF p`
		var paymentID string
		if err := tx.QueryRow(ctx, lockPayment, refundID).Scan(&paymentID); err != nil {
			return err
		}
		status := model.RefundStatusFailed
		if succeeded {
			status = model.RefundStatusSucceeded
		}
		const update = `UPDATE refunds SET status = $2, updated_at = $3 WHERE id = $1 AND status = 'pending'`
		tag, err := tx.Exec(ctx, update, refundID, string(status), now)
		if err != nil || tag.RowsAffected() == 0 || !succeeded {
			return err
		}
		const settle = `
			UPDATE payments p SET updated_at = $2, status = CASE
				WHEN (SELECT COALESCE(SUM(r.amount), 0) FROM refunds r WHERE r.payment_id = p.id AND r.status = 'succeeded') >= p.amount
				THEN 'refunded'::payment_status ELSE 'partially_refunded'::payment_status END
			WHERE p.id = $1`
		_, err = tx.Exec(ctx, settle, paymentID, now)
		return err
	})
	if err != nil {
		return fmt.Errorf("repository: record refund %s: %w", refundID, err)
	}
	return nil
}

// refundPaidInFull records a full pending refund when the booking's payment is paid, and does nothing
// when nothing was paid. For a paid booking that ends without a ride (plan A7).
func refundPaidInFull(ctx context.Context, tx pgx.Tx, bookingID, reason string, now time.Time) error {
	payment, err := paidPayment(ctx, tx, bookingID)
	if err != nil || payment.ID == "" {
		return err
	}
	return insertRefund(ctx, tx, payment.ID, payment.Amount, reason, now)
}

// insertRefund records a pending refund of amount for the refund worker to send to the gateway.
func insertRefund(ctx context.Context, tx pgx.Tx, paymentID string, amount int64, reason string, now time.Time) error {
	const query = `
		INSERT INTO refunds (payment_id, amount, reason, status, created_at, updated_at)
		VALUES ($1, $2, $3, 'pending', $4, $4)`
	_, err := tx.Exec(ctx, query, paymentID, amount, reason, now)
	return err
}

func scanPayment(row pgx.Row) (model.Payment, error) {
	var p model.Payment
	err := row.Scan(&p.ID, &p.BookingID, &p.Gateway, &p.GatewayRef, &p.Method, &p.Amount, &p.Status, &p.PaidAt,
		&p.CreatedAt, &p.UpdatedAt)
	return p, err
}
