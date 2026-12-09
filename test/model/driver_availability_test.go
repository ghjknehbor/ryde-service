package model_test

import (
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
)

func TestNextAvailability(t *testing.T) {
	tests := []struct {
		name      string
		account   model.DriverStatus
		current   model.DriverAvailability
		online    bool
		want      model.DriverAvailability
		wantError error
	}{
		{"offline goes online", model.DriverStatusActive, model.DriverAvailabilityOffline, true, model.DriverAvailabilityAvailable, nil},
		{"online again is a no-op in available", model.DriverStatusActive, model.DriverAvailabilityAvailable, true, model.DriverAvailabilityAvailable, nil},
		{"online again is a no-op in offered", model.DriverStatusActive, model.DriverAvailabilityOffered, true, model.DriverAvailabilityOffered, nil},
		{"online again is a no-op in awaiting_payment", model.DriverStatusActive, model.DriverAvailabilityAwaitingPayment, true, model.DriverAvailabilityAwaitingPayment, nil},
		{"online again is a no-op in on_booking", model.DriverStatusActive, model.DriverAvailabilityOnBooking, true, model.DriverAvailabilityOnBooking, nil},
		{"suspended cannot go online", model.DriverStatusSuspended, model.DriverAvailabilityOffline, true, "", model.ErrDriverSuspended},
		{"suspended cannot stay online", model.DriverStatusSuspended, model.DriverAvailabilityAvailable, true, "", model.ErrDriverSuspended},
		{"available goes offline", model.DriverStatusActive, model.DriverAvailabilityAvailable, false, model.DriverAvailabilityOffline, nil},
		{"suspended may go offline", model.DriverStatusSuspended, model.DriverAvailabilityAvailable, false, model.DriverAvailabilityOffline, nil},
		{"offline again is a no-op", model.DriverStatusActive, model.DriverAvailabilityOffline, false, model.DriverAvailabilityOffline, nil},
		{"offered cannot go offline", model.DriverStatusActive, model.DriverAvailabilityOffered, false, "", model.ErrPendingOffer},
		{"awaiting_payment cannot go offline", model.DriverStatusActive, model.DriverAvailabilityAwaitingPayment, false, "", model.ErrActiveBooking},
		{"on_booking cannot go offline", model.DriverStatusActive, model.DriverAvailabilityOnBooking, false, "", model.ErrActiveBooking},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := model.DriverState{AccountStatus: tt.account, Availability: tt.current}

			got, err := model.NextAvailability(state, tt.online)

			if !sameError(err, tt.wantError) || got != tt.want {
				t.Errorf("NextAvailability() = %q, %v; want %q, %v", got, err, tt.want, tt.wantError)
			}
		})
	}
}

func TestNextAvailability_UnknownStatusFails(t *testing.T) {
	state := model.DriverState{AccountStatus: model.DriverStatusActive, Availability: "parked"}

	if _, err := model.NextAvailability(state, false); err == nil {
		t.Error("NextAvailability() error = nil, want an error for an unknown availability")
	}
}

func TestCheckDriverLocation(t *testing.T) {
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	start := model.LatLng{Lat: -6.30212, Lng: 106.6419}
	// About 1.1 km north of start: 1.1 km in 10 s is ~400 km/h, in 60 s ~67 km/h.
	kmAway := model.LatLng{Lat: start.Lat + 0.01, Lng: start.Lng}
	seenAgo := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }

	tests := []struct {
		name  string
		state model.DriverState
		next  model.LatLng
		want  error
	}{
		{"offline is rejected", model.DriverState{Availability: model.DriverAvailabilityOffline}, start, model.ErrDriverOffline},
		{"first point is accepted", model.DriverState{Availability: model.DriverAvailabilityAvailable}, start, nil},
		{"within 2 s is too many", model.DriverState{Availability: model.DriverAvailabilityAvailable, Position: &start, LastSeenAt: seenAgo(time.Second)}, start, model.ErrTooManyRequests},
		{"at 2 s is accepted", model.DriverState{Availability: model.DriverAvailabilityOffered, Position: &start, LastSeenAt: seenAgo(model.DriverLocationMinInterval)}, start, nil},
		{"jump over 200 km/h is implausible", model.DriverState{Availability: model.DriverAvailabilityOnBooking, Position: &start, LastSeenAt: seenAgo(10 * time.Second)}, kmAway, model.ErrImplausibleLocation},
		{"normal speed is accepted", model.DriverState{Availability: model.DriverAvailabilityAwaitingPayment, Position: &start, LastSeenAt: seenAgo(time.Minute)}, kmAway, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := model.CheckDriverLocation(tt.state, tt.next, now); !sameError(err, tt.want) {
				t.Errorf("CheckDriverLocation() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDriverStatusView_ForContract(t *testing.T) {
	offerID, bookingID := "o-1", "b-1"
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	full := model.DriverStatusView{
		Since: &at, OfferID: &offerID, OfferExpiresAt: &at, BookingID: &bookingID, PaymentDueBy: &at,
	}

	tests := []struct {
		availability                                     model.DriverAvailability
		wantOffer, wantExpiry, wantBooking, wantDeadline bool
	}{
		{model.DriverAvailabilityOffline, false, false, false, false},
		{model.DriverAvailabilityAvailable, false, false, false, false},
		{model.DriverAvailabilityOffered, true, true, false, false},
		{model.DriverAvailabilityAwaitingPayment, true, false, true, true},
		{model.DriverAvailabilityOnBooking, false, false, true, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.availability), func(t *testing.T) {
			view := full
			view.Availability = tt.availability

			got := view.ForContract()

			if got.Availability != tt.availability || got.Since != &at {
				t.Errorf("ForContract() lost availability or since: %+v", got)
			}
			if (got.OfferID != nil) != tt.wantOffer || (got.OfferExpiresAt != nil) != tt.wantExpiry ||
				(got.BookingID != nil) != tt.wantBooking || (got.PaymentDueBy != nil) != tt.wantDeadline {
				t.Errorf("ForContract() = %+v, want offer %v, expiry %v, booking %v, deadline %v",
					got, tt.wantOffer, tt.wantExpiry, tt.wantBooking, tt.wantDeadline)
			}
		})
	}
}

func TestCheckDriverActive(t *testing.T) {
	if err := model.CheckDriverActive(model.DriverState{AccountStatus: model.DriverStatusActive}); err != nil {
		t.Errorf("active = %v, want nil", err)
	}
	if err := model.CheckDriverActive(model.DriverState{AccountStatus: model.DriverStatusSuspended}); !errors.Is(err, model.ErrDriverSuspended) {
		t.Errorf("suspended = %v, want ErrDriverSuspended", err)
	}
}
