package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// fakeExpiryStore is a service.OfferExpiryStore that records the worker's calls.
// The SQL behaviour itself (draft vs next driver) is covered by the integration tests.
type fakeExpiryStore struct {
	expireErr  error
	expiredAt  []time.Time
	stalled    []model.Booking
	stalledErr error
	nextErrs   map[string]error
	searches   []model.DriverSearch
	offerUntil []time.Time
}

func (f *fakeExpiryStore) ExpireDueOffers(_ context.Context, now time.Time, _ int) (int, error) {
	f.expiredAt = append(f.expiredAt, now)
	return 0, f.expireErr
}

func (f *fakeExpiryStore) StalledAutomaticBookings(context.Context, int) ([]model.Booking, error) {
	return f.stalled, f.stalledErr
}

func (f *fakeExpiryStore) OfferNextDriver(_ context.Context, s model.DriverSearch, _, offerExpiresAt time.Time) (model.OfferPlaced, error) {
	f.searches = append(f.searches, s)
	f.offerUntil = append(f.offerUntil, offerExpiresAt)
	return model.OfferPlaced{}, f.nextErrs[s.BookingID]
}

func stalledBooking(id string) model.Booking {
	b := draftBooking()
	b.ID, b.Status = id, model.BookingStatusOffering
	return b
}

func TestOfferExpiryWorker_Sweep(t *testing.T) {
	store := &fakeExpiryStore{
		stalled: []model.Booking{stalledBooking("b-1"), stalledBooking("b-2"), stalledBooking("b-3")},
		nextErrs: map[string]error{
			"b-2": model.ErrNoDriverAvailable,
			"b-3": errors.New("db down"),
		},
	}
	worker := service.NewOfferExpiryWorker(store, newTestClock().Clock())

	worker.Sweep(context.Background())

	if len(store.expiredAt) != 1 || !store.expiredAt[0].Equal(fixedNow) {
		t.Errorf("ExpireDueOffers calls = %v, want one at now", store.expiredAt)
	}
	if len(store.searches) != 3 {
		t.Fatalf("OfferNextDriver calls = %d, want one per stalled booking (errors do not stop the sweep)", len(store.searches))
	}
	s := store.searches[0]
	if s.BookingID != "b-1" || s.DriverID != nil || s.MaxRadiusKM != 5 || !s.SeenSince.Equal(fixedNow.Add(-2*time.Minute)) {
		t.Errorf("search = %+v, want the booking's automatic search", s)
	}
	if !store.offerUntil[0].Equal(fixedNow.Add(60 * time.Second)) {
		t.Errorf("offer expires at %v, want now + 60 s", store.offerUntil[0])
	}
}

func TestOfferExpiryWorker_SweepContinuesAfterExpireError(t *testing.T) {
	store := &fakeExpiryStore{expireErr: errors.New("db down"), stalled: []model.Booking{stalledBooking("b-1")}}
	worker := service.NewOfferExpiryWorker(store, newTestClock().Clock())

	worker.Sweep(context.Background())

	if len(store.searches) != 1 {
		t.Errorf("OfferNextDriver calls = %d, want 1 despite the expire error", len(store.searches))
	}
}

func TestOfferExpiryWorker_SweepStopsWhenListingFails(t *testing.T) {
	store := &fakeExpiryStore{stalledErr: errors.New("db down")}
	worker := service.NewOfferExpiryWorker(store, newTestClock().Clock())

	worker.Sweep(context.Background())

	if len(store.searches) != 0 {
		t.Errorf("OfferNextDriver calls = %d, want 0", len(store.searches))
	}
}

func TestOfferExpiryWorker_RunStopsOnCancel(t *testing.T) {
	worker := service.NewOfferExpiryWorker(&fakeExpiryStore{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		worker.Run(ctx)
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
