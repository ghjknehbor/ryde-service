package model_test

import (
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
)

const bookingID = "7c9e6679-7425-40de-944b-e07fc1f90ae7"

func TestCheckPayable(t *testing.T) {
	now := time.Date(2026, 11, 30, 9, 3, 0, 0, time.UTC)
	later, earlier := now.Add(time.Minute), now.Add(-time.Minute)
	tests := []struct {
		name      string
		status    model.BookingStatus
		dueBy     *time.Time
		expiresAt *time.Time
		want      error
	}{
		{name: "driver accepted, in time", status: model.BookingStatusDriverAccepted, dueBy: &later, expiresAt: &later},
		{name: "3 minutes passed", status: model.BookingStatusDriverAccepted, dueBy: &earlier, expiresAt: &later,
			want: model.ErrReservationExpired},
		{name: "due exactly now", status: model.BookingStatusDriverAccepted, dueBy: &now, expiresAt: &later,
			want: model.ErrReservationExpired},
		{name: "no due time", status: model.BookingStatusDriverAccepted, expiresAt: &later, want: model.ErrReservationExpired},
		{name: "booking expired", status: model.BookingStatusDriverAccepted, dueBy: &later, expiresAt: &earlier,
			want: model.ErrInvalidStatus},
		{name: "draft", status: model.BookingStatusDraft, want: model.ErrDriverNotAccepted},
		{name: "offering", status: model.BookingStatusOffering, want: model.ErrDriverNotAccepted},
		{name: "assigned", status: model.BookingStatusAssigned, want: model.ErrAlreadyPaid},
		{name: "arrived", status: model.BookingStatusArrived, want: model.ErrAlreadyPaid},
		{name: "in trip", status: model.BookingStatusInTrip, want: model.ErrAlreadyPaid},
		{name: "completed", status: model.BookingStatusCompleted, want: model.ErrAlreadyPaid},
		{name: "cancelled", status: model.BookingStatusCancelled, want: model.ErrInvalidStatus},
		{name: "expired", status: model.BookingStatusExpired, want: model.ErrInvalidStatus},
		{name: "no driver", status: model.BookingStatusNoDriver, want: model.ErrInvalidStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := model.Booking{Status: tt.status, PaymentDueBy: tt.dueBy, ExpiresAt: tt.expiresAt}

			err := model.CheckPayable(b, now)

			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Errorf("CheckPayable() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestPaymentDeadline(t *testing.T) {
	dueBy := time.Date(2026, 11, 30, 9, 6, 0, 0, time.UTC)
	tests := []struct {
		name      string
		dueBy     *time.Time
		expiresAt time.Time
		want      time.Time
	}{
		{name: "3 minutes come first", dueBy: &dueBy, expiresAt: dueBy.Add(time.Minute), want: dueBy},
		{name: "booking expires first", dueBy: &dueBy, expiresAt: dueBy.Add(-time.Minute), want: dueBy.Add(-time.Minute)},
		{name: "only the expiry", expiresAt: dueBy, want: dueBy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := model.Booking{PaymentDueBy: tt.dueBy, ExpiresAt: &tt.expiresAt}

			if got := b.PaymentDeadline(); !got.Equal(tt.want) {
				t.Errorf("PaymentDeadline() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNextOrderID(t *testing.T) {
	first, third := bookingID+"-1", bookingID+"-3"
	tests := []struct {
		name     string
		previous *string
		want     string
	}{
		{name: "first attempt", previous: nil, want: bookingID + "-1"},
		{name: "after attempt 1", previous: &first, want: bookingID + "-2"},
		{name: "after attempt 3", previous: &third, want: bookingID + "-4"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := model.NextOrderID(bookingID, tt.previous)

			if err != nil || got != tt.want {
				t.Errorf("NextOrderID() = %q, %v; want %q", got, err, tt.want)
			}
			if len(got) > 50 {
				t.Errorf("NextOrderID() has %d characters, Midtrans allows 50", len(got))
			}
		})
	}
}

func TestNextOrderID_UnreadablePreviousIsAnError(t *testing.T) {
	for _, previous := range []string{"something-else", bookingID + "-x", bookingID + "-0", "other-booking-1"} {
		if got, err := model.NextOrderID(bookingID, &previous); err == nil {
			t.Errorf("NextOrderID(%q) = %q, nil; want an error, never a reused attempt", previous, got)
		}
	}
}

func TestBookingIDOfOrder(t *testing.T) {
	for _, orderID := range []string{bookingID + "-1", bookingID + "-12"} {
		if got := model.BookingIDOfOrder(orderID); got != bookingID {
			t.Errorf("BookingIDOfOrder(%q) = %q, want %q", orderID, got, bookingID)
		}
	}
}
