package model_test

import (
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
)

func TestCheckCancellable(t *testing.T) {
	tests := []struct {
		status model.BookingStatus
		want   error
	}{
		{model.BookingStatusDraft, nil},
		{model.BookingStatusOffering, nil},
		{model.BookingStatusDriverAccepted, nil},
		{model.BookingStatusAssigned, nil},
		{model.BookingStatusArrived, nil},
		{model.BookingStatusInTrip, model.ErrCannotCancelInTrip},
		{model.BookingStatusCompleted, model.ErrCannotCancelInTrip},
		{model.BookingStatusCancelled, model.ErrInvalidStatus},
		{model.BookingStatusExpired, model.ErrInvalidStatus},
		{model.BookingStatusNoDriver, model.ErrInvalidStatus},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			if err := model.CheckCancellable(tt.status); !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Errorf("CheckCancellable(%s) = %v, want %v", tt.status, err, tt.want)
			}
		})
	}
}

func TestCancelCharge(t *testing.T) {
	assignedAt := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	const paid, cancelFee = 55600, 5000
	tests := []struct {
		name       string
		status     model.BookingStatus
		assignedAt *time.Time
		paid       int64
		cancelFee  int64
		now        time.Time
		wantFee    int64
		wantRefund int64
	}{
		{name: "nothing paid", status: model.BookingStatusDriverAccepted, paid: 0, cancelFee: cancelFee,
			now: assignedAt, wantFee: 0, wantRefund: 0},
		{name: "paid but not assigned yet", status: model.BookingStatusOffering, paid: paid, cancelFee: cancelFee,
			now: assignedAt.Add(time.Hour), wantFee: 0, wantRefund: paid},
		{name: "assigned, inside the free window", status: model.BookingStatusAssigned, assignedAt: &assignedAt,
			paid: paid, cancelFee: cancelFee, now: assignedAt.Add(model.CancelFreeWindow), wantFee: 0, wantRefund: paid},
		{name: "assigned, after the free window", status: model.BookingStatusAssigned, assignedAt: &assignedAt,
			paid: paid, cancelFee: cancelFee, now: assignedAt.Add(model.CancelFreeWindow + time.Second),
			wantFee: cancelFee, wantRefund: paid - cancelFee},
		{name: "arrived, after the free window", status: model.BookingStatusArrived, assignedAt: &assignedAt,
			paid: paid, cancelFee: cancelFee, now: assignedAt.Add(10 * time.Minute),
			wantFee: cancelFee, wantRefund: paid - cancelFee},
		{name: "fee capped at the amount paid", status: model.BookingStatusAssigned, assignedAt: &assignedAt,
			paid: 3000, cancelFee: cancelFee, now: assignedAt.Add(10 * time.Minute), wantFee: 3000, wantRefund: 0},
		{name: "assigned without assigned_at is free", status: model.BookingStatusAssigned, paid: paid,
			cancelFee: cancelFee, now: assignedAt.Add(10 * time.Minute), wantFee: 0, wantRefund: paid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := model.Booking{Status: tt.status, AssignedAt: tt.assignedAt}

			fee, refund := model.CancelCharge(b, tt.paid, tt.cancelFee, tt.now)

			if fee != tt.wantFee || refund != tt.wantRefund {
				t.Errorf("CancelCharge() = fee %d, refund %d; want %d, %d", fee, refund, tt.wantFee, tt.wantRefund)
			}
		})
	}
}
