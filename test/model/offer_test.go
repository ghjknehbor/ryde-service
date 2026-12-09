package model_test

import (
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
)

func TestCheckOfferAnswerable(t *testing.T) {
	now := time.Date(2026, 11, 30, 9, 3, 0, 0, time.UTC)
	tests := []struct {
		name      string
		status    model.OfferStatus
		expiresAt time.Time
		want      error
	}{
		{"pending within the 60 s", model.OfferStatusPending, now.Add(time.Second), nil},
		{"pending at its expiry", model.OfferStatusPending, now, model.ErrOfferExpired},
		{"pending past its expiry, not swept yet", model.OfferStatusPending, now.Add(-time.Second), model.ErrOfferExpired},
		{"expired", model.OfferStatusExpired, now.Add(-time.Minute), model.ErrOfferExpired},
		{"withdrawn", model.OfferStatusWithdrawn, now.Add(time.Minute), model.ErrOfferWithdrawn},
		{"accepted", model.OfferStatusAccepted, now.Add(time.Minute), model.ErrOfferAlreadyAnswered},
		{"rejected", model.OfferStatusRejected, now.Add(time.Minute), model.ErrOfferAlreadyAnswered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := model.CheckOfferAnswerable(model.RideOffer{Status: tt.status, ExpiresAt: tt.expiresAt}, now)

			if tt.want == nil && err != nil || !errors.Is(err, tt.want) {
				t.Errorf("CheckOfferAnswerable = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCheckOfferAnswerable_UnknownStatus(t *testing.T) {
	if err := model.CheckOfferAnswerable(model.RideOffer{Status: "lost"}, time.Now()); err == nil {
		t.Error("CheckOfferAnswerable(unknown status) = nil, want an error")
	}
}

func TestPaymentDueAfterAccept(t *testing.T) {
	now := time.Date(2026, 11, 30, 9, 3, 0, 0, time.UTC)
	later := now.Add(10 * time.Minute)
	soon := now.Add(time.Minute)
	tests := []struct {
		name      string
		expiresAt *time.Time
		want      time.Time
	}{
		{"three minutes when the booking expires later", &later, now.Add(model.PaymentWindow)},
		{"booking expiry when it comes first", &soon, soon},
		{"three minutes without a booking expiry", nil, now.Add(model.PaymentWindow)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := model.Booking{ExpiresAt: tt.expiresAt}

			got := model.PaymentDueAfterAccept(b, now)

			if !got.Equal(tt.want) {
				t.Errorf("PaymentDueAfterAccept = %v, want %v", got, tt.want)
			}
			if b.PaymentDueBy != nil {
				t.Error("PaymentDueAfterAccept changed the caller's booking")
			}
		})
	}
}

func TestOfferPassenger_FirstName(t *testing.T) {
	if got := (model.OfferPassenger{FullName: "  Budi Santoso "}).FirstName(); got != "Budi" {
		t.Errorf("FirstName = %q, want Budi", got)
	}
}
