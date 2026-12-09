package model_test

import (
	"testing"
	"time"

	"ryde-service/internal/model"
)

var completedAt = time.Date(2026, 11, 30, 9, 40, 0, 0, time.UTC)

func completedBooking() model.Booking {
	at := completedAt
	return model.Booking{Status: model.BookingStatusCompleted, CompletedAt: &at}
}

func TestCheckRatable_Status(t *testing.T) {
	for _, status := range []model.BookingStatus{
		model.BookingStatusDraft, model.BookingStatusOffering, model.BookingStatusDriverAccepted,
		model.BookingStatusAssigned, model.BookingStatusArrived, model.BookingStatusInTrip,
		model.BookingStatusExpired, model.BookingStatusNoDriver, model.BookingStatusCancelled,
	} {
		t.Run(string(status), func(t *testing.T) {
			b := completedBooking()
			b.Status = status

			err := model.CheckRatable(b, false, completedAt.Add(time.Minute))

			if !sameError(err, model.ErrBookingNotCompleted) {
				t.Errorf("CheckRatable(%s) = %v, want ErrBookingNotCompleted", status, err)
			}
		})
	}
}

func TestCheckRatable_Window(t *testing.T) {
	tests := []struct {
		name  string
		since time.Duration
		want  error
	}{
		{"right after completion", 0, nil},
		{"one second before 24 h", model.RatingWindow - time.Second, nil},
		{"exactly 24 h", model.RatingWindow, model.ErrRatingWindowClosed},
		{"after 24 h", model.RatingWindow + time.Minute, model.ErrRatingWindowClosed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := model.CheckRatable(completedBooking(), false, completedAt.Add(tt.since))

			if !sameError(err, tt.want) {
				t.Errorf("CheckRatable after %s = %v, want %v", tt.since, err, tt.want)
			}
		})
	}
}

func TestCheckRatable_AlreadyRatedComesBeforeWindow(t *testing.T) {
	err := model.CheckRatable(completedBooking(), true, completedAt.Add(2*model.RatingWindow))

	if !sameError(err, model.ErrAlreadyRated) {
		t.Errorf("CheckRatable = %v, want ErrAlreadyRated (a rated booking says so even after the window)", err)
	}
}

func TestCheckRatable_NotCompletedComesBeforeAlreadyRated(t *testing.T) {
	b := completedBooking()
	b.Status = model.BookingStatusInTrip

	if err := model.CheckRatable(b, true, completedAt); !sameError(err, model.ErrBookingNotCompleted) {
		t.Errorf("CheckRatable = %v, want ErrBookingNotCompleted", err)
	}
}

func TestCheckRatable_CompletedWithoutCompletedAtIsClosed(t *testing.T) {
	b := model.Booking{Status: model.BookingStatusCompleted}

	if err := model.CheckRatable(b, false, completedAt); !sameError(err, model.ErrRatingWindowClosed) {
		t.Errorf("CheckRatable = %v, want ErrRatingWindowClosed", err)
	}
}

func TestCheckReceiptReady(t *testing.T) {
	tests := []struct {
		status model.BookingStatus
		want   error
	}{
		{model.BookingStatusDraft, model.ErrReceiptNotReady},
		{model.BookingStatusOffering, model.ErrReceiptNotReady},
		{model.BookingStatusDriverAccepted, model.ErrReceiptNotReady},
		{model.BookingStatusAssigned, model.ErrReceiptNotReady},
		{model.BookingStatusArrived, model.ErrReceiptNotReady},
		{model.BookingStatusInTrip, model.ErrReceiptNotReady},
		{model.BookingStatusCompleted, nil},
		{model.BookingStatusCancelled, nil},
		{model.BookingStatusExpired, model.ErrReceiptNotReady},
		{model.BookingStatusNoDriver, model.ErrReceiptNotReady},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			if err := model.CheckReceiptReady(tt.status); !sameError(err, tt.want) {
				t.Errorf("CheckReceiptReady(%s) = %v, want %v", tt.status, err, tt.want)
			}
		})
	}
}

func TestReceipt_TotalPaid(t *testing.T) {
	refund := func(amount int64, status model.RefundStatus) model.Refund {
		return model.Refund{Amount: amount, Status: status}
	}
	paid := &model.Payment{Amount: 55600}
	tests := []struct {
		name    string
		payment *model.Payment
		refunds []model.Refund
		want    int64
	}{
		{"nothing paid", nil, nil, 0},
		{"paid, no refund", paid, nil, 55600},
		{"partial refund succeeded", paid, []model.Refund{refund(45600, model.RefundStatusSucceeded)}, 10000},
		{"pending refund not subtracted", paid, []model.Refund{refund(45600, model.RefundStatusPending)}, 55600},
		{"failed refund not subtracted", paid, []model.Refund{refund(45600, model.RefundStatusFailed)}, 55600},
		{"full refund", paid, []model.Refund{refund(55600, model.RefundStatusSucceeded)}, 0},
		{"refunds over the amount floor at 0", paid, []model.Refund{
			refund(55600, model.RefundStatusSucceeded), refund(100, model.RefundStatusSucceeded),
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := model.Receipt{Payment: tt.payment, Refunds: tt.refunds}

			if got := r.TotalPaid(); got != tt.want {
				t.Errorf("TotalPaid() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestReceipt_Date(t *testing.T) {
	cancelledAt := completedAt.Add(time.Hour)
	tests := []struct {
		name    string
		booking model.Booking
		want    time.Time
	}{
		{"completed", completedBooking(), completedAt},
		{"cancelled", model.Booking{Status: model.BookingStatusCancelled, CancelledAt: &cancelledAt}, cancelledAt},
		{"neither", model.Booking{}, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (model.Receipt{Booking: tt.booking}).Date(); !got.Equal(tt.want) {
				t.Errorf("Date() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBookingStatus_Valid(t *testing.T) {
	for _, s := range []model.BookingStatus{model.BookingStatusDraft, model.BookingStatusCompleted, model.BookingStatusCancelled} {
		if !s.Valid() {
			t.Errorf("%s.Valid() = false, want true", s)
		}
	}
	for _, s := range []model.BookingStatus{"", "COMPLETED", "done"} {
		if s.Valid() {
			t.Errorf("%q.Valid() = true, want false", s)
		}
	}
}

// TestBookingStatus_ValidMatchesSchema keeps BookingStatus.Valid in step with enum booking_status.
func TestBookingStatus_ValidMatchesSchema(t *testing.T) {
	for _, v := range sqlEnums(t)["booking_status"] {
		if !model.BookingStatus(v).Valid() {
			t.Errorf("BookingStatus(%q).Valid() = false, but the schema has it", v)
		}
	}
}
