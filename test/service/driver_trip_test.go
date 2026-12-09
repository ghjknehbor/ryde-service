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
	tripBookingID = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	tripDriverID  = "d-1"
)

var tripPickupPoint = model.LatLng{Lat: -6.30455, Lng: 106.64372}

// fakeTripStore is an in-memory service.DriverTripStore that records what it was asked.
type fakeTripStore struct {
	err       error
	found     model.PassengerPointForDriver // returned by PassengerPoint
	action    model.TripAction              // the last Arrive, Start or Complete
	cancelReq model.DriverCancelRequest
	calls     int
}

func (f *fakeTripStore) CurrentBooking(context.Context, string) (*model.CurrentBooking, error) {
	f.calls++
	return nil, f.err
}

func (f *fakeTripStore) PassengerPoint(context.Context, string, string) (model.PassengerPointForDriver, error) {
	f.calls++
	return f.found, f.err
}

func (f *fakeTripStore) Arrive(_ context.Context, a model.TripAction) (model.TripStep, error) {
	f.calls, f.action = f.calls+1, a
	return model.TripStep{BookingID: a.BookingID, Status: model.BookingStatusArrived, At: a.Now}, f.err
}

func (f *fakeTripStore) Start(_ context.Context, a model.TripAction) (model.TripStep, error) {
	f.calls, f.action = f.calls+1, a
	return model.TripStep{BookingID: a.BookingID, Status: model.BookingStatusInTrip, At: a.Now}, f.err
}

func (f *fakeTripStore) Complete(_ context.Context, a model.TripAction) (model.CompletedTrip, error) {
	f.calls, f.action = f.calls+1, a
	return model.CompletedTrip{TripStep: model.TripStep{BookingID: a.BookingID, Status: model.BookingStatusCompleted, At: a.Now}}, f.err
}

func (f *fakeTripStore) Cancel(_ context.Context, req model.DriverCancelRequest) (model.DriverCancelResult, error) {
	f.calls, f.cancelReq = f.calls+1, req
	return model.DriverCancelResult{BookingID: req.BookingID, Status: model.BookingStatusOffering}, f.err
}

func newTripService(store *fakeTripStore, clock *testClock) *service.DriverTripService {
	return service.NewDriverTripService(store, fakeCipher{}, clock.Clock())
}

// passengerPointAt is a stored passenger point 25 m north of the pickup, received at receivedAt.
func passengerPointAt(status model.BookingStatus, receivedAt time.Time) model.PassengerPointForDriver {
	accuracy := 12.0
	return model.PassengerPointForDriver{
		Booking: model.Booking{ID: tripBookingID, Status: status, PickupLat: tripPickupPoint.Lat, PickupLng: tripPickupPoint.Lng},
		Last: &model.TripLocation{LatEnc: "enc:-6.30432517", LngEnc: "enc:106.64372", AccuracyM: &accuracy,
			RecordedAt: receivedAt, ReceivedAt: receivedAt},
	}
}

func TestDriverTripPassengerLocation_SharedPoint(t *testing.T) {
	clock := newTestClock()
	store := &fakeTripStore{found: passengerPointAt(model.BookingStatusArrived, clock.Now().Add(-10*time.Second))}

	got, err := newTripService(store, clock).PassengerLocation(context.Background(), tripDriverID, tripBookingID)

	if err != nil {
		t.Fatalf("PassengerLocation() error = %v", err)
	}
	if !got.Sharing || got.Point == nil || got.Point.Lat != -6.30432517 || *got.AccuracyM != 12 ||
		*got.DistanceToPickupM != 25 || !got.UpdatedAt.Equal(clock.Now().Add(-10*time.Second)) {
		t.Errorf("PassengerLocation() = %+v, want the decrypted point 25 m from the pickup", got)
	}
}

func TestDriverTripPassengerLocation_StalePointIsNotShared(t *testing.T) {
	clock := newTestClock()
	store := &fakeTripStore{found: passengerPointAt(model.BookingStatusAssigned, clock.Now().Add(-61*time.Second))}

	got, err := newTripService(store, clock).PassengerLocation(context.Background(), tripDriverID, tripBookingID)

	if err != nil || got != (model.PassengerPosition{}) {
		t.Errorf("PassengerLocation() = %+v, %v; want sharing false and nothing else", got, err)
	}
}

func TestDriverTripPassengerLocation_NoPointIsNotShared(t *testing.T) {
	store := &fakeTripStore{found: model.PassengerPointForDriver{Booking: model.Booking{Status: model.BookingStatusAssigned}}}

	got, err := newTripService(store, newTestClock()).PassengerLocation(context.Background(), tripDriverID, tripBookingID)

	if err != nil || got.Sharing {
		t.Errorf("PassengerLocation() = %+v, %v; want sharing false", got, err)
	}
}

func TestDriverTripPassengerLocation_ClosedOutsidePickup(t *testing.T) {
	clock := newTestClock()
	for _, s := range []model.BookingStatus{model.BookingStatusInTrip, model.BookingStatusCompleted, model.BookingStatusDriverAccepted} {
		store := &fakeTripStore{found: passengerPointAt(s, clock.Now())}

		_, err := newTripService(store, clock).PassengerLocation(context.Background(), tripDriverID, tripBookingID)

		if !errors.Is(err, model.ErrLocationSharingClosed) {
			t.Errorf("%s: error = %v, want ErrLocationSharingClosed", s, err)
		}
	}
}

func TestDriverTrip_BookingIDNotAUUIDIsNotFound(t *testing.T) {
	store := &fakeTripStore{}
	svc := newTripService(store, newTestClock())
	ctx := context.Background()
	reason := "vehicle_problem"

	_, locErr := svc.PassengerLocation(ctx, tripDriverID, "abc")
	_, arriveErr := svc.Arrive(ctx, tripDriverID, "abc", tripPickupPoint)
	_, startErr := svc.Start(ctx, tripDriverID, "abc")
	_, completeErr := svc.Complete(ctx, tripDriverID, "abc", tripPickupPoint, nil)
	_, cancelErr := svc.Cancel(ctx, tripDriverID, "abc", &reason)

	for _, err := range []error{locErr, arriveErr, startErr, completeErr, cancelErr} {
		if !errors.Is(err, model.ErrBookingNotFound) {
			t.Errorf("error = %v, want ErrBookingNotFound", err)
		}
	}
	if store.calls != 0 {
		t.Errorf("store called %d times, want 0", store.calls)
	}
}

func TestDriverTripArrive_PassesPositionAndClock(t *testing.T) {
	clock := newTestClock()
	store := &fakeTripStore{}

	step, err := newTripService(store, clock).Arrive(context.Background(), tripDriverID, tripBookingID, tripPickupPoint)

	if err != nil || step.Status != model.BookingStatusArrived {
		t.Fatalf("Arrive() = %+v, %v", step, err)
	}
	want := model.TripAction{BookingID: tripBookingID, DriverID: tripDriverID, Position: tripPickupPoint, Now: clock.Now()}
	if store.action != want {
		t.Errorf("store got %+v, want %+v", store.action, want)
	}
}

func TestDriverTripArrive_InvalidCoordinates(t *testing.T) {
	store := &fakeTripStore{}

	_, err := newTripService(store, newTestClock()).Arrive(context.Background(), tripDriverID, tripBookingID, model.LatLng{Lat: 91})

	if !errors.Is(err, model.ErrInvalidInput) || store.calls != 0 {
		t.Errorf("error = %v, calls %d; want ErrInvalidInput without the store", err, store.calls)
	}
}

func TestDriverTripComplete_Reason(t *testing.T) {
	early := model.CompleteReasonPassengerGotOffEarly
	other := model.CompleteReason("traffic")
	tests := []struct {
		name            string
		reason          *model.CompleteReason
		wantErr         error
		wantGotOffEarly bool
	}{
		{"no reason", nil, nil, false},
		{"got off early", &early, nil, true},
		{"unknown reason", &other, model.ErrInvalidInput, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeTripStore{}

			_, err := newTripService(store, newTestClock()).Complete(context.Background(), tripDriverID, tripBookingID, tripPickupPoint, tt.reason)

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("Complete() error = %v, want %v", err, tt.wantErr)
			}
			if store.action.GotOffEarly != tt.wantGotOffEarly {
				t.Errorf("GotOffEarly = %v, want %v", store.action.GotOffEarly, tt.wantGotOffEarly)
			}
		})
	}
}

func TestDriverTripCancel_Reason(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name       string
		reason     *string
		wantErr    error
		wantReason model.CancelReason
	}{
		{"missing", nil, model.ErrReasonRequired, ""},
		{"blank", str("  "), model.ErrReasonRequired, ""},
		{"passenger's reason", str("passenger_changed_mind"), model.ErrInvalidInput, ""},
		{"unknown", str("tired"), model.ErrInvalidInput, ""},
		{"vehicle problem", str("vehicle_problem"), nil, model.CancelReasonVehicleProblem},
		{"no-show, trimmed", str(" passenger_no_show "), nil, model.CancelReasonPassengerNoShow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newTestClock()
			store := &fakeTripStore{}

			_, err := newTripService(store, clock).Cancel(context.Background(), tripDriverID, tripBookingID, tt.reason)

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("Cancel() error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if store.calls != 0 {
					t.Errorf("store called %d times, want 0", store.calls)
				}
				return
			}
			want := model.DriverCancelRequest{BookingID: tripBookingID, DriverID: tripDriverID, Reason: tt.wantReason, Now: clock.Now()}
			if store.cancelReq != want {
				t.Errorf("store got %+v, want %+v", store.cancelReq, want)
			}
		})
	}
}

func TestRecordLocation_PassesEncryptedTracePoint(t *testing.T) {
	clock := newTestClock()
	store := &fakeAvailabilityStore{state: model.DriverState{
		AccountStatus: model.DriverStatusActive, Availability: model.DriverAvailabilityOnBooking,
	}}
	point := model.LatLng{Lat: -6.3, Lng: 106.6}

	err := newAvailabilityService(store, clock).RecordLocation(context.Background(), availabilityDriverID,
		service.DriverLocation{Point: point, RecordedAt: clock.Now()})

	if err != nil {
		t.Fatalf("RecordLocation() error = %v", err)
	}
	want := model.DriverPoint{Point: point, LatEnc: "enc:-6.3", LngEnc: "enc:106.6", RecordedAt: clock.Now()}
	if store.point != want {
		t.Errorf("store got %+v, want %+v", store.point, want)
	}
}
