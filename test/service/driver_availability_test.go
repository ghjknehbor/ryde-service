package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const availabilityDriverID = "d-1"

// fakeAvailabilityStore is an in-memory service.DriverAvailabilityStore over one driver. It runs
// the callbacks on its state the way the repository runs them under the row lock.
type fakeAvailabilityStore struct {
	state  model.DriverState
	view   model.DriverStatusView
	err    error             // returned by every method when set
	called bool              // RecordDriverLocation was reached
	point  model.DriverPoint // the point RecordDriverLocation was given
}

func (f *fakeAvailabilityStore) GetDriverStatus(context.Context, string) (model.DriverStatusView, error) {
	return f.view, f.err
}

func (f *fakeAvailabilityStore) UpdateAvailability(_ context.Context, _ string, decide model.AvailabilityDecider) (model.DriverState, error) {
	if f.err != nil {
		return model.DriverState{}, f.err
	}
	next, at, err := decide(f.state)
	if err != nil {
		return model.DriverState{}, err
	}
	if next != f.state.Availability {
		f.state.Availability, f.state.Since = next, &at
	}
	return f.state, nil
}

func (f *fakeAvailabilityStore) RecordDriverLocation(_ context.Context, _ string, point model.DriverPoint, check model.DriverLocationCheck) error {
	f.called, f.point = true, point
	if f.err != nil {
		return f.err
	}
	at, err := check(f.state)
	if err != nil {
		return err
	}
	f.state.Position, f.state.LastSeenAt = &point.Point, &at
	return nil
}

func newAvailabilityService(store *fakeAvailabilityStore, clock *testClock) *service.DriverAvailabilityService {
	return service.NewDriverAvailabilityService(store, fakeCipher{}, clock.Clock())
}

func TestSetAvailability_GoesOnlineAtTheClockTime(t *testing.T) {
	store := &fakeAvailabilityStore{state: model.DriverState{
		AccountStatus: model.DriverStatusActive, Availability: model.DriverAvailabilityOffline,
	}}
	clock := newTestClock()

	got, err := newAvailabilityService(store, clock).SetAvailability(context.Background(), availabilityDriverID, true)

	if err != nil {
		t.Fatalf("SetAvailability() error = %v", err)
	}
	if got.Availability != model.DriverAvailabilityAvailable || got.Since == nil || !got.Since.Equal(clock.Now()) {
		t.Errorf("SetAvailability() = %+v, want available since %v", got, clock.Now())
	}
}

func TestSetAvailability_SameStateKeepsSince(t *testing.T) {
	since := fixedNow.Add(-time.Hour)
	store := &fakeAvailabilityStore{state: model.DriverState{
		AccountStatus: model.DriverStatusActive, Availability: model.DriverAvailabilityOnBooking, Since: &since,
	}}

	got, err := newAvailabilityService(store, newTestClock()).SetAvailability(context.Background(), availabilityDriverID, true)

	if err != nil || got.Availability != model.DriverAvailabilityOnBooking || !got.Since.Equal(since) {
		t.Errorf("SetAvailability() = %+v, %v; want on_booking unchanged since %v", got, err, since)
	}
}

func TestSetAvailability_PassesRuleAndStoreErrors(t *testing.T) {
	tests := []struct {
		name  string
		store *fakeAvailabilityStore
		want  error
	}{
		{"pending offer", &fakeAvailabilityStore{state: model.DriverState{
			AccountStatus: model.DriverStatusActive, Availability: model.DriverAvailabilityOffered,
		}}, model.ErrPendingOffer},
		{"unknown driver", &fakeAvailabilityStore{err: model.ErrDriverNotFound}, model.ErrDriverNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newAvailabilityService(tt.store, newTestClock()).SetAvailability(context.Background(), availabilityDriverID, false)

			if !errors.Is(err, tt.want) {
				t.Errorf("SetAvailability() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestStatus_KeepsOnlyTheFieldsOfTheStatus(t *testing.T) {
	offerID, bookingID := "o-1", "b-1"
	store := &fakeAvailabilityStore{view: model.DriverStatusView{
		Availability: model.DriverAvailabilityOffered, OfferID: &offerID, BookingID: &bookingID,
	}}

	got, err := newAvailabilityService(store, newTestClock()).Status(context.Background(), availabilityDriverID)

	if err != nil || got.OfferID == nil || got.BookingID != nil {
		t.Errorf("Status() = %+v, %v; want the offer without the booking", got, err)
	}
}

func TestStatus_PassesStoreErrors(t *testing.T) {
	store := &fakeAvailabilityStore{err: model.ErrDriverNotFound}

	_, err := newAvailabilityService(store, newTestClock()).Status(context.Background(), availabilityDriverID)

	if !errors.Is(err, model.ErrDriverNotFound) {
		t.Errorf("Status() error = %v, want ErrDriverNotFound", err)
	}
}

func TestRecordLocation_StoresThePointAtTheClockTime(t *testing.T) {
	store := &fakeAvailabilityStore{state: model.DriverState{Availability: model.DriverAvailabilityAvailable}}
	clock := newTestClock()
	point := model.LatLng{Lat: -6.30212, Lng: 106.6419}

	err := newAvailabilityService(store, clock).RecordLocation(context.Background(), availabilityDriverID,
		service.DriverLocation{Point: point, RecordedAt: clock.Now()})

	if err != nil {
		t.Fatalf("RecordLocation() error = %v", err)
	}
	if *store.state.Position != point || !store.state.LastSeenAt.Equal(clock.Now()) {
		t.Errorf("stored %+v at %v, want %+v at %v", store.state.Position, store.state.LastSeenAt, point, clock.Now())
	}
}

func TestRecordLocation_RejectsInvalidInputBeforeTheStore(t *testing.T) {
	valid := model.LatLng{Lat: -6.30212, Lng: 106.6419}
	tests := []struct {
		name       string
		point      model.LatLng
		recordedAt time.Duration // offset from now
	}{
		{"latitude out of range", model.LatLng{Lat: 91, Lng: 106}, 0},
		{"longitude out of range", model.LatLng{Lat: -6, Lng: 181}, 0},
		{"recorded in the future", valid, 2 * time.Minute},
		{"recorded too long ago", valid, -3 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeAvailabilityStore{state: model.DriverState{Availability: model.DriverAvailabilityAvailable}}
			clock := newTestClock()

			err := newAvailabilityService(store, clock).RecordLocation(context.Background(), availabilityDriverID,
				service.DriverLocation{Point: tt.point, RecordedAt: clock.Now().Add(tt.recordedAt)})

			if !errors.Is(err, model.ErrInvalidInput) || store.called {
				t.Errorf("RecordLocation() error = %v, store reached %v; want ErrInvalidInput before the store", err, store.called)
			}
		})
	}
}

func TestRecordLocation_OfflineIsRejected(t *testing.T) {
	store := &fakeAvailabilityStore{state: model.DriverState{Availability: model.DriverAvailabilityOffline}}
	clock := newTestClock()

	err := newAvailabilityService(store, clock).RecordLocation(context.Background(), availabilityDriverID,
		service.DriverLocation{Point: model.LatLng{Lat: -6.3, Lng: 106.6}, RecordedAt: clock.Now()})

	if !errors.Is(err, model.ErrDriverOffline) || store.state.Position != nil {
		t.Errorf("RecordLocation() error = %v, position %v; want ErrDriverOffline and nothing stored", err, store.state.Position)
	}
}
