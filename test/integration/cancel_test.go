//go:build integration

// Integration tests for BookingRepository.Cancel (see repository_test.go for how to run them).
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
)

// assignPaid puts a booking into assigned with driverID at assignedAt, the driver on_booking and a
// paid Midtrans payment of the fare total, as payment and assignment will once driver accept exists.
// It returns the payment ID.
func assignPaid(t *testing.T, pool *pgxpool.Pool, b model.Booking, driverID string, assignedAt time.Time) string {
	t.Helper()
	ctx := context.Background()
	const assign = `
		UPDATE bookings SET status = 'assigned', driver_id = $2, driver_accepted_at = $3, paid_at = $3,
			assigned_at = $3, match_method = 'manual',
			vehicle_id = (SELECT v.id FROM vehicles v WHERE v.driver_id = $2)
		WHERE id = $1`
	if _, err := pool.Exec(ctx, assign, b.ID, driverID, assignedAt); err != nil {
		t.Fatalf("assign booking: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE drivers SET availability = 'on_booking' WHERE id = $1`, driverID); err != nil {
		t.Fatalf("driver on booking: %v", err)
	}
	const pay = `
		INSERT INTO payments (booking_id, gateway, gateway_ref, method, amount, status, paid_at)
		VALUES ($1, 'midtrans', $2, 'gopay', $3, 'paid', $4)
		RETURNING id`
	var paymentID string
	if err := pool.QueryRow(ctx, pay, b.ID, fmt.Sprintf("%s-1", b.ID), b.FareTotal, assignedAt).Scan(&paymentID); err != nil {
		t.Fatalf("insert payment: %v", err)
	}
	return paymentID
}

func cancelFeeOfBooking(t *testing.T, pool *pgxpool.Pool, b model.Booking) int64 {
	t.Helper()
	var fee int64
	if err := pool.QueryRow(context.Background(), `SELECT cancel_fee FROM fare_settings WHERE id = $1`, b.FareSettingID).Scan(&fee); err != nil {
		t.Fatalf("read cancel fee: %v", err)
	}
	return fee
}

// pendingRefunds returns the amounts of the payment's pending refunds.
func pendingRefunds(t *testing.T, pool *pgxpool.Pool, paymentID string) []int64 {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT amount FROM refunds WHERE payment_id = $1 AND status = 'pending' ORDER BY created_at`, paymentID)
	if err != nil {
		t.Fatalf("read refunds: %v", err)
	}
	defer rows.Close()
	var amounts []int64
	for rows.Next() {
		var a int64
		if err := rows.Scan(&a); err != nil {
			t.Fatalf("scan refund: %v", err)
		}
		amounts = append(amounts, a)
	}
	return amounts
}

func cancelRequest(b model.Booking, now time.Time) model.CancelRequest {
	return model.CancelRequest{BookingID: b.ID, PassengerID: b.PassengerID, Reason: model.CancelReasonPassengerChangedMind, Now: now}
}

func TestBookingRepository_CancelWhileOffering(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	pickup := isolatedPickup()
	now := time.Now()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	draft := newDraft(t, pool, repo, pickup, 2)
	if _, err := repo.StartMatch(ctx, matchStart(draft, model.MatchMethodManual, &driverID, now)); err != nil {
		t.Fatalf("StartMatch: %v", err)
	}

	got, err := repo.Cancel(ctx, model.CancelRequest{BookingID: draft.ID, PassengerID: draft.PassengerID,
		Reason: model.CancelReasonUnsafeSituation, Now: now})

	want := model.CancelResult{BookingID: draft.ID, Status: model.BookingStatusCancelled}
	if err != nil || got != want {
		t.Fatalf("Cancel = %+v, %v; want %+v", got, err, want)
	}
	if b := reload(t, repo, draft); b.Status != model.BookingStatusCancelled || b.CancelledAt == nil {
		t.Errorf("booking = %s, cancelled_at %v; want cancelled with a time", b.Status, b.CancelledAt)
	}
	var offerStatus, withdrawReason string
	if err := pool.QueryRow(ctx, `SELECT status, withdraw_reason FROM ride_offers WHERE booking_id = $1`, draft.ID).
		Scan(&offerStatus, &withdrawReason); err != nil || offerStatus != "withdrawn" || withdrawReason != "passenger_cancelled" {
		t.Errorf("offer = %s / %s, %v; want withdrawn / passenger_cancelled", offerStatus, withdrawReason, err)
	}
	if a := driverAvailability(t, pool, driverID); a != model.DriverAvailabilityAvailable {
		t.Errorf("driver availability = %s, want available", a)
	}
	var reason string
	var fee int64
	if err := pool.QueryRow(ctx, `SELECT reason, fee_amount FROM cancellations WHERE booking_id = $1`, draft.ID).
		Scan(&reason, &fee); err != nil || reason != "unsafe_situation" || fee != 0 {
		t.Errorf("cancellation = %s / %d, %v; want unsafe_situation / 0", reason, fee, err)
	}
	if n := eventCount(t, pool, draft.ID); n != 3 {
		t.Errorf("booking_events = %d, want 3 (draft, offering, cancelled)", n)
	}
}

func TestBookingRepository_CancelPaidBooking(t *testing.T) {
	tests := []struct {
		name          string
		sinceAssigned time.Duration
		charged       bool
	}{
		{name: "inside the free window", sinceAssigned: time.Minute, charged: false},
		{name: "after the free window", sinceAssigned: model.CancelFreeWindow + time.Second, charged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := newPool(t)
			repo := repository.NewBookingRepository(pool)
			now := time.Now()
			pickup := isolatedPickup()
			driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
			draft := newDraft(t, pool, repo, pickup, 2)
			paymentID := assignPaid(t, pool, draft, driverID, now.Add(-tt.sinceAssigned))
			var wantFee int64
			if tt.charged {
				wantFee = cancelFeeOfBooking(t, pool, draft)
			}

			got, err := repo.Cancel(context.Background(), cancelRequest(draft, now))

			want := model.CancelResult{BookingID: draft.ID, Status: model.BookingStatusCancelled, Fee: wantFee,
				Refund: draft.FareTotal - wantFee}
			if err != nil || got != want {
				t.Fatalf("Cancel = %+v, %v; want %+v", got, err, want)
			}
			if refunds := pendingRefunds(t, pool, paymentID); len(refunds) != 1 || refunds[0] != want.Refund {
				t.Errorf("pending refunds = %v, want [%d]", refunds, want.Refund)
			}
			if fee := cancellationFee(t, pool, draft.ID); fee != want.Fee {
				t.Errorf("cancellations.fee_amount = %d, want %d", fee, want.Fee)
			}
			if a := driverAvailability(t, pool, driverID); a != model.DriverAvailabilityAvailable {
				t.Errorf("driver availability = %s, want available", a)
			}
			if s := lastEventStatus(t, pool, draft.ID); s != model.BookingStatusCancelled {
				t.Errorf("last booking event = %s, want cancelled", s)
			}
		})
	}
}

func TestBookingRepository_CancelAfterDriverAccepted(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	now := time.Now()
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	draft := newDraft(t, pool, repo, pickup, 2)
	acceptByDriver(t, pool, draft, driverID, now)

	got, err := repo.Cancel(ctx, cancelRequest(draft, now))

	want := model.CancelResult{BookingID: draft.ID, Status: model.BookingStatusCancelled}
	if err != nil || got != want {
		t.Fatalf("Cancel = %+v, %v; want %+v (nothing paid, nothing charged)", got, err, want)
	}
	if a := driverAvailability(t, pool, driverID); a != model.DriverAvailabilityAvailable {
		t.Errorf("driver availability = %s, want available (released from awaiting_payment)", a)
	}
	if fee := cancellationFee(t, pool, draft.ID); fee != 0 {
		t.Errorf("cancellations.fee_amount = %d, want 0", fee)
	}
}

// acceptByDriver puts a booking into driver_accepted with driverID awaiting payment, as driver
// accept will once it exists.
func acceptByDriver(t *testing.T, pool *pgxpool.Pool, b model.Booking, driverID string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	const accept = `
		UPDATE bookings SET status = 'driver_accepted', driver_id = $2, driver_accepted_at = $3,
			payment_due_by = $4, match_method = 'manual'
		WHERE id = $1`
	if _, err := pool.Exec(ctx, accept, b.ID, driverID, at, at.Add(3*time.Minute)); err != nil {
		t.Fatalf("accept booking: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE drivers SET availability = 'awaiting_payment' WHERE id = $1`, driverID); err != nil {
		t.Fatalf("driver awaiting payment: %v", err)
	}
}

func cancellationFee(t *testing.T, pool *pgxpool.Pool, bookingID string) int64 {
	t.Helper()
	var fee int64
	if err := pool.QueryRow(context.Background(), `SELECT fee_amount FROM cancellations WHERE booking_id = $1`, bookingID).
		Scan(&fee); err != nil {
		t.Fatalf("read cancellation: %v", err)
	}
	return fee
}

func lastEventStatus(t *testing.T, pool *pgxpool.Pool, bookingID string) model.BookingStatus {
	t.Helper()
	var s model.BookingStatus
	const query = `SELECT to_status FROM booking_events WHERE booking_id = $1 ORDER BY id DESC LIMIT 1`
	if err := pool.QueryRow(context.Background(), query, bookingID).Scan(&s); err != nil {
		t.Fatalf("read last event: %v", err)
	}
	return s
}

func TestBookingRepository_CancelRefusals(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	now := time.Now()
	pickup := isolatedPickup()

	inTrip := newDraft(t, pool, repo, pickup, 1)
	if _, err := pool.Exec(ctx, `UPDATE bookings SET status = 'in_trip' WHERE id = $1`, inTrip.ID); err != nil {
		t.Fatalf("set in_trip: %v", err)
	}
	if _, err := repo.Cancel(ctx, cancelRequest(inTrip, now)); !errors.Is(err, model.ErrCannotCancelInTrip) {
		t.Errorf("Cancel in_trip error = %v, want ErrCannotCancelInTrip", err)
	}

	draft := newDraft(t, pool, repo, pickup, 1)
	if _, err := repo.Cancel(ctx, cancelRequest(draft, now)); err != nil {
		t.Fatalf("first Cancel: %v", err)
	}
	if _, err := repo.Cancel(ctx, cancelRequest(draft, now)); !errors.Is(err, model.ErrInvalidStatus) {
		t.Errorf("second Cancel error = %v, want ErrInvalidStatus", err)
	}

	other := newDraft(t, pool, repo, pickup, 1)
	foreign := cancelRequest(other, now)
	foreign.PassengerID = draft.PassengerID
	if _, err := repo.Cancel(ctx, foreign); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("Cancel of another passenger's booking error = %v, want ErrBookingNotFound", err)
	}
	if b := reload(t, repo, other); b.Status != model.BookingStatusDraft {
		t.Errorf("other booking = %s, want draft (untouched)", b.Status)
	}
}
