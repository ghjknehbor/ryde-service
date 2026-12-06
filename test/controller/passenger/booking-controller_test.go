package passenger_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
	ct "ryde-service/test/controller/controllertest"
)

const (
	validAccess     = ct.ValidAccess
	testUserID      = ct.TestUserID
	bookingsPath    = ct.APIPrefix + "/bookings"
	bookingID       = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	driverID        = "3f1b2c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
	nearbyPath      = bookingsPath + "/" + bookingID + "/nearby-drivers"
	matchBookingURL = bookingsPath + "/" + bookingID + "/match"
	cancelURL       = bookingsPath + "/" + bookingID + "/cancel"
	createBody      = `{"pickup":{"place_id":"ChIJ_example_aeon_bsd","entrance_id":"ent_2","label":"Main Lobby",` +
		`"lat":-6.30455,"lng":106.64372,"note":null},"destination":{"place_id":"ChIJ_example_ice_bsd",` +
		`"label":"ICE BSD Hall 5","lat":-6.30121,"lng":106.6536},"vehicle_type":"car","passenger_count":2}`
	manualBody    = `{"mode":"manual","driver_id":"` + driverID + `"}`
	automaticBody = `{"mode":"automatic"}`
)

// offerExpiry is 16:03:30 WIB, the contract's example.
var offerExpiry = time.Date(2026, 11, 30, 9, 3, 30, 0, time.UTC)

// fakeBookings is a passenger.BookingUseCase returning err from every call, or canned results.
type fakeBookings struct {
	err         error
	passengerID string
	createIn    service.CreateBookingInput
	matchIn     service.MatchInput
	nearby      service.NearbyDrivers
	bookingID   string              // the booking ID FetchCurrentBooking was asked for
	detail      model.BookingDetail // returned by FetchCurrentBooking
	cancelCalls int                 // how often Cancel was called
	reason      *string             // the reason Cancel was given
}

func (f *fakeBookings) CreateDraft(_ context.Context, passengerID string, in service.CreateBookingInput) (service.DraftBooking, error) {
	f.passengerID, f.createIn = passengerID, in
	expires := time.Date(2026, 11, 30, 9, 17, 0, 0, time.UTC)
	return service.DraftBooking{
		Booking: model.Booking{ID: bookingID, Status: model.BookingStatusDraft, VehicleType: in.VehicleType,
			PassengerCount: in.PassengerCount, DistanceKM: 12.4, DurationMin: 28, FareBase: 8000, FareDistance: 37200,
			FareTime: 8400, BookingFee: 2000, FareTotal: 55600, ExpiresAt: &expires},
		Route: model.Route{DistanceKM: 12.4, DurationMin: 28, Polyline: "rfme@cwpjS"},
	}, f.err
}

func (f *fakeBookings) NearbyDrivers(_ context.Context, passengerID, _ string) (service.NearbyDrivers, error) {
	f.passengerID = passengerID
	return f.nearby, f.err
}

func (f *fakeBookings) Match(_ context.Context, passengerID, _ string, in service.MatchInput) (model.OfferPlaced, error) {
	f.passengerID, f.matchIn = passengerID, in
	return model.OfferPlaced{
		Booking: model.Booking{ID: bookingID, Status: model.BookingStatusOffering},
		Offer:   model.RideOffer{ExpiresAt: offerExpiry},
		Driver:  andi(),
	}, f.err
}

func (f *fakeBookings) FetchCurrentBooking(_ context.Context, passengerID, bookingID string) (model.BookingDetail, error) {
	f.passengerID, f.bookingID = passengerID, bookingID
	return f.detail, f.err
}

func (f *fakeBookings) Cancel(_ context.Context, passengerID, bookingID string, reason *string) (model.CancelResult, error) {
	f.cancelCalls++
	f.passengerID, f.bookingID, f.reason = passengerID, bookingID, reason
	return model.CancelResult{BookingID: bookingID, Status: model.BookingStatusCancelled, Fee: 5000, Refund: 50600}, f.err
}

func andi() model.NearbyDriver {
	rating := 4.8
	return model.NearbyDriver{ID: driverID, FullName: "Andi Pratama", RatingAvg: &rating, VehicleMake: "Toyota",
		VehicleModel: "Avanza", VehicleColour: "Silver", DistanceKM: 1.2, ETAMin: 4}
}

func newBookingRouter(uc passenger.BookingUseCase) *gin.Engine {
	router := ct.NewRouter()
	passenger.NewBookingController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestBookingRoutes_RequireAccessToken(t *testing.T) {
	router := newBookingRouter(&fakeBookings{})
	for _, r := range []struct{ method, path, body string }{
		{http.MethodPost, bookingsPath, createBody},
		{http.MethodGet, nearbyPath, ""},
		{http.MethodPost, matchBookingURL, automaticBody},
		{http.MethodPost, cancelURL, ""},
	} {
		rec := ct.DoRequestWithToken(router, r.method, r.path, r.body, "wrong-token")
		ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
	}
}

func TestCreateBooking_Created(t *testing.T) {
	uc := &fakeBookings{}

	rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodPost, bookingsPath, createBody, validAccess)

	ct.AssertResponse(t, rec, http.StatusCreated, `{"booking_id":"`+bookingID+`","status":"draft","vehicle_type":"car",`+
		`"passenger_count":2,"route":{"distance_km":12.4,"duration_min":28,"polyline":"rfme@cwpjS"},`+
		`"fare":{"base":8000,"distance":37200,"time":8400,"booking_fee":2000,"total":55600},`+
		`"expires_at":"2026-11-30T16:17:00+07:00"}`)
	in := uc.createIn
	if uc.passengerID != testUserID || in.Pickup.Lat != -6.30455 || *in.Pickup.Label != "Main Lobby" ||
		in.Pickup.Note != nil || in.Destination.Lng != 106.6536 || in.VehicleType != model.VehicleTypeCar {
		t.Errorf("use case got %s, %+v; want the caller and the request fields", uc.passengerID, in)
	}
}

func TestCreateBooking_ZeroCoordinatesAreValid(t *testing.T) {
	body := strings.Replace(createBody, `"lat":-6.30121,"lng":106.6536`, `"lat":0,"lng":0`, 1)

	rec := ct.DoRequestWithToken(newBookingRouter(&fakeBookings{}), http.MethodPost, bookingsPath, body, validAccess)

	ct.AssertResponse(t, rec, http.StatusCreated, "")
}

func TestCreateBooking_BindingErrors(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantBody string
	}{
		{name: "missing pickup", body: `{"destination":{"lat":1,"lng":1},"vehicle_type":"car","passenger_count":1}`,
			wantBody: "pickup fails required"},
		{name: "missing pickup lat", body: strings.Replace(createBody, `"lat":-6.30455,`, "", 1), wantBody: "pickup.lat fails required"},
		{name: "latitude out of range", body: strings.Replace(createBody, `-6.30455`, `-91`, 1), wantBody: "pickup.lat fails min=-90"},
		{name: "note over 200 characters", body: strings.Replace(createBody, `"note":null`, `"note":"`+strings.Repeat("x", 201)+`"`, 1),
			wantBody: "pickup.note fails max=200"},
		{name: "unknown vehicle type", body: strings.Replace(createBody, `"car"`, `"bus"`, 1), wantBody: "vehicle_type fails oneof"},
		{name: "zero passengers", body: strings.Replace(createBody, `"passenger_count":2`, `"passenger_count":0`, 1),
			wantBody: "passenger_count fails required"},
		{name: "price sent as string count", body: strings.Replace(createBody, `"passenger_count":2`, `"passenger_count":"2"`, 1),
			wantBody: "not valid JSON or a field has the wrong type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := ct.DoRequestWithToken(newBookingRouter(&fakeBookings{}), http.MethodPost, bookingsPath, tt.body, validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`)
			ct.AssertResponse(t, rec, http.StatusBadRequest, tt.wantBody)
		})
	}
}

func TestBookingErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"too many passengers", model.ErrTooManyPassengers, http.StatusBadRequest, "TOO_MANY_PASSENGERS"},
		{"no route", model.ErrNoRoute, http.StatusUnprocessableEntity, "NO_ROUTE"},
		{"maps down", model.ErrMapsUnavailable, http.StatusServiceUnavailable, "MAPS_UNAVAILABLE"},
		{"not found", model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{"not a draft", model.ErrInvalidStatus, http.StatusConflict, "INVALID_STATUS"},
		{"driver taken", model.ErrDriverUnavailable, http.StatusConflict, "DRIVER_UNAVAILABLE"},
		{"nobody nearby", model.ErrNoDriverAvailable, http.StatusConflict, "NO_DRIVER_AVAILABLE"},
		{"another booking active", model.ErrActiveBookingExists, http.StatusConflict, "ACTIVE_BOOKING_EXISTS"},
		{"trip started", model.ErrCannotCancelInTrip, http.StatusConflict, "CANNOT_CANCEL_IN_TRIP"},
		{"bad cancel reason", model.ErrInvalidInput, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"unexpected", errors.New("db down"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newBookingRouter(&fakeBookings{err: tt.err})
			for _, r := range []struct{ method, path, body string }{
				{http.MethodPost, bookingsPath, createBody},
				{http.MethodGet, nearbyPath, ""},
				{http.MethodPost, matchBookingURL, automaticBody},
				{http.MethodPost, cancelURL, ""},
			} {
				rec := ct.DoRequestWithToken(router, r.method, r.path, r.body, validAccess)
				ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
			}
		})
	}
}

func TestBookingErrors_UpstreamCauseIsNotSent(t *testing.T) {
	cause := fmt.Errorf("%w: Post \"https://routes.googleapis.com\": dial tcp: routes api answered 403", model.ErrMapsUnavailable)
	router := newBookingRouter(&fakeBookings{err: cause})

	rec := ct.DoRequestWithToken(router, http.MethodPost, bookingsPath, createBody, validAccess)

	ct.AssertResponse(t, rec, http.StatusServiceUnavailable, `{"error":{"code":"MAPS_UNAVAILABLE","message":"maps service unavailable, please try again"}}`)
	for _, leak := range []string{"dial", "403", "googleapis"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("body %s leaks %q", rec.Body, leak)
		}
	}
}

func TestNearbyDrivers_OK(t *testing.T) {
	uc := &fakeBookings{nearby: service.NearbyDrivers{RadiusKM: 2, Drivers: []model.NearbyDriver{andi()}}}

	rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodGet, nearbyPath, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"radius_km":2,"drivers":[{"driver_id":"`+driverID+`","first_name":"Andi",`+
		`"rating":4.8,"profile_photo_url":null,"vehicle":{"make":"Toyota","model":"Avanza","colour":"Silver"},"eta_min":4}]}`)
	if strings.Contains(rec.Body.String(), "Pratama") || strings.Contains(rec.Body.String(), "1.2") {
		t.Errorf("body %s shows the full name or the distance", rec.Body)
	}
}

func TestNearbyDrivers_EmptyListIsArray(t *testing.T) {
	uc := &fakeBookings{nearby: service.NearbyDrivers{RadiusKM: 5}}

	rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodGet, nearbyPath, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"radius_km":5,"drivers":[]}`)
}

func TestMatch_Manual(t *testing.T) {
	uc := &fakeBookings{}

	rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodPost, matchBookingURL, manualBody, validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"`+bookingID+`","status":"offering","matching":{"method":"manual",`+
		`"offer_expires_at":"2026-11-30T16:03:30+07:00","last_result":null},"offered_driver":{"driver_id":"`+driverID+`"`)
	if uc.matchIn.Mode != model.MatchMethodManual || *uc.matchIn.DriverID != driverID || uc.passengerID != testUserID {
		t.Errorf("use case got %+v for %s, want manual with the driver for the caller", uc.matchIn, uc.passengerID)
	}
}

func TestMatch_AutomaticHidesDriver(t *testing.T) {
	rec := ct.DoRequestWithToken(newBookingRouter(&fakeBookings{}), http.MethodPost, matchBookingURL, automaticBody, validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"matching":{"method":"automatic","offer_expires_at":"2026-11-30T16:03:30+07:00",`+
		`"last_result":null},"offered_driver":null}`)
}

func TestMatch_BindingErrors(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantBody string
	}{
		{name: "missing mode", body: `{}`, wantBody: "mode fails required"},
		{name: "unknown mode", body: `{"mode":"random"}`, wantBody: "mode fails oneof"},
		{name: "manual without driver", body: `{"mode":"manual"}`, wantBody: "driver_id fails required_if"},
		{name: "driver id not a uuid", body: `{"mode":"manual","driver_id":"abc"}`, wantBody: "driver_id fails uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := ct.DoRequestWithToken(newBookingRouter(&fakeBookings{}), http.MethodPost, matchBookingURL, tt.body, validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, tt.wantBody)
		})
	}
}

func TestCancel_WithoutBody(t *testing.T) {
	uc := &fakeBookings{}

	rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodPost, cancelURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK,
		`{"booking_id":"`+bookingID+`","status":"cancelled","fee":5000,"refund":50600}`)
	if uc.passengerID != testUserID || uc.bookingID != bookingID || uc.reason != nil {
		t.Errorf("use case got %s, %s, reason %v; want the caller, the path booking and no reason",
			uc.passengerID, uc.bookingID, uc.reason)
	}
}

func TestCancel_PassesReason(t *testing.T) {
	uc := &fakeBookings{}

	rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodPost, cancelURL, `{"reason":"unsafe_situation"}`, validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"status":"cancelled"`)
	if uc.reason == nil || *uc.reason != "unsafe_situation" {
		t.Errorf("reason = %v, want unsafe_situation", uc.reason)
	}
}

func TestCancel_BindingErrors(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantBody string
	}{
		{name: "not JSON", body: `{"reason":`, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "reason not a string", body: `{"reason":5}`, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "reason too long", body: `{"reason":"` + strings.Repeat("x", 51) + `"}`, wantBody: "reason fails max=50"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeBookings{}

			rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodPost, cancelURL, tt.body, validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, tt.wantBody)
			if uc.cancelCalls != 0 {
				t.Errorf("Cancel called %d times, want 0", uc.cancelCalls)
			}
		})
	}
}
