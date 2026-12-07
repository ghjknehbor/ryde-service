//go:build integration

// Integration tests for the refund steps of PaymentRepository (see repository_test.go for how to run them).
package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
)

// refundIDOf returns the ID of the booking's one refund.
func refundIDOf(t *testing.T, pool *pgxpool.Pool, bookingID string) string {
	t.Helper()
	const query = `SELECT r.id FROM refunds r JOIN payments p ON p.id = r.payment_id WHERE p.booking_id = $1`
	var id string
	if err := pool.QueryRow(context.Background(), query, bookingID).Scan(&id); err != nil {
		t.Fatalf("read refund: %v", err)
	}
	return id
}

func refundStatusOf(t *testing.T, pool *pgxpool.Pool, refundID string) model.RefundStatus {
	t.Helper()
	var s model.RefundStatus
	if err := pool.QueryRow(context.Background(), `SELECT status FROM refunds WHERE id = $1`, refundID).Scan(&s); err != nil {
		t.Fatalf("read refund status: %v", err)
	}
	return s
}

// cancelledPaidBooking returns a paid booking cancelled sinceAssigned after assignment, so it has one
// pending refund: partial after the free window, full inside it.
func cancelledPaidBooking(t *testing.T, pool *pgxpool.Pool, sinceAssigned time.Duration) model.Booking {
	t.Helper()
	bookings := repository.NewBookingRepository(pool)
	now := time.Now()
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	b := newDraft(t, pool, bookings, pickup, 2)
	assignPaid(t, pool, b, driverID, now.Add(-sinceAssigned))
	if _, err := bookings.Cancel(context.Background(), cancelRequest(b, now)); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	return b
}

func TestPaymentRepository_PendingRefundsCarryTheOrderID(t *testing.T) {
	pool := newPool(t)
	payments := repository.NewPaymentRepository(pool)
	b := cancelledPaidBooking(t, pool, time.Minute)
	refundID := refundIDOf(t, pool, b.ID)

	jobs, err := payments.PendingRefunds(context.Background(), 1000)

	if err != nil {
		t.Fatalf("PendingRefunds: %v", err)
	}
	want := model.RefundJob{RefundID: refundID, OrderID: b.ID + "-1", Amount: b.FareTotal, Reason: model.RefundReasonPassengerCancel}
	found := false
	for _, j := range jobs {
		found = found || j == want
	}
	if !found {
		t.Errorf("PendingRefunds does not list %+v", want)
	}
}

func TestPaymentRepository_RecordRefundResult(t *testing.T) {
	tests := []struct {
		name          string
		sinceAssigned time.Duration
		succeeded     bool
		wantRefund    model.RefundStatus
		wantPayment   model.PaymentStatus
	}{
		{name: "full refund succeeded", sinceAssigned: time.Minute, succeeded: true,
			wantRefund: model.RefundStatusSucceeded, wantPayment: model.PaymentStatusRefunded},
		{name: "partial refund succeeded", sinceAssigned: model.CancelFreeWindow + time.Minute, succeeded: true,
			wantRefund: model.RefundStatusSucceeded, wantPayment: model.PaymentStatusPartiallyRefunded},
		{name: "refund rejected", sinceAssigned: time.Minute, succeeded: false,
			wantRefund: model.RefundStatusFailed, wantPayment: model.PaymentStatusPaid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := newPool(t)
			payments := repository.NewPaymentRepository(pool)
			b := cancelledPaidBooking(t, pool, tt.sinceAssigned)
			refundID := refundIDOf(t, pool, b.ID)

			err := payments.RecordRefundResult(context.Background(), refundID, tt.succeeded, time.Now())

			if err != nil {
				t.Fatalf("RecordRefundResult: %v", err)
			}
			if r, p := refundStatusOf(t, pool, refundID), paymentStatusOf(t, pool, b.ID); r != tt.wantRefund || p != tt.wantPayment {
				t.Errorf("refund %s, payment %s; want %s, %s", r, p, tt.wantRefund, tt.wantPayment)
			}

			// A second answer for the same refund (another instance, a retry) changes nothing.
			if err := payments.RecordRefundResult(context.Background(), refundID, !tt.succeeded, time.Now()); err != nil {
				t.Fatalf("second RecordRefundResult: %v", err)
			}
			if r := refundStatusOf(t, pool, refundID); r != tt.wantRefund {
				t.Errorf("after a second result refund = %s, want %s (first result kept)", r, tt.wantRefund)
			}
		})
	}
}
