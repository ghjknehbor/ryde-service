package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// fakeTrackingStore is an in-memory service.TrackingStore. RecordPassengerLocation calls build like
// the repository does under its lock and keeps the row build returned.
type fakeTrackingStore struct {
	tracking model.Tracking      // returned by GetTracking to its owner
	booking  model.Booking       // the locked booking RecordPassengerLocation hands to build
	last     *model.TripLocation // latest stored passenger point
	inserted *model.TripLocation
	calls    int
	// beforeBuild runs where the repository has just taken the booking lock.
	beforeBuild func()
}

func (f *fakeTrackingStore) GetTracking(_ context.Context, bookingID, passengerID string) (model.Tracking, error) {
	f.calls++
	b := f.tracking.Booking
	if bookingID != b.ID || passengerID != b.PassengerID {
		return model.Tracking{}, model.ErrBookingNotFound
	}
	return f.tracking, nil
}

func (f *fakeTrackingStore) RecordPassengerLocation(_ context.Context, bookingID, passengerID string,
	build model.PassengerPointBuilder) error {
	f.calls++
	if bookingID != f.booking.ID || passengerID != f.booking.PassengerID {
		return model.ErrBookingNotFound
	}
	if f.beforeBuild != nil {
		f.beforeBuild()
	}
	point, err := build(f.booking, f.last)
	if err != nil {
		return err
	}
	f.inserted = &point
	return nil
}

// trackedBooking is a car booking of testPassengerID with pickup and destination 0.01 degree of
// latitude (about 1.11 km) apart.
func trackedBooking(status model.BookingStatus) model.Booking {
	driverID := testDriverID
	return model.Booking{
		ID: testBookingID, PassengerID: testPassengerID, DriverID: &driverID, Status: status,
		VehicleType: model.VehicleTypeCar,
		PickupLat:   -6.30, PickupLng: 106.64,
		DestLat: -6.31, DestLng: 106.64,
	}
}

func trackingDriverAt(pos *model.LatLng) *model.TrackingDriver {
	plate := "B 1234 XYZ"
	return &model.TrackingDriver{
		BookingDriver: model.BookingDriver{ID: testDriverID, FullName: "Andi Wijaya", PlateNumber: &plate},
		Position:      pos,
	}
}

func TestTracking_ETAPerStatus(t *testing.T) {
	atPickup := &model.LatLng{Lat: -6.30, Lng: 106.64}
	// 1.11 km at 20 km/h is 3.3 min, rounded up to 4.
	const etaOneHundredthDegree = 4
	tests := []struct {
		name    string
		status  model.BookingStatus
		pos     *model.LatLng
		wantETA *int
	}{
		{"assigned: driver 1.11 km from pickup", model.BookingStatusAssigned, &model.LatLng{Lat: -6.29, Lng: 106.64}, intPtr(etaOneHundredthDegree)},
		{"assigned: driver at pickup is still 1 min", model.BookingStatusAssigned, atPickup, intPtr(1)},
		{"assigned: no driver position", model.BookingStatusAssigned, nil, nil},
		{"arrived is 0", model.BookingStatusArrived, nil, intPtr(0)},
		{"in trip: from pickup to destination", model.BookingStatusInTrip, atPickup, intPtr(etaOneHundredthDegree)},
		{"in trip: no driver position", model.BookingStatusInTrip, nil, nil},
		{"completed is 0", model.BookingStatusCompleted, nil, intPtr(0)},
		{"completed hides the driver position", model.BookingStatusCompleted, atPickup, intPtr(0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeTrackingStore{tracking: model.Tracking{Booking: trackedBooking(tt.status), Driver: trackingDriverAt(tt.pos)}}
			svc := service.NewTrackingService(store, fakeCipher{}, newTestClock().Clock())

			view, err := svc.Tracking(context.Background(), testPassengerID, testBookingID)

			if err != nil {
				t.Fatalf("Tracking: %v", err)
			}
			if !equalIntPtr(view.ETAMin, tt.wantETA) {
				t.Errorf("ETAMin = %v, want %v", deref(view.ETAMin), deref(tt.wantETA))
			}
			if view.Driver == nil || view.Driver.PlateNumber == nil {
				t.Errorf("driver with plate expected, got %+v", view.Driver)
			}
			wantPosition := tt.pos != nil && tt.status != model.BookingStatusCompleted
			if (view.Driver.Position != nil) != wantPosition {
				t.Errorf("position shown = %v, want %v (hidden once completed)", view.Driver.Position != nil, wantPosition)
			}
		})
	}
}

func TestTracking_Errors(t *testing.T) {
	tests := []struct {
		name      string
		bookingID string
		status    model.BookingStatus
		want      error
		wantCalls int
	}{
		{"not a UUID: no store call", "not-a-uuid", model.BookingStatusAssigned, model.ErrBookingNotFound, 0},
		{"another passenger's booking", "11111111-1111-4111-8111-111111111111", model.BookingStatusAssigned, model.ErrBookingNotFound, 1},
		{"before assignment", testBookingID, model.BookingStatusDriverAccepted, model.ErrInvalidStatus, 1},
		{"cancelled", testBookingID, model.BookingStatusCancelled, model.ErrTrackingClosed, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeTrackingStore{tracking: model.Tracking{Booking: trackedBooking(tt.status)}}
			svc := service.NewTrackingService(store, fakeCipher{}, newTestClock().Clock())

			_, err := svc.Tracking(context.Background(), testPassengerID, tt.bookingID)

			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if store.calls != tt.wantCalls {
				t.Errorf("store calls = %d, want %d", store.calls, tt.wantCalls)
			}
		})
	}
}

func TestSharePassengerLocation_StoresEncryptedPoint(t *testing.T) {
	clock := newTestClock()
	store := &fakeTrackingStore{booking: trackedBooking(model.BookingStatusArrived)}
	svc := service.NewTrackingService(store, fakeCipher{}, clock.Clock())
	accuracy := 12.0
	in := model.PassengerLocation{Point: model.LatLng{Lat: -6.30461, Lng: 106.64389}, AccuracyM: &accuracy, RecordedAt: fixedNow.Add(-2 * time.Second)}

	err := svc.SharePassengerLocation(context.Background(), testPassengerID, testBookingID, in)

	if err != nil {
		t.Fatalf("SharePassengerLocation: %v", err)
	}
	got := store.inserted
	if got == nil {
		t.Fatal("nothing stored")
	}
	if got.LatEnc != "enc:-6.30461" || got.LngEnc != "enc:106.64389" {
		t.Errorf("stored lat/lng = %q/%q, want encrypted coordinates", got.LatEnc, got.LngEnc)
	}
	if got.ActorType != model.ActorTypePassenger || got.AccuracyM == nil || *got.AccuracyM != accuracy || !got.RecordedAt.Equal(in.RecordedAt) {
		t.Errorf("stored point = %+v", got)
	}
	if !got.ReceivedAt.Equal(fixedNow) {
		t.Errorf("received at %v, want the clock %v", got.ReceivedAt, fixedNow)
	}
}

func TestSharePassengerLocation_ChecksAgainstDecryptedLastPoint(t *testing.T) {
	last := &model.TripLocation{
		ActorType: model.ActorTypePassenger, LatEnc: "enc:-6.30", LngEnc: "enc:106.64",
		RecordedAt: fixedNow.Add(-10 * time.Second), ReceivedAt: fixedNow.Add(-10 * time.Second),
	}
	tests := []struct {
		name string
		last *model.TripLocation
		to   model.LatLng
		want error
	}{
		{"walk of 111 m in 10 s", last, model.LatLng{Lat: -6.301, Lng: 106.64}, nil},
		{"jump of 1.1 km in 10 s", last, model.LatLng{Lat: -6.31, Lng: 106.64}, model.ErrImplausibleLocation},
		{"last arrived 3 s ago", &model.TripLocation{LatEnc: "enc:-6.30", LngEnc: "enc:106.64",
			RecordedAt: fixedNow.Add(-10 * time.Second), ReceivedAt: fixedNow.Add(-3 * time.Second)},
			model.LatLng{Lat: -6.30, Lng: 106.64}, model.ErrTooManyRequests},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeTrackingStore{booking: trackedBooking(model.BookingStatusAssigned), last: tt.last}
			svc := service.NewTrackingService(store, fakeCipher{}, newTestClock().Clock())

			err := svc.SharePassengerLocation(context.Background(), testPassengerID, testBookingID,
				model.PassengerLocation{Point: tt.to, RecordedAt: fixedNow})

			if !sameErr(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if (tt.want == nil) != (store.inserted != nil) {
				t.Errorf("stored = %v, want stored only when accepted", store.inserted != nil)
			}
		})
	}
}

func TestSharePassengerLocation_Rejected(t *testing.T) {
	negative := -1.0
	valid := model.PassengerLocation{Point: model.LatLng{Lat: -6.3, Lng: 106.6}, RecordedAt: fixedNow}
	tests := []struct {
		name      string
		bookingID string
		status    model.BookingStatus
		in        model.PassengerLocation
		want      error
		wantCalls int
	}{
		{"not a UUID", "x", model.BookingStatusAssigned, valid, model.ErrBookingNotFound, 0},
		{"latitude out of range", testBookingID, model.BookingStatusAssigned,
			model.PassengerLocation{Point: model.LatLng{Lat: 91, Lng: 0}, RecordedAt: fixedNow}, model.ErrInvalidInput, 0},
		{"negative accuracy", testBookingID, model.BookingStatusAssigned,
			model.PassengerLocation{Point: valid.Point, AccuracyM: &negative, RecordedAt: fixedNow}, model.ErrInvalidInput, 0},
		{"recorded over a minute ahead", testBookingID, model.BookingStatusAssigned,
			model.PassengerLocation{Point: valid.Point, RecordedAt: fixedNow.Add(time.Minute + time.Second)}, model.ErrInvalidInput, 0},
		{"recorded over 2 min ago", testBookingID, model.BookingStatusAssigned,
			model.PassengerLocation{Point: valid.Point, RecordedAt: fixedNow.Add(-2*time.Minute - time.Second)}, model.ErrInvalidInput, 0},
		{"recorded 2 min ago is still live", testBookingID, model.BookingStatusAssigned,
			model.PassengerLocation{Point: valid.Point, RecordedAt: fixedNow.Add(-2 * time.Minute)}, nil, 1},
		{"recorded a minute ahead is clock skew", testBookingID, model.BookingStatusAssigned,
			model.PassengerLocation{Point: valid.Point, RecordedAt: fixedNow.Add(time.Minute)}, nil, 1},
		{"trip started", testBookingID, model.BookingStatusInTrip, valid, model.ErrLocationSharingClosed, 1},
		{"before assignment", testBookingID, model.BookingStatusDriverAccepted, valid, model.ErrLocationSharingClosed, 1},
		{"another passenger's booking", "11111111-1111-4111-8111-111111111111", model.BookingStatusAssigned, valid, model.ErrBookingNotFound, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeTrackingStore{booking: trackedBooking(tt.status)}
			svc := service.NewTrackingService(store, fakeCipher{}, newTestClock().Clock())

			err := svc.SharePassengerLocation(context.Background(), testPassengerID, tt.bookingID, tt.in)

			if !sameErr(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if store.calls != tt.wantCalls {
				t.Errorf("store calls = %d, want %d", store.calls, tt.wantCalls)
			}
		})
	}
}

// TestSharePassengerLocation_ReceivedAtIsTakenUnderTheLock: a request that waited for the booking
// lock is timed when it gets the lock, so received_at and the 5 s limit use the same moment.
func TestSharePassengerLocation_ReceivedAtIsTakenUnderTheLock(t *testing.T) {
	clock := newTestClock()
	const lockWait = 3 * time.Second
	store := &fakeTrackingStore{booking: trackedBooking(model.BookingStatusAssigned), beforeBuild: func() { clock.Advance(lockWait) }}
	svc := service.NewTrackingService(store, fakeCipher{}, clock.Clock())

	err := svc.SharePassengerLocation(context.Background(), testPassengerID, testBookingID,
		model.PassengerLocation{Point: model.LatLng{Lat: -6.3, Lng: 106.6}, RecordedAt: fixedNow})

	if err != nil || store.inserted == nil {
		t.Fatalf("SharePassengerLocation: %v, stored %v", err, store.inserted != nil)
	}
	if want := fixedNow.Add(lockWait); !store.inserted.ReceivedAt.Equal(want) {
		t.Errorf("received at %v, want %v (the time the lock was taken)", store.inserted.ReceivedAt, want)
	}
}

// plainCipher stores coordinates as plain text, so a stored value can be made unreadable.
type plainCipher struct{}

func (plainCipher) Encrypt(plain string) (string, error) { return plain, nil }
func (plainCipher) Decrypt(enc string) (string, error)   { return enc, nil }

// TestSharePassengerLocation_UnreadableStoredPointDoesNotLeakIt: a stored point that decrypts to
// something that is not a number fails the request, and the error (which reaches the log) never
// contains the decrypted text.
func TestSharePassengerLocation_UnreadableStoredPointDoesNotLeakIt(t *testing.T) {
	const secret = "not-a-number-secret"
	store := &fakeTrackingStore{
		booking: trackedBooking(model.BookingStatusAssigned),
		last: &model.TripLocation{LatEnc: secret, LngEnc: "106.6",
			RecordedAt: fixedNow.Add(-time.Minute), ReceivedAt: fixedNow.Add(-time.Minute)},
	}
	svc := service.NewTrackingService(store, plainCipher{}, newTestClock().Clock())

	err := svc.SharePassengerLocation(context.Background(), testPassengerID, testBookingID,
		model.PassengerLocation{Point: model.LatLng{Lat: -6.3, Lng: 106.6}, RecordedAt: fixedNow})

	if err == nil || store.inserted != nil {
		t.Fatalf("err = %v, stored %v; want an error and nothing stored", err, store.inserted != nil)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error %q contains the decrypted value", err)
	}
}

func intPtr(v int) *int { return &v }

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func deref(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// sameErr reports whether err is want; a nil want only matches a nil err.
func sameErr(err, want error) bool {
	if want == nil {
		return err == nil
	}
	return errors.Is(err, want)
}
