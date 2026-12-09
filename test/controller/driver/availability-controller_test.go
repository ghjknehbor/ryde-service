package driver_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/driver"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
	ct "ryde-service/test/controller/controllertest"
)

const (
	availabilityURL = ct.APIPrefix + "/drivers/me/availability"
	statusURL       = ct.APIPrefix + "/drivers/me/status"
	locationURL     = ct.APIPrefix + "/drivers/me/location"
	locationReq     = `{"lat":-6.30212,"lng":106.6419,"heading":85,"speed_kmh":22,"recorded_at":"2026-11-30T16:07:10+07:00"}`
	contractOfferID = "e5f60718-293a-4b4c-8d5e-6f708192a3b4"
)

// fakeAvailability is a driver.AvailabilityUseCase returning canned values or err and recording
// what it got.
type fakeAvailability struct {
	state    model.DriverState
	view     model.DriverStatusView
	err      error
	calls    int
	driverID string
	online   bool
	location service.DriverLocation
}

func (f *fakeAvailability) SetAvailability(_ context.Context, driverID string, online bool) (model.DriverState, error) {
	f.calls++
	f.driverID, f.online = driverID, online
	return f.state, f.err
}

func (f *fakeAvailability) Status(_ context.Context, driverID string) (model.DriverStatusView, error) {
	f.calls++
	f.driverID = driverID
	return f.view, f.err
}

func (f *fakeAvailability) RecordLocation(_ context.Context, driverID string, in service.DriverLocation) error {
	f.calls++
	f.driverID, f.location = driverID, in
	return f.err
}

func newAvailabilityRouter(uc driver.AvailabilityUseCase) *gin.Engine {
	router := ct.NewRouter()
	driver.NewAvailabilityController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

// utcAt is a contract example time (+07:00) in UTC, so the tests prove the WIB formatting.
func utcAt(hour, minute, second int) *time.Time {
	t := time.Date(2026, 11, 30, hour, minute, second, 0, time.UTC)
	return &t
}

func TestAvailabilityRoutes_NeedTheAccessToken(t *testing.T) {
	for _, r := range []struct{ method, url, body string }{
		{http.MethodPut, availabilityURL, `{"online":true}`},
		{http.MethodGet, statusURL, ""},
		{http.MethodPost, locationURL, locationReq},
	} {
		t.Run(r.method+" "+r.url, func(t *testing.T) {
			uc := &fakeAvailability{}

			rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), r.method, r.url, r.body, "wrong-token")

			ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
			if uc.calls != 0 {
				t.Errorf("use case called %d times without a valid token", uc.calls)
			}
		})
	}
}

func TestPutAvailability_OK(t *testing.T) {
	uc := &fakeAvailability{state: model.DriverState{Availability: model.DriverAvailabilityAvailable, Since: utcAt(8, 30, 0)}}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodPut, availabilityURL, `{"online":true}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"online":true,"driver_status":"available","since":"2026-11-30T15:30:00+07:00"}`)
	if uc.driverID != ct.TestUserID || !uc.online {
		t.Errorf("use case got %q, online %v; want the token's driver going online", uc.driverID, uc.online)
	}
}

func TestPutAvailability_GoesOffline(t *testing.T) {
	uc := &fakeAvailability{state: model.DriverState{Availability: model.DriverAvailabilityOffline, Since: utcAt(10, 0, 0)}}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodPut, availabilityURL, `{"online":false}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"online":false,"driver_status":"offline","since":"2026-11-30T17:00:00+07:00"}`)
	if uc.online {
		t.Error("use case got online = true, want false")
	}
}

func TestPutAvailability_OnBookingCountsAsOnline(t *testing.T) {
	uc := &fakeAvailability{state: model.DriverState{Availability: model.DriverAvailabilityOnBooking, Since: utcAt(9, 0, 0)}}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodPut, availabilityURL, `{"online":true}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"online":true,"driver_status":"on_booking"`)
}

func TestPutAvailability_Errors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		useCaseErr error
		wantStatus int
		wantBody   string
	}{
		{"online missing", `{}`, nil, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`},
		{"online not a boolean", `{"online":"yes"}`, nil, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`},
		{"suspended", `{"online":true}`, model.ErrDriverSuspended, http.StatusForbidden, `"code":"DRIVER_SUSPENDED"`},
		{"pending offer", `{"online":false}`, model.ErrPendingOffer, http.StatusConflict, `"code":"PENDING_OFFER"`},
		{"active booking", `{"online":false}`, model.ErrActiveBooking, http.StatusConflict, `"code":"ACTIVE_BOOKING"`},
		{"driver gone", `{"online":true}`, model.ErrDriverNotFound, http.StatusNotFound, `"code":"NOT_FOUND"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeAvailability{err: tt.useCaseErr}

			rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodPut, availabilityURL, tt.body, ct.ValidAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, tt.wantBody)
		})
	}
}

func TestGetStatus_Offered(t *testing.T) {
	offerID := contractOfferID
	uc := &fakeAvailability{view: model.DriverStatusView{
		Availability: model.DriverAvailabilityOffered, Since: utcAt(9, 2, 30), OfferID: &offerID, OfferExpiresAt: utcAt(9, 3, 30),
	}}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodGet, statusURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"driver_status":"offered","since":"2026-11-30T16:02:30+07:00",`+
		`"offer_id":"`+contractOfferID+`","offer_expires_at":"2026-11-30T16:03:30+07:00","booking_id":null,"payment_due_by":null}`)
	if uc.driverID != ct.TestUserID {
		t.Errorf("use case got driver %q, want the token's driver", uc.driverID)
	}
}

func TestGetStatus_AwaitingPayment(t *testing.T) {
	offerID, bookingID := contractOfferID, "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	uc := &fakeAvailability{view: model.DriverStatusView{
		Availability: model.DriverAvailabilityAwaitingPayment, Since: utcAt(9, 3, 0), OfferID: &offerID,
		BookingID: &bookingID, PaymentDueBy: utcAt(9, 6, 0),
	}}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodGet, statusURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"offer_expires_at":null,"booking_id":"`+bookingID+`","payment_due_by":"2026-11-30T16:06:00+07:00"}`)
}

func TestGetStatus_DriverGone(t *testing.T) {
	uc := &fakeAvailability{err: model.ErrDriverNotFound}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodGet, statusURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusNotFound, `"code":"NOT_FOUND"`)
}

func TestPostLocation_NoContent(t *testing.T) {
	uc := &fakeAvailability{}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodPost, locationURL, locationReq, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusNoContent, "")
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want none", rec.Body)
	}
	want := service.DriverLocation{Point: model.LatLng{Lat: -6.30212, Lng: 106.6419}, RecordedAt: *utcAt(9, 7, 10)}
	if uc.driverID != ct.TestUserID || uc.location.Point != want.Point || !uc.location.RecordedAt.Equal(want.RecordedAt) {
		t.Errorf("use case got %q, %+v; want the token's driver and %+v", uc.driverID, uc.location, want)
	}
}

func TestPostLocation_ZeroCoordinatesAreValid(t *testing.T) {
	uc := &fakeAvailability{}

	rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodPost, locationURL,
		`{"lat":0,"lng":0,"recorded_at":"2026-11-30T16:07:10+07:00"}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusNoContent, "")
}

func TestPostLocation_Errors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		useCaseErr error
		wantStatus int
		wantBody   string
	}{
		{"lat missing", `{"lng":106.6,"recorded_at":"2026-11-30T16:07:10+07:00"}`, nil, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`},
		{"recorded_at missing", `{"lat":-6.3,"lng":106.6}`, nil, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`},
		{"lat out of range", `{"lat":91,"lng":106.6,"recorded_at":"2026-11-30T16:07:10+07:00"}`, nil, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`},
		{"negative speed", `{"lat":-6.3,"lng":106.6,"speed_kmh":-1,"recorded_at":"2026-11-30T16:07:10+07:00"}`, nil, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`},
		{"offline", locationReq, model.ErrDriverOffline, http.StatusConflict, `"code":"DRIVER_OFFLINE"`},
		{"implausible jump", locationReq, model.ErrImplausibleLocation, http.StatusUnprocessableEntity, `"code":"IMPLAUSIBLE_LOCATION"`},
		{"too many updates", locationReq, model.ErrTooManyRequests, http.StatusTooManyRequests, `"code":"TOO_MANY_REQUESTS"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeAvailability{err: tt.useCaseErr}

			rec := ct.DoRequestWithToken(newAvailabilityRouter(uc), http.MethodPost, locationURL, tt.body, ct.ValidAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, tt.wantBody)
		})
	}
}
