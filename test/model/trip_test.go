package model_test

import (
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
)

// metresNorth returns the point m metres north of p (1° of latitude ≈ 111 195 m).
func metresNorth(p model.LatLng, m float64) model.LatLng {
	return model.LatLng{Lat: p.Lat + m/111195, Lng: p.Lng}
}

var (
	tripPickup      = model.LatLng{Lat: -6.30455, Lng: 106.64372}
	tripDestination = model.LatLng{Lat: -6.30121, Lng: 106.6536}
	tripArrivedAt   = time.Date(2026, 11, 30, 9, 9, 30, 0, time.UTC)
)

func tripBooking(status model.BookingStatus) model.Booking {
	return model.Booking{Status: status, PickupLat: tripPickup.Lat, PickupLng: tripPickup.Lng,
		DestLat: tripDestination.Lat, DestLng: tripDestination.Lng}
}

func TestCheckArrival(t *testing.T) {
	tests := []struct {
		name     string
		status   model.BookingStatus
		metres   float64
		want     error
		wantDist int
	}{
		{"at the pickup", model.BookingStatusAssigned, 0, nil, 0},
		{"99 m away", model.BookingStatusAssigned, 99, nil, 0},
		{"101 m away", model.BookingStatusAssigned, 101, model.ErrTooFarFromPickup, 101},
		{"already arrived", model.BookingStatusArrived, 0, model.ErrInvalidStatus, 0},
		{"not paid yet", model.BookingStatusDriverAccepted, 0, model.ErrInvalidStatus, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := model.CheckArrival(tripBooking(tt.status), metresNorth(tripPickup, tt.metres))

			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Fatalf("CheckArrival() = %v, want %v", err, tt.want)
			}
			var far *model.TooFarError
			if errors.As(err, &far) && far.DistanceM != tt.wantDist {
				t.Errorf("DistanceM = %d, want %d", far.DistanceM, tt.wantDist)
			}
		})
	}
}

func TestCheckStart(t *testing.T) {
	if err := model.CheckStart(tripBooking(model.BookingStatusArrived)); err != nil {
		t.Errorf("CheckStart(arrived) = %v, want nil", err)
	}
	for _, s := range []model.BookingStatus{model.BookingStatusAssigned, model.BookingStatusInTrip, model.BookingStatusCancelled} {
		if err := model.CheckStart(tripBooking(s)); !errors.Is(err, model.ErrInvalidStatus) {
			t.Errorf("CheckStart(%s) = %v, want ErrInvalidStatus", s, err)
		}
	}
}

func TestCheckCompletion(t *testing.T) {
	tests := []struct {
		name        string
		status      model.BookingStatus
		metres      float64
		gotOffEarly bool
		want        error
	}{
		{"at the destination", model.BookingStatusInTrip, 0, false, nil},
		{"299 m away", model.BookingStatusInTrip, 299, false, nil},
		{"301 m away", model.BookingStatusInTrip, 301, false, model.ErrTooFarFromDestination},
		{"far away, got off early", model.BookingStatusInTrip, 5000, true, nil},
		{"not started", model.BookingStatusArrived, 0, false, model.ErrInvalidStatus},
		{"not started, got off early", model.BookingStatusArrived, 0, true, model.ErrInvalidStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := model.CheckCompletion(tripBooking(tt.status), metresNorth(tripDestination, tt.metres), tt.gotOffEarly)

			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Errorf("CheckCompletion() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCheckDriverCancel(t *testing.T) {
	arrived := tripBooking(model.BookingStatusArrived)
	arrived.ArrivedAt = &tripArrivedAt
	allowedFrom := tripArrivedAt.Add(model.NoShowWait)
	tests := []struct {
		name    string
		booking model.Booking
		reason  model.CancelReason
		now     time.Time
		want    error
	}{
		{"before payment", tripBooking(model.BookingStatusDriverAccepted), model.CancelReasonVehicleProblem, tripArrivedAt, nil},
		{"assigned", tripBooking(model.BookingStatusAssigned), model.CancelReasonDriverEmergency, tripArrivedAt, nil},
		{"arrived", arrived, model.CancelReasonUnsafeSituation, tripArrivedAt, nil},
		{"trip started", tripBooking(model.BookingStatusInTrip), model.CancelReasonVehicleProblem, tripArrivedAt, model.ErrCannotCancelInTrip},
		{"already cancelled", tripBooking(model.BookingStatusCancelled), model.CancelReasonVehicleProblem, tripArrivedAt, model.ErrInvalidStatus},
		{"no-show before arriving", tripBooking(model.BookingStatusAssigned), model.CancelReasonPassengerNoShow, tripArrivedAt, model.ErrInvalidStatus},
		{"no-show too early", arrived, model.CancelReasonPassengerNoShow, allowedFrom.Add(-time.Second), model.ErrNoShowTooEarly},
		{"no-show after 5 minutes", arrived, model.CancelReasonPassengerNoShow, allowedFrom, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := model.CheckDriverCancel(tt.booking, tt.reason, tt.now)

			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Fatalf("CheckDriverCancel() = %v, want %v", err, tt.want)
			}
			var early *model.NoShowTooEarlyError
			if errors.As(err, &early) && !early.AllowedFrom.Equal(allowedFrom) {
				t.Errorf("AllowedFrom = %v, want %v", early.AllowedFrom, allowedFrom)
			}
		})
	}
}

func TestDriverCancelOutcomeFor(t *testing.T) {
	manual, automatic := model.MatchMethodManual, model.MatchMethodAutomatic
	withMethod := func(status model.BookingStatus, m *model.MatchMethod) model.Booking {
		b := tripBooking(status)
		b.MatchMethod = m
		return b
	}
	tests := []struct {
		name    string
		booking model.Booking
		reason  model.CancelReason
		want    model.DriverCancelOutcome
	}{
		{"manual before payment", withMethod(model.BookingStatusDriverAccepted, &manual), model.CancelReasonVehicleProblem,
			model.DriverCancelOutcome{Status: model.BookingStatusDraft}},
		{"automatic before payment", withMethod(model.BookingStatusDriverAccepted, &automatic), model.CancelReasonVehicleProblem,
			model.DriverCancelOutcome{Status: model.BookingStatusOffering}},
		{"manual after payment", withMethod(model.BookingStatusAssigned, &manual), model.CancelReasonVehicleProblem,
			model.DriverCancelOutcome{Status: model.BookingStatusOffering, Rematching: true}},
		{"arrived", withMethod(model.BookingStatusArrived, &automatic), model.CancelReasonDriverEmergency,
			model.DriverCancelOutcome{Status: model.BookingStatusOffering, Rematching: true}},
		{"no-show", withMethod(model.BookingStatusArrived, &manual), model.CancelReasonPassengerNoShow,
			model.DriverCancelOutcome{Status: model.BookingStatusCancelled}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := model.DriverCancelOutcomeFor(tt.booking, tt.reason); got != tt.want {
				t.Errorf("DriverCancelOutcomeFor() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCalculatePayout(t *testing.T) {
	tests := []struct {
		name          string
		fare, fee     int64
		commissionPct float64
		want          model.PayoutAmounts
	}{
		{"contract example", 55600, 2000, 20, model.PayoutAmounts{Gross: 55600, BookingFee: 2000, Commission: 10720, Net: 42880}},
		{"half rupiah rounds up", 10005, 0, 10, model.PayoutAmounts{Gross: 10005, Commission: 1001, Net: 9004}},
		{"two-decimal percentage", 12000, 2000, 12.5, model.PayoutAmounts{Gross: 12000, BookingFee: 2000, Commission: 1250, Net: 8750}},
		{"no commission", 12000, 2000, 0, model.PayoutAmounts{Gross: 12000, BookingFee: 2000, Net: 10000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := model.CalculatePayout(tt.fare, tt.fee, tt.commissionPct)

			if got != tt.want {
				t.Errorf("CalculatePayout() = %+v, want %+v", got, tt.want)
			}
			if got.Gross-got.BookingFee-got.Commission != got.Net {
				t.Errorf("net %d does not add up", got.Net)
			}
		})
	}
}
