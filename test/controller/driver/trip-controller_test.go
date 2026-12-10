package driver_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/driver"
	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const (
	currentBookingURL   = ct.APIPrefix + "/drivers/me/current-booking"
	tripBookingURL      = ct.APIPrefix + "/bookings/" + contractBookingID
	passengerLocURL     = tripBookingURL + "/passenger-location"
	arrivedURL          = tripBookingURL + "/arrived"
	startURL            = tripBookingURL + "/start"
	completeURL         = tripBookingURL + "/complete"
	arrivedBody         = `{"lat":-6.30449,"lng":106.64366}`
	completeEarlyBody   = `{"lat":-6.3031,"lng":106.6499,"reason":"passenger_got_off_early"}`
	completeAtDestBody  = `{"lat":-6.3013,"lng":106.65351,"reason":null}`
	contractArrivedWIB  = "2026-11-30T16:09:30+07:00"
	contractNoShowWIB   = "2026-11-30T16:14:30+07:00"
	contractStartedWIB  = "2026-11-30T16:11:05+07:00"
	contractFinishedWIB = "2026-11-30T16:39:40+07:00"
)

var (
	contractArrivedAt   = time.Date(2026, 11, 30, 9, 9, 30, 0, time.UTC)
	contractStartedAt   = time.Date(2026, 11, 30, 9, 11, 5, 0, time.UTC)
	contractCompletedAt = time.Date(2026, 11, 30, 9, 39, 40, 0, time.UTC)
)

// fakeTrips is a driver.TripUseCase returning canned values or err and recording what it got.
type fakeTrips struct {
	err      error
	current  *model.CurrentBooking
	position model.PassengerPosition
	calls    int
	driverID string
	point    model.LatLng
	reason   *model.CompleteReason
}

func (f *fakeTrips) CurrentBooking(_ context.Context, driverID string) (*model.CurrentBooking, error) {
	f.calls, f.driverID = f.calls+1, driverID
	return f.current, f.err
}

func (f *fakeTrips) PassengerLocation(_ context.Context, driverID, _ string) (model.PassengerPosition, error) {
	f.calls, f.driverID = f.calls+1, driverID
	return f.position, f.err
}

func (f *fakeTrips) Arrive(_ context.Context, driverID, bookingID string, p model.LatLng) (model.TripStep, error) {
	f.calls, f.driverID, f.point = f.calls+1, driverID, p
	return model.TripStep{BookingID: bookingID, Status: model.BookingStatusArrived, At: contractArrivedAt}, f.err
}

func (f *fakeTrips) Start(_ context.Context, driverID, bookingID string) (model.TripStep, error) {
	f.calls, f.driverID = f.calls+1, driverID
	return model.TripStep{BookingID: bookingID, Status: model.BookingStatusInTrip, At: contractStartedAt}, f.err
}

func (f *fakeTrips) Complete(_ context.Context, driverID, bookingID string, p model.LatLng, r *model.CompleteReason) (model.CompletedTrip, error) {
	f.calls, f.driverID, f.point, f.reason = f.calls+1, driverID, p, r
	return model.CompletedTrip{
		TripStep:     model.TripStep{BookingID: bookingID, Status: model.BookingStatusCompleted, At: contractCompletedAt},
		Payout:       model.PayoutAmounts{Gross: 55600, BookingFee: 2000, Commission: 10720, Net: 42880},
		PayoutStatus: model.PayoutStatusPending,
	}, f.err
}

func newTripRouter(uc driver.TripUseCase) *gin.Engine {
	router := ct.NewRouter()
	driver.NewTripController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestTripRoutes_RequireAccessToken(t *testing.T) {
	uc := &fakeTrips{}
	router := newTripRouter(uc)
	for _, r := range []struct{ method, path, body string }{
		{http.MethodGet, currentBookingURL, ""},
		{http.MethodGet, passengerLocURL, ""},
		{http.MethodPost, arrivedURL, arrivedBody},
		{http.MethodPost, startURL, ""},
		{http.MethodPost, completeURL, completeAtDestBody},
	} {
		rec := ct.DoRequestWithToken(router, r.method, r.path, r.body, "wrong-token")
		ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
	}
	if uc.calls != 0 {
		t.Errorf("use case called %d times, want 0", uc.calls)
	}
}

func TestCurrentBooking_OK(t *testing.T) {
	label, dest, rating, polyline := "Main Lobby", "ICE BSD Hall 5", 4.7, "rfme@cwpjS"
	assigned := time.Date(2026, 11, 30, 9, 4, 12, 0, time.UTC)
	uc := &fakeTrips{current: &model.CurrentBooking{
		Booking: model.Booking{ID: contractBookingID, Status: model.BookingStatusAssigned, PickupPointLabel: &label,
			PickupLat: -6.30455, PickupLng: 106.64372, DestLabel: &dest, DestLat: -6.30121, DestLng: 106.6536,
			DistanceKM: 12.4, DurationMin: 28, RoutePolyline: &polyline,
			PassengerCount: 2, FareTotal: 55600, AssignedAt: &assigned},
		Passenger: model.OfferPassenger{FullName: "Budi Santoso", RatingAvg: &rating},
	}}

	rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodGet, currentBookingURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"`+contractBookingID+`","status":"assigned",`+
		`"pickup":{"label":"Main Lobby","place_name":null,"lat":-6.30455,"lng":106.64372,"photo_url":null,`+
		`"photo_attribution":null,"note":null},"destination":{"label":"ICE BSD Hall 5","lat":-6.30121,"lng":106.6536},`+
		`"route":{"distance_km":12.4,"duration_min":28,"polyline":"rfme@cwpjS"},`+
		`"passenger":{"first_name":"Budi","rating":4.7,"passenger_count":2},"fare_total":55600,`+
		`"assigned_at":"2026-11-30T16:04:12+07:00"}`)
	if uc.driverID != ct.TestUserID {
		t.Errorf("driver = %q, want the token's owner", uc.driverID)
	}
}

// A booking created before migration 0005 has no stored polyline: the route still shows, polyline null.
func TestCurrentBooking_NoStoredPolylineIsNull(t *testing.T) {
	uc := &fakeTrips{current: &model.CurrentBooking{
		Booking:   model.Booking{ID: contractBookingID, Status: model.BookingStatusInTrip, DistanceKM: 12.4, DurationMin: 28},
		Passenger: model.OfferPassenger{FullName: "Budi"},
	}}

	rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodGet, currentBookingURL, "", ct.ValidAccess)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if want := `"route":{"distance_km":12.4,"duration_min":28,"polyline":null}`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body = %s, want it to contain %s", rec.Body, want)
	}
}

func TestCurrentBooking_NoneIsNoContent(t *testing.T) {
	rec := ct.DoRequestWithToken(newTripRouter(&fakeTrips{}), http.MethodGet, currentBookingURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusNoContent, "")
	if rec.Body.Len() != 0 {
		t.Errorf("body = %s, want none", rec.Body)
	}
}

func TestPassengerLocation_Shared(t *testing.T) {
	lat, lng, accuracy, distance := -6.30461, 106.64389, 12.0, 25
	updated := time.Date(2026, 11, 30, 9, 8, 40, 0, time.UTC)
	uc := &fakeTrips{position: model.PassengerPosition{Sharing: true, Point: &model.LatLng{Lat: lat, Lng: lng},
		AccuracyM: &accuracy, DistanceToPickupM: &distance, UpdatedAt: &updated}}

	rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodGet, passengerLocURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"sharing":true,"lat":-6.30461,"lng":106.64389,"accuracy_m":12,`+
		`"distance_to_pickup_m":25,"updated_at":"2026-11-30T16:08:40+07:00"}`)
}

func TestPassengerLocation_NotSharedHasNulls(t *testing.T) {
	rec := ct.DoRequestWithToken(newTripRouter(&fakeTrips{}), http.MethodGet, passengerLocURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK,
		`{"sharing":false,"lat":null,"lng":null,"accuracy_m":null,"distance_to_pickup_m":null,"updated_at":null}`)
}

func TestArrived_OK(t *testing.T) {
	uc := &fakeTrips{}

	rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodPost, arrivedURL, arrivedBody, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"`+contractBookingID+`","status":"arrived",`+
		`"arrived_at":"`+contractArrivedWIB+`","no_show_allowed_from":"`+contractNoShowWIB+`"}`)
	if uc.point != (model.LatLng{Lat: -6.30449, Lng: 106.64366}) {
		t.Errorf("position = %+v, want the body's", uc.point)
	}
}

func TestArrived_TooFarCarriesDistance(t *testing.T) {
	uc := &fakeTrips{err: &model.TooFarError{Sentinel: model.ErrTooFarFromPickup, DistanceM: 240}}

	rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodPost, arrivedURL, arrivedBody, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusUnprocessableEntity, `"code":"TOO_FAR_FROM_PICKUP"`)
	ct.AssertResponse(t, rec, http.StatusUnprocessableEntity, `"distance_m":240`)
}

func TestTripPositionBindingErrors(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"no body", "", "not valid JSON"},
		{"missing lat", `{"lng":106.6}`, "lat fails required"},
		{"lat out of range", `{"lat":-91,"lng":106.6}`, "lat fails min=-90"},
		{"reason too long", `{"lat":-6.3,"lng":106.6,"reason":"` + string(make([]byte, 51)) + `"}`, "VALIDATION_ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeTrips{}

			for _, url := range []string{arrivedURL, completeURL} {
				rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodPost, url, tt.body, ct.ValidAccess)
				ct.AssertResponse(t, rec, http.StatusBadRequest, tt.want)
			}
			if uc.calls != 0 {
				t.Errorf("use case called %d times, want 0", uc.calls)
			}
		})
	}
}

func TestStart_OK(t *testing.T) {
	rec := ct.DoRequestWithToken(newTripRouter(&fakeTrips{}), http.MethodPost, startURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK,
		`{"booking_id":"`+contractBookingID+`","status":"in_trip","started_at":"`+contractStartedWIB+`"}`)
}

func TestComplete_OKWithPayout(t *testing.T) {
	uc := &fakeTrips{}

	rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodPost, completeURL, completeAtDestBody, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"`+contractBookingID+`","status":"completed",`+
		`"completed_at":"`+contractFinishedWIB+`","payout":{"gross_amount":55600,"booking_fee":2000,`+
		`"commission_amount":10720,"net_amount":42880,"status":"pending"}}`)
	if uc.reason != nil {
		t.Errorf("reason = %v, want none for null", *uc.reason)
	}
}

func TestComplete_PassesReason(t *testing.T) {
	uc := &fakeTrips{}

	rec := ct.DoRequestWithToken(newTripRouter(uc), http.MethodPost, completeURL, completeEarlyBody, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"status":"completed"`)
	if uc.reason == nil || *uc.reason != model.CompleteReasonPassengerGotOffEarly {
		t.Errorf("reason = %v, want passenger_got_off_early", uc.reason)
	}
}

func TestTripErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not the driver's booking", model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{"wrong status", model.ErrInvalidStatus, http.StatusConflict, "INVALID_STATUS"},
		{"sharing closed", model.ErrLocationSharingClosed, http.StatusConflict, "LOCATION_SHARING_CLOSED"},
		{"too far from destination", &model.TooFarError{Sentinel: model.ErrTooFarFromDestination, DistanceM: 900},
			http.StatusUnprocessableEntity, "TOO_FAR_FROM_DESTINATION"},
		{"bad reason", model.ErrInvalidInput, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"unexpected", errors.New("db down"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newTripRouter(&fakeTrips{err: tt.err})
			for _, r := range []struct{ method, path, body string }{
				{http.MethodGet, currentBookingURL, ""},
				{http.MethodGet, passengerLocURL, ""},
				{http.MethodPost, arrivedURL, arrivedBody},
				{http.MethodPost, startURL, ""},
				{http.MethodPost, completeURL, completeAtDestBody},
			} {
				rec := ct.DoRequestWithToken(router, r.method, r.path, r.body, ct.ValidAccess)
				ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
			}
		})
	}
}
