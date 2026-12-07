package service_test

import (
	"context"
	"errors"
	"testing"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// detailWithDriver is a booking of testPassengerID in status with a driver whose plate is known.
func detailWithDriver(status model.BookingStatus, method *model.MatchMethod) model.BookingDetail {
	plate := "B 1234 XYZ"
	b := draftBooking()
	b.Status, b.MatchMethod = status, method
	return model.BookingDetail{
		Booking: b,
		Driver:  &model.BookingDriver{ID: testDriverID, FullName: "Andi Pratama", PlateNumber: &plate},
	}
}

// TestBookingDetail_DriverVisibility checks who the passenger sees per status: in offering
// only a manually picked driver, from driver_accepted to completed the accepted driver, otherwise
// nobody; the plate only from assigned on.
func TestBookingDetail_DriverVisibility(t *testing.T) {
	manual, automatic := model.MatchMethodManual, model.MatchMethodAutomatic
	tests := []struct {
		status     model.BookingStatus
		method     *model.MatchMethod
		wantDriver bool
		wantPlate  bool
	}{
		{model.BookingStatusDraft, nil, false, false},
		{model.BookingStatusOffering, &automatic, false, false},
		{model.BookingStatusOffering, &manual, true, false},
		{model.BookingStatusOffering, nil, false, false},
		{model.BookingStatusDriverAccepted, &automatic, true, false},
		{model.BookingStatusAssigned, &automatic, true, true},
		{model.BookingStatusArrived, &manual, true, true},
		{model.BookingStatusInTrip, &manual, true, true},
		{model.BookingStatusCompleted, &manual, true, true},
		{model.BookingStatusCancelled, &manual, false, false},
		{model.BookingStatusExpired, &manual, false, false},
		{model.BookingStatusNoDriver, &automatic, false, false},
	}
	for _, tt := range tests {
		name := string(tt.status)
		if tt.method != nil {
			name += "/" + string(*tt.method)
		}
		t.Run(name, func(t *testing.T) {
			store := &fakeBookingStore{detail: detailWithDriver(tt.status, tt.method)}
			svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())

			got, err := svc.BookingDetail(context.Background(), testPassengerID, testBookingID)

			if err != nil {
				t.Fatalf("BookingDetail: %v", err)
			}
			if (got.Driver != nil) != tt.wantDriver {
				t.Fatalf("driver shown = %v, want %v", got.Driver != nil, tt.wantDriver)
			}
			if got.Driver != nil && (got.Driver.PlateNumber != nil) != tt.wantPlate {
				t.Errorf("plate shown = %v, want %v", got.Driver.PlateNumber != nil, tt.wantPlate)
			}
			if store.detail.Driver.PlateNumber == nil {
				t.Error("the store's driver was changed; the service must work on a copy")
			}
		})
	}
}

func TestBookingDetail_NoDriver(t *testing.T) {
	store := &fakeBookingStore{detail: model.BookingDetail{Booking: draftBooking()}}
	svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())

	got, err := svc.BookingDetail(context.Background(), testPassengerID, testBookingID)

	if err != nil || got.Driver != nil || got.Booking.ID != testBookingID {
		t.Errorf("got %+v, %v; want the booking without driver", got, err)
	}
}

func TestBookingDetail_Errors(t *testing.T) {
	storeDown := errors.New("database down")
	tests := []struct {
		name      string
		bookingID string
		getErr    error
		want      error
		wantCalls int
	}{
		{"not a UUID: no store call", "not-a-uuid", nil, model.ErrBookingNotFound, 0},
		{"another passenger's booking", "11111111-1111-4111-8111-111111111111", nil, model.ErrBookingNotFound, 1},
		{"store error is passed on", testBookingID, storeDown, storeDown, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeBookingStore{detail: model.BookingDetail{Booking: draftBooking()}, getErr: tt.getErr}
			svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())

			_, err := svc.BookingDetail(context.Background(), testPassengerID, tt.bookingID)

			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if store.detailCalls != tt.wantCalls {
				t.Errorf("store calls = %d, want %d", store.detailCalls, tt.wantCalls)
			}
		})
	}
}
