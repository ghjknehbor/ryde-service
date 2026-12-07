//go:build integration

// Integration tests for PaymentRepository.ApplyPaymentEvent and the refund of a paid booking that the
// offer worker ends as no_driver (see repository_test.go for how to run them).
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/service"
)

type refundRow struct {
	Amount int64
	Reason string
}

// paymentFixture is a driver_accepted booking with an open checkout.
type paymentFixture struct {
	pool     *pgxpool.Pool
	bookings *repository.BookingRepository
	payments *repository.PaymentRepository
	booking  model.Booking
	driverID string
	attempt  model.PaymentAttempt
	now      time.Time
}

func newPaymentFixture(t *testing.T) paymentFixture {
	t.Helper()
	f := paymentFixture{pool: newPool(t), now: time.Now()}
	f.bookings = repository.NewBookingRepository(f.pool)
	f.payments = repository.NewPaymentRepository(f.pool)
	pickup := isolatedPickup()
	f.driverID = placeDriver(t, f.pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, f.now)
	f.booking = newDraft(t, f.pool, f.bookings, pickup, 2)
	acceptByDriver(t, f.pool, f.booking, f.driverID, f.now)
	var err error
	if f.attempt, err = f.payments.PreparePayment(context.Background(), prepareRequest(f.booking, f.now)); err != nil {
		t.Fatalf("PreparePayment: %v", err)
	}
	return f
}

func (f paymentFixture) orderID() string { return *f.attempt.Payment.GatewayRef }

// event returns a Midtrans-like event of the fixture's current order.
func (f paymentFixture) event(txID string, outcome model.PaymentOutcome, amount int64) model.PaymentEvent {
	method := "gopay"
	return model.PaymentEvent{Gateway: model.PaymentGatewayMidtrans, EventID: txID + ":" + string(outcome),
		OrderID: f.orderID(), BookingID: f.booking.ID, Outcome: outcome, Amount: amount, AmountOK: true,
		Method: &method, PayloadHash: "hash", Now: f.now}
}

func (f paymentFixture) apply(t *testing.T, ev model.PaymentEvent) model.PaymentEventNote {
	t.Helper()
	note, err := f.payments.ApplyPaymentEvent(context.Background(), ev)
	if err != nil {
		t.Fatalf("ApplyPaymentEvent: %v", err)
	}
	return note
}

func paymentStatusOf(t *testing.T, pool *pgxpool.Pool, bookingID string) model.PaymentStatus {
	t.Helper()
	var s model.PaymentStatus
	if err := pool.QueryRow(context.Background(), `SELECT status FROM payments WHERE booking_id = $1`, bookingID).Scan(&s); err != nil {
		t.Fatalf("read payment: %v", err)
	}
	return s
}

func refundsOf(t *testing.T, pool *pgxpool.Pool, bookingID string) []refundRow {
	t.Helper()
	const query = `
		SELECT r.amount, r.reason FROM refunds r JOIN payments p ON p.id = r.payment_id
		WHERE p.booking_id = $1 ORDER BY r.created_at`
	rows, err := pool.Query(context.Background(), query, bookingID)
	if err != nil {
		t.Fatalf("read refunds: %v", err)
	}
	defer rows.Close()
	var refunds []refundRow
	for rows.Next() {
		var r refundRow
		if err := rows.Scan(&r.Amount, &r.Reason); err != nil {
			t.Fatalf("scan refund: %v", err)
		}
		refunds = append(refunds, r)
	}
	return refunds
}

func TestApplyPaymentEvent_PaidAssignsTheBooking(t *testing.T) {
	f := newPaymentFixture(t)
	paid := f.event("tx-assign", model.PaymentOutcomePaid, f.booking.FareTotal)

	note := f.apply(t, paid)

	if note != model.NoteAssigned {
		t.Fatalf("note = %q, want %q", note, model.NoteAssigned)
	}
	got := reload(t, f.bookings, f.booking)
	if got.Status != model.BookingStatusAssigned || got.AssignedAt == nil || got.PaidAt == nil || got.VehicleID == nil {
		t.Errorf("booking = %s, assigned_at %v, paid_at %v, vehicle %v; want assigned with all three set",
			got.Status, got.AssignedAt, got.PaidAt, got.VehicleID)
	}
	if a := driverAvailability(t, f.pool, f.driverID); a != model.DriverAvailabilityOnBooking {
		t.Errorf("driver availability = %s, want on_booking", a)
	}
	if s := paymentStatusOf(t, f.pool, f.booking.ID); s != model.PaymentStatusPaid {
		t.Errorf("payment status = %s, want paid", s)
	}
	if s := lastEventStatus(t, f.pool, f.booking.ID); s != model.BookingStatusAssigned {
		t.Errorf("last booking event = %s, want assigned", s)
	}

	if note := f.apply(t, paid); note != model.NoteDuplicate {
		t.Errorf("same event again: note = %q, want %q", note, model.NoteDuplicate)
	}
	if note := f.apply(t, f.event("tx-assign-capture", model.PaymentOutcomePaid, f.booking.FareTotal)); note != model.NoteAlreadyPaid {
		t.Errorf("second paid event: note = %q, want %q", note, model.NoteAlreadyPaid)
	}
}

func TestApplyPaymentEvent_NotApplied(t *testing.T) {
	t.Run("amount differs", func(t *testing.T) {
		f := newPaymentFixture(t)

		note := f.apply(t, f.event("tx-amount", model.PaymentOutcomePaid, f.booking.FareTotal-1))

		if note != model.NoteAmountMismatch || paymentStatusOf(t, f.pool, f.booking.ID) != model.PaymentStatusPending {
			t.Errorf("note = %q, payment %s; want %q and still pending", note, paymentStatusOf(t, f.pool, f.booking.ID), model.NoteAmountMismatch)
		}
	})
	t.Run("superseded checkout paid", func(t *testing.T) {
		f := newPaymentFixture(t)
		stale := f.event("tx-stale", model.PaymentOutcomePaid, f.booking.FareTotal)
		if _, err := f.payments.PreparePayment(context.Background(), prepareRequest(f.booking, f.now)); err != nil {
			t.Fatalf("second PreparePayment: %v", err)
		}

		note := f.apply(t, stale)

		if note != model.NoteStaleOrderPaid || reload(t, f.bookings, f.booking).Status != model.BookingStatusDriverAccepted {
			t.Errorf("note = %q; want %q and the booking unchanged", note, model.NoteStaleOrderPaid)
		}
	})
	t.Run("unknown booking", func(t *testing.T) {
		f := newPaymentFixture(t)
		ev := f.event("tx-unknown", model.PaymentOutcomePaid, f.booking.FareTotal)
		ev.BookingID = uuid.NewString()
		ev.OrderID = ev.BookingID + "-1"

		if note := f.apply(t, ev); note != model.NoteUnknownOrder {
			t.Errorf("note = %q, want %q", note, model.NoteUnknownOrder)
		}
	})
	t.Run("checkout expired", func(t *testing.T) {
		f := newPaymentFixture(t)

		note := f.apply(t, f.event("tx-expire", model.PaymentOutcomeExpired, f.booking.FareTotal))

		if note != model.NotePaymentClosed || paymentStatusOf(t, f.pool, f.booking.ID) != model.PaymentStatusExpired {
			t.Errorf("note = %q, payment %s; want %q and expired", note, paymentStatusOf(t, f.pool, f.booking.ID), model.NotePaymentClosed)
		}
		if got := reload(t, f.bookings, f.booking); got.Status != model.BookingStatusDriverAccepted {
			t.Errorf("booking = %s, want driver_accepted (unchanged)", got.Status)
		}
	})
}

// releaseByTimeout lets the 3 minutes to pay pass: the driver is released and the booking is draft.
func (f paymentFixture) releaseByTimeout(t *testing.T) {
	t.Helper()
	if _, err := f.payments.PreparePayment(context.Background(), prepareRequest(f.booking, f.now.Add(4*time.Minute))); !errors.Is(err, model.ErrReservationExpired) {
		t.Fatalf("PreparePayment after 4 minutes error = %v, want ErrReservationExpired", err)
	}
}

func TestApplyPaymentEvent_LatePaymentRematchesThenRefundsWhenNobodyAccepts(t *testing.T) {
	f := newPaymentFixture(t)
	f.releaseByTimeout(t)
	if _, err := f.pool.Exec(context.Background(), `UPDATE drivers SET availability = 'offline' WHERE id = $1`, f.driverID); err != nil {
		t.Fatalf("take driver offline: %v", err)
	}

	note := f.apply(t, f.event("tx-late", model.PaymentOutcomePaid, f.booking.FareTotal))

	if note != model.NoteRematching {
		t.Fatalf("note = %q, want %q", note, model.NoteRematching)
	}
	got := reload(t, f.bookings, f.booking)
	if got.Status != model.BookingStatusOffering || got.MatchMethod == nil || *got.MatchMethod != model.MatchMethodAutomatic ||
		got.PaidAt == nil {
		t.Fatalf("booking = %s / %v / paid %v; want offering, automatic, paid", got.Status, got.MatchMethod, got.PaidAt)
	}
	if !containsBooking(t, f.bookings, f.booking.ID) {
		t.Fatal("StalledAutomaticBookings does not list the paid booking: the offer worker would not pick it up")
	}

	_, err := f.bookings.OfferNextDriver(context.Background(), service.DriverSearchFor(got, f.now), f.now, f.now.Add(service.OfferTTL))

	if !errors.Is(err, model.ErrNoDriverAvailable) {
		t.Fatalf("OfferNextDriver error = %v, want ErrNoDriverAvailable", err)
	}
	if s := reload(t, f.bookings, f.booking).Status; s != model.BookingStatusNoDriver {
		t.Errorf("booking = %s, want no_driver", s)
	}
	want := []refundRow{{Amount: f.booking.FareTotal, Reason: model.RefundReasonNoDriver}}
	if got := refundsOf(t, f.pool, f.booking.ID); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("refunds = %v, want %v (full refund, plan A7)", got, want)
	}
}

func TestApplyPaymentEvent_LatePaymentWithAnotherActiveBooking(t *testing.T) {
	f := newPaymentFixture(t)
	f.releaseByTimeout(t)
	other := newDraftFor(t, f.bookings, f.booking.PassengerID, isolatedPickup(), 1)
	if _, err := f.pool.Exec(context.Background(), `UPDATE bookings SET status = 'offering', match_method = 'automatic' WHERE id = $1`, other.ID); err != nil {
		t.Fatalf("activate other booking: %v", err)
	}

	note := f.apply(t, f.event("tx-late-busy", model.PaymentOutcomePaid, f.booking.FareTotal))

	if note != model.NoteNoDriverRefunded || reload(t, f.bookings, f.booking).Status != model.BookingStatusNoDriver {
		t.Errorf("note = %q; want %q and the booking no_driver", note, model.NoteNoDriverRefunded)
	}
	want := []refundRow{{Amount: f.booking.FareTotal, Reason: model.RefundReasonNoDriver}}
	if got := refundsOf(t, f.pool, f.booking.ID); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("refunds = %v, want %v", got, want)
	}
}

// TestApplyPaymentEvent_PaidAfterTheBookingExpiredIsRefunded covers review finding I3: past its
// 15 minutes a booking counts as ended even while no expiry job has marked it (README G-9).
func TestApplyPaymentEvent_PaidAfterTheBookingExpiredIsRefunded(t *testing.T) {
	f := newPaymentFixture(t)
	if _, err := f.pool.Exec(context.Background(), `UPDATE bookings SET expires_at = $2 WHERE id = $1`,
		f.booking.ID, f.now.Add(-time.Second)); err != nil {
		t.Fatalf("expire booking: %v", err)
	}

	note := f.apply(t, f.event("tx-expired", model.PaymentOutcomePaid, f.booking.FareTotal))

	if note != model.NoteRefundedClosed || reload(t, f.bookings, f.booking).Status == model.BookingStatusAssigned {
		t.Errorf("note = %q; want %q and the booking not assigned", note, model.NoteRefundedClosed)
	}
	want := []refundRow{{Amount: f.booking.FareTotal, Reason: model.RefundReasonBookingClosed}}
	if got := refundsOf(t, f.pool, f.booking.ID); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("refunds = %v, want %v", got, want)
	}
}

func TestApplyPaymentEvent_PaidAfterCancelIsRefunded(t *testing.T) {
	f := newPaymentFixture(t)
	if _, err := f.bookings.Cancel(context.Background(), cancelRequest(f.booking, f.now)); err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	note := f.apply(t, f.event("tx-after-cancel", model.PaymentOutcomePaid, f.booking.FareTotal))

	if note != model.NoteRefundedClosed || reload(t, f.bookings, f.booking).Status != model.BookingStatusCancelled {
		t.Errorf("note = %q; want %q and the booking still cancelled", note, model.NoteRefundedClosed)
	}
	want := []refundRow{{Amount: f.booking.FareTotal, Reason: model.RefundReasonBookingClosed}}
	if got := refundsOf(t, f.pool, f.booking.ID); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("refunds = %v, want %v", got, want)
	}
}
