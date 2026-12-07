package model_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"ryde-service/internal/model"
)

func TestCheckTrackable(t *testing.T) {
	tests := []struct {
		status model.BookingStatus
		want   error
	}{
		{model.BookingStatusDraft, model.ErrInvalidStatus},
		{model.BookingStatusOffering, model.ErrInvalidStatus},
		{model.BookingStatusDriverAccepted, model.ErrInvalidStatus},
		{model.BookingStatusAssigned, nil},
		{model.BookingStatusArrived, nil},
		{model.BookingStatusInTrip, nil},
		{model.BookingStatusCompleted, nil},
		{model.BookingStatusCancelled, model.ErrTrackingClosed},
		{model.BookingStatusExpired, model.ErrTrackingClosed},
		{model.BookingStatusNoDriver, model.ErrTrackingClosed},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			if err := model.CheckTrackable(tt.status); !sameError(err, tt.want) {
				t.Errorf("CheckTrackable(%s) = %v, want %v", tt.status, err, tt.want)
			}
		})
	}
}

func TestCheckLocationSharable(t *testing.T) {
	tests := []struct {
		status model.BookingStatus
		want   error
	}{
		{model.BookingStatusDraft, model.ErrLocationSharingClosed},
		{model.BookingStatusOffering, model.ErrLocationSharingClosed},
		{model.BookingStatusDriverAccepted, model.ErrLocationSharingClosed},
		{model.BookingStatusAssigned, nil},
		{model.BookingStatusArrived, nil},
		{model.BookingStatusInTrip, model.ErrLocationSharingClosed},
		{model.BookingStatusCompleted, model.ErrLocationSharingClosed},
		{model.BookingStatusCancelled, model.ErrLocationSharingClosed},
		{model.BookingStatusExpired, model.ErrLocationSharingClosed},
		{model.BookingStatusNoDriver, model.ErrLocationSharingClosed},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			if err := model.CheckLocationSharable(tt.status); !sameError(err, tt.want) {
				t.Errorf("CheckLocationSharable(%s) = %v, want %v", tt.status, err, tt.want)
			}
		})
	}
}

func TestDistanceKM(t *testing.T) {
	// One degree along a great circle is 2*pi*R/360 km on the haversine sphere.
	oneDegree := 2 * math.Pi * model.EarthRadiusKM / 360
	tests := []struct {
		name string
		a, b model.LatLng
		want float64
	}{
		{"same point", model.LatLng{Lat: -6.3, Lng: 106.64}, model.LatLng{Lat: -6.3, Lng: 106.64}, 0},
		{"one degree north", model.LatLng{Lat: 0, Lng: 106}, model.LatLng{Lat: 1, Lng: 106}, oneDegree},
		{"one degree east on the equator", model.LatLng{Lat: 0, Lng: 0}, model.LatLng{Lat: 0, Lng: 1}, oneDegree},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := model.DistanceKM(tt.a, tt.b); math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("DistanceKM = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestETAMinutes(t *testing.T) {
	tests := []struct {
		name    string
		km, kmh float64
		want    int
	}{
		{"zero distance is at least 1", 0, 20, 1},
		{"exact minutes", 1, 20, 3},
		{"rounds up", 1.01, 20, 4},
		{"motorbike speed", 5, 25, 12},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := model.ETAMinutes(tt.km, tt.kmh); got != tt.want {
				t.Errorf("ETAMinutes(%v, %v) = %d, want %d", tt.km, tt.kmh, got, tt.want)
			}
		})
	}
}

func TestCheckPassengerLocation(t *testing.T) {
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	origin := model.LatLng{Lat: -6.30461, Lng: 106.64389}
	near := model.LatLng{Lat: origin.Lat + 0.001, Lng: origin.Lng} // about 111 m north
	far := model.LatLng{Lat: origin.Lat + 0.01, Lng: origin.Lng}   // about 1.1 km north: needs 20 s or more under 200 km/h

	stored := func(receivedAgo, recordedAgo time.Duration) *model.StoredPassengerLocation {
		return &model.StoredPassengerLocation{
			PassengerLocation: model.PassengerLocation{Point: origin, RecordedAt: now.Add(-recordedAgo)},
			ReceivedAt:        now.Add(-receivedAgo),
		}
	}
	at := func(p model.LatLng) model.PassengerLocation {
		return model.PassengerLocation{Point: p, RecordedAt: now}
	}

	tests := []struct {
		name string
		last *model.StoredPassengerLocation
		next model.PassengerLocation
		want error
	}{
		{"first point", nil, at(far), nil},
		{"under 5 s since the last arrived", stored(4999*time.Millisecond, 10*time.Second), at(near), model.ErrTooManyRequests},
		{"exactly 5 s since the last arrived", stored(5*time.Second, 10*time.Second), at(near), nil},
		{"normal walk", stored(10*time.Second, 10*time.Second), at(near), nil},
		{"jump faster than 200 km/h", stored(10*time.Second, 10*time.Second), at(far), model.ErrImplausibleLocation},
		{"same jump over a minute is fine", stored(time.Minute, time.Minute), at(far), nil},
		{"back-dated last point does not widen the gap", stored(10*time.Second, 24*time.Hour), at(far), model.ErrImplausibleLocation},
		{"recorded at the same time as the last", stored(10*time.Second, 0), at(origin), model.ErrImplausibleLocation},
		{"recorded before the last", stored(10*time.Second, -time.Second), at(origin), model.ErrImplausibleLocation},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := model.CheckPassengerLocation(tt.last, tt.next, now); !sameError(err, tt.want) {
				t.Errorf("CheckPassengerLocation = %v, want %v", err, tt.want)
			}
		})
	}
}

// sameError reports whether err is want; a nil want only matches a nil err.
func sameError(err, want error) bool {
	if want == nil {
		return err == nil
	}
	return errors.Is(err, want)
}
