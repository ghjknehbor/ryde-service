package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	offerDriverID = "d-7"
	validOfferID  = "e5f60718-293a-4b4c-8d5e-6f708192a3b4"
)

// fakeOfferStore is a service.RideOfferStore returning canned values or err and recording what it got.
type fakeOfferStore struct {
	current  *model.DriverOffer
	answer   model.OfferAnswer
	err      error
	calls    int
	driverID string
	now      time.Time
	reply    model.OfferReply
}

func (f *fakeOfferStore) CurrentOffer(_ context.Context, driverID string, now time.Time) (*model.DriverOffer, error) {
	f.calls++
	f.driverID, f.now = driverID, now
	return f.current, f.err
}

func (f *fakeOfferStore) AcceptOffer(_ context.Context, reply model.OfferReply) (model.OfferAnswer, error) {
	f.calls++
	f.reply = reply
	return f.answer, f.err
}

func (f *fakeOfferStore) RejectOffer(_ context.Context, reply model.OfferReply) (model.OfferAnswer, error) {
	f.calls++
	f.reply = reply
	return f.answer, f.err
}

func TestRideOfferService_CurrentAsksForTheDriverAtNow(t *testing.T) {
	want := &model.DriverOffer{Offer: model.RideOffer{ID: validOfferID}}
	store := &fakeOfferStore{current: want}

	got, err := service.NewRideOfferService(store, newTestClock().Clock()).Current(context.Background(), offerDriverID)

	if err != nil || got != want {
		t.Fatalf("Current = %+v, %v; want the store's offer", got, err)
	}
	if store.driverID != offerDriverID || !store.now.Equal(fixedNow) {
		t.Errorf("store got %q at %v, want %q at %v", store.driverID, store.now, offerDriverID, fixedNow)
	}
}

func TestRideOfferService_CurrentNoneIsNil(t *testing.T) {
	got, err := service.NewRideOfferService(&fakeOfferStore{}, nil).Current(context.Background(), offerDriverID)

	if err != nil || got != nil {
		t.Errorf("Current = %+v, %v; want nil, nil", got, err)
	}
}

func TestRideOfferService_AcceptPassesTheReply(t *testing.T) {
	want := model.OfferAnswer{OfferID: validOfferID, Status: model.OfferStatusAccepted}
	store := &fakeOfferStore{answer: want}

	got, err := service.NewRideOfferService(store, newTestClock().Clock()).Accept(context.Background(), offerDriverID, validOfferID)

	if err != nil || got != want {
		t.Fatalf("Accept = %+v, %v; want %+v", got, err, want)
	}
	wantReply := model.OfferReply{OfferID: validOfferID, DriverID: offerDriverID, Now: fixedNow}
	if store.reply != wantReply {
		t.Errorf("store got %+v, want %+v", store.reply, wantReply)
	}
}

func TestRideOfferService_RejectReason(t *testing.T) {
	tooFar := "too_far"
	blank, padded := "   ", "  too_far "
	tests := []struct {
		name   string
		reason *string
		want   *string
	}{
		{"none", nil, nil},
		{"blank is none", &blank, nil},
		{"trimmed", &padded, &tooFar},
		{"kept", &tooFar, &tooFar},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeOfferStore{}

			_, err := service.NewRideOfferService(store, newTestClock().Clock()).
				Reject(context.Background(), offerDriverID, validOfferID, tt.reason)

			if err != nil {
				t.Fatalf("Reject: %v", err)
			}
			got := store.reply.Reason
			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Errorf("store got reason %v, want %v", got, tt.want)
			}
			if store.reply.OfferID != validOfferID || store.reply.DriverID != offerDriverID || !store.reply.Now.Equal(fixedNow) {
				t.Errorf("store got %+v, want the offer, driver and clock time", store.reply)
			}
		})
	}
}

func TestRideOfferService_OfferIDNotAUUIDIsNotFound(t *testing.T) {
	for _, answer := range []struct {
		name string
		call func(*service.RideOfferService) error
	}{
		{"accept", func(s *service.RideOfferService) error {
			_, err := s.Accept(context.Background(), offerDriverID, "not-a-uuid")
			return err
		}},
		{"reject", func(s *service.RideOfferService) error {
			_, err := s.Reject(context.Background(), offerDriverID, "1' OR '1'='1", nil)
			return err
		}},
	} {
		t.Run(answer.name, func(t *testing.T) {
			store := &fakeOfferStore{}

			err := answer.call(service.NewRideOfferService(store, nil))

			if !errors.Is(err, model.ErrOfferNotFound) {
				t.Errorf("err = %v, want ErrOfferNotFound", err)
			}
			if store.calls != 0 {
				t.Errorf("store called %d times, want none", store.calls)
			}
		})
	}
}

func TestRideOfferService_StoreErrorsPassThrough(t *testing.T) {
	for _, want := range []error{model.ErrOfferNotFound, model.ErrOfferExpired, model.ErrOfferWithdrawn, model.ErrOfferAlreadyAnswered} {
		t.Run(want.Error(), func(t *testing.T) {
			s := service.NewRideOfferService(&fakeOfferStore{err: want}, nil)

			_, acceptErr := s.Accept(context.Background(), offerDriverID, validOfferID)
			_, rejectErr := s.Reject(context.Background(), offerDriverID, validOfferID, nil)

			if !errors.Is(acceptErr, want) || !errors.Is(rejectErr, want) {
				t.Errorf("Accept = %v, Reject = %v; want %v", acceptErr, rejectErr, want)
			}
		})
	}
}

func TestRideOfferService_RejectReasonWithUnsafeCharactersIsInvalid(t *testing.T) {
	for name, reason := range map[string]string{
		"NUL":           "too\x00far",
		"bidi override": "too\u202efar",
		"bidi isolate":  "too\u2066far",
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeOfferStore{}

			_, err := service.NewRideOfferService(store, nil).Reject(context.Background(), offerDriverID, validOfferID, &reason)

			if !errors.Is(err, model.ErrInvalidInput) {
				t.Errorf("Reject = %v, want ErrInvalidInput", err)
			}
			if store.calls != 0 {
				t.Errorf("store called %d times, want none", store.calls)
			}
		})
	}
}
