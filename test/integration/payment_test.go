//go:build integration

// Integration tests for PaymentRepository (see repository_test.go for how to run them).
package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
)

func prepareRequest(b model.Booking, now time.Time) model.PaymentPrepare {
	return model.PaymentPrepare{BookingID: b.ID, PassengerID: b.PassengerID, Gateway: model.PaymentGatewayMidtrans, Now: now}
}

func TestPaymentRepository_PrepareNumbersAttempts(t *testing.T) {
	pool := newPool(t)
	bookings := repository.NewBookingRepository(pool)
	payments := repository.NewPaymentRepository(pool)
	ctx := context.Background()
	now := time.Now()
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	draft := newDraft(t, pool, bookings, pickup, 2)
	acceptByDriver(t, pool, draft, driverID, now)

	first, err := payments.PreparePayment(ctx, prepareRequest(draft, now))

	if err != nil || *first.Payment.GatewayRef != draft.ID+"-1" || first.Payment.Amount != draft.FareTotal ||
		first.Payment.Status != model.PaymentStatusPending || first.Payment.Gateway != model.PaymentGatewayMidtrans {
		t.Fatalf("first PreparePayment = %+v, %v; want a pending midtrans payment %s-1 of the fare", first, err, draft.ID)
	}
	// PostgreSQL keeps microseconds, so payment_due_by can be up to 1 µs before now+3min.
	if d := first.DueBy.Sub(now); d > 3*time.Minute || d < 3*time.Minute-time.Microsecond {
		t.Errorf("DueBy = %v, want payment_due_by, 3 minutes after acceptance", first.DueBy)
	}

	second, err := payments.PreparePayment(ctx, prepareRequest(draft, now.Add(time.Second)))

	if err != nil || second.Payment.ID != first.Payment.ID || *second.Payment.GatewayRef != draft.ID+"-2" {
		t.Errorf("second PreparePayment = %+v, %v; want the same row with order %s-2", second, err, draft.ID)
	}
}

func TestPaymentRepository_PrepareAfterTheThreeMinutesReleasesTheDriver(t *testing.T) {
	pool := newPool(t)
	bookings := repository.NewBookingRepository(pool)
	payments := repository.NewPaymentRepository(pool)
	now := time.Now()
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	draft := newDraft(t, pool, bookings, pickup, 2)
	acceptByDriver(t, pool, draft, driverID, now.Add(-4*time.Minute))

	_, err := payments.PreparePayment(context.Background(), prepareRequest(draft, now))

	if !errors.Is(err, model.ErrReservationExpired) {
		t.Fatalf("PreparePayment error = %v, want ErrReservationExpired", err)
	}
	got := reload(t, bookings, draft)
	if got.Status != model.BookingStatusDraft || got.MatchLastResult == nil ||
		*got.MatchLastResult != model.MatchResultPaymentTimeout || got.DriverID != nil || got.PaymentDueBy != nil {
		t.Errorf("booking = %s / %v / driver %v / due %v; want draft / payment_timeout / no driver / no due time",
			got.Status, got.MatchLastResult, got.DriverID, got.PaymentDueBy)
	}
	if a := driverAvailability(t, pool, driverID); a != model.DriverAvailabilityAvailable {
		t.Errorf("driver availability = %s, want available", a)
	}
	if s := lastEventStatus(t, pool, draft.ID); s != model.BookingStatusDraft {
		t.Errorf("last booking event = %s, want draft", s)
	}
}

func TestPaymentRepository_PrepareRefusals(t *testing.T) {
	pool := newPool(t)
	bookings := repository.NewBookingRepository(pool)
	payments := repository.NewPaymentRepository(pool)
	ctx := context.Background()
	now := time.Now()
	pickup := isolatedPickup()

	draft := newDraft(t, pool, bookings, pickup, 1)
	if _, err := payments.PreparePayment(ctx, prepareRequest(draft, now)); !errors.Is(err, model.ErrDriverNotAccepted) {
		t.Errorf("PreparePayment on a draft error = %v, want ErrDriverNotAccepted", err)
	}

	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	paid := newDraft(t, pool, bookings, pickup, 1)
	assignPaid(t, pool, paid, driverID, now)
	if _, err := payments.PreparePayment(ctx, prepareRequest(paid, now)); !errors.Is(err, model.ErrAlreadyPaid) {
		t.Errorf("PreparePayment on a paid booking error = %v, want ErrAlreadyPaid", err)
	}

	foreign := prepareRequest(draft, now)
	foreign.PassengerID = paid.PassengerID
	if _, err := payments.PreparePayment(ctx, foreign); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("PreparePayment on another passenger's booking error = %v, want ErrBookingNotFound", err)
	}
}
