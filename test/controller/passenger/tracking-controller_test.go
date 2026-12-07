package passenger_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
	ct "ryde-service/test/controller/controllertest"
)

const (
	trackingURL          = bookingsPath + "/" + bookingID + "/tracking"
	passengerLocationURL = bookingsPath + "/" + bookingID + "/passenger-location"
	passengerLocationReq = `{"lat":-6.30461,"lng":106.64389,"accuracy_m":12,"recorded_at":"2026-11-30T16:08:40+07:00"}`
)

// fakeTracking is a passenger.TrackingUseCase returning a canned view or err.
type fakeTracking struct {
	view        service.TrackingView
	err         error
	calls       int
	passengerID string
	bookingID   string
	location    model.PassengerLocation
}

func (f *fakeTracking) Tracking(_ context.Context, passengerID, bookingID string) (service.TrackingView, error) {
	f.calls++
	f.passengerID, f.bookingID = passengerID, bookingID
	return f.view, f.err
}

func (f *fakeTracking) SharePassengerLocation(_ context.Context, passengerID, bookingID string, in model.PassengerLocation) error {
	f.calls++
	f.passengerID, f.bookingID, f.location = passengerID, bookingID, in
	return f.err
}

func newTrackingRouter(uc passenger.TrackingUseCase) *gin.Engine {
	router := ct.NewRouter()
	passenger.NewTrackingController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

// contractTrackingView is the example of TrackingResponseDto in the contract.
func contractTrackingView() service.TrackingView {
	rating, photo, plate := 4.8, "https://storage.ryde.example/d/3f1b.jpg", "B 1234 XYZ"
	seenAt := time.Date(2026, 11, 30, 9, 7, 12, 0, time.UTC)
	eta := 3
	return service.TrackingView{
		Booking: model.Booking{ID: bookingID, Status: model.BookingStatusAssigned},
		Driver: &model.TrackingDriver{
			BookingDriver: model.BookingDriver{FullName: "Andi Wijaya", RatingAvg: &rating, ProfilePhotoURL: &photo,
				VehicleMake: "Toyota", VehicleModel: "Avanza", VehicleColour: "Silver", PlateNumber: &plate},
			Position:   &model.LatLng{Lat: -6.30212, Lng: 106.6419},
			PositionAt: &seenAt,
		},
		ETAMin: &eta,
	}
}

func TestGetTracking_OK(t *testing.T) {
	uc := &fakeTracking{view: contractTrackingView()}

	rec := ct.DoRequestWithToken(newTrackingRouter(uc), http.MethodGet, trackingURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","status":"assigned",`+
		`"eta_min":3,"driver_location":{"lat":-6.30212,"lng":106.6419,"heading":null,"updated_at":"2026-11-30T16:07:12+07:00"},`+
		`"driver":{"first_name":"Andi","rating":4.8,"profile_photo_url":"https://storage.ryde.example/d/3f1b.jpg",`+
		`"vehicle":{"make":"Toyota","model":"Avanza","colour":"Silver","plate_number":"B 1234 XYZ"}}}`)
	if uc.passengerID != testUserID || uc.bookingID != bookingID {
		t.Errorf("use case got %s, %s; want the caller and the path booking", uc.passengerID, uc.bookingID)
	}
}

func TestGetTracking_UnknownPositionLeavesFieldsOut(t *testing.T) {
	view := contractTrackingView()
	view.Driver.Position, view.Driver.PositionAt, view.ETAMin = nil, nil, nil

	rec := ct.DoRequestWithToken(newTrackingRouter(&fakeTracking{view: view}), http.MethodGet, trackingURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","status":"assigned","driver":{`)
}

func TestGetTracking_Errors(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{model.ErrTrackingClosed, http.StatusConflict, "TRACKING_CLOSED"},
		{model.ErrInvalidStatus, http.StatusConflict, "INVALID_STATUS"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			rec := ct.DoRequestWithToken(newTrackingRouter(&fakeTracking{err: tt.err}), http.MethodGet, trackingURL, "", validAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
		})
	}
}

func TestTrackingRoutes_RequireAccessToken(t *testing.T) {
	for _, r := range []struct{ method, url, body string }{
		{http.MethodGet, trackingURL, ""},
		{http.MethodPost, passengerLocationURL, passengerLocationReq},
	} {
		t.Run(r.method, func(t *testing.T) {
			uc := &fakeTracking{}

			rec := ct.DoRequestWithToken(newTrackingRouter(uc), r.method, r.url, r.body, "wrong-token")

			ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
			if uc.calls != 0 {
				t.Errorf("use case called %d times, want 0", uc.calls)
			}
		})
	}
}

func TestSharePassengerLocation_NoContent(t *testing.T) {
	uc := &fakeTracking{}

	rec := ct.DoRequestWithToken(newTrackingRouter(uc), http.MethodPost, passengerLocationURL, passengerLocationReq, validAccess)

	ct.AssertResponse(t, rec, http.StatusNoContent, "")
	if rec.Body.Len() != 0 {
		t.Errorf("body = %s, want none", rec.Body)
	}
	got := uc.location
	wantRecorded := time.Date(2026, 11, 30, 9, 8, 40, 0, time.UTC)
	if got.Point != (model.LatLng{Lat: -6.30461, Lng: 106.64389}) || got.AccuracyM == nil || *got.AccuracyM != 12 ||
		!got.RecordedAt.Equal(wantRecorded) {
		t.Errorf("use case got %+v", got)
	}
	if uc.passengerID != testUserID || uc.bookingID != bookingID {
		t.Errorf("use case got %s, %s; want the caller and the path booking", uc.passengerID, uc.bookingID)
	}
}

func TestSharePassengerLocation_AccuracyIsOptional(t *testing.T) {
	uc := &fakeTracking{}
	body := `{"lat":0,"lng":0,"recorded_at":"2026-11-30T16:08:40+07:00"}`

	rec := ct.DoRequestWithToken(newTrackingRouter(uc), http.MethodPost, passengerLocationURL, body, validAccess)

	ct.AssertResponse(t, rec, http.StatusNoContent, "")
	if uc.location.AccuracyM != nil {
		t.Errorf("accuracy = %v, want nil", *uc.location.AccuracyM)
	}
}

func TestSharePassengerLocation_Errors(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{model.ErrLocationSharingClosed, http.StatusConflict, "LOCATION_SHARING_CLOSED"},
		{model.ErrImplausibleLocation, http.StatusUnprocessableEntity, "IMPLAUSIBLE_LOCATION"},
		{model.ErrTooManyRequests, http.StatusTooManyRequests, "TOO_MANY_REQUESTS"},
		{model.ErrInvalidInput, http.StatusBadRequest, "VALIDATION_ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			rec := ct.DoRequestWithToken(newTrackingRouter(&fakeTracking{err: tt.err}), http.MethodPost,
				passengerLocationURL, passengerLocationReq, validAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
		})
	}
}

func TestSharePassengerLocation_BindingErrors(t *testing.T) {
	const recorded = `"recorded_at":"2026-11-30T16:08:40+07:00"`
	tests := []struct {
		name     string
		body     string
		wantBody string
	}{
		{"missing lat", `{"lng":106.6,` + recorded + `}`, "lat fails required"},
		{"lat out of range", `{"lat":-91,"lng":106.6,` + recorded + `}`, "lat fails min=-90"},
		{"lng out of range", `{"lat":-6.3,"lng":181,` + recorded + `}`, "lng fails max=180"},
		{"negative accuracy", `{"lat":-6.3,"lng":106.6,"accuracy_m":-1,` + recorded + `}`, "accuracy_m fails min=0"},
		{"accuracy over the column", `{"lat":-6.3,"lng":106.6,"accuracy_m":100000,` + recorded + `}`, "accuracy_m fails max=99999.9"},
		{"missing recorded_at", `{"lat":-6.3,"lng":106.6}`, "recorded_at fails required"},
		{"recorded_at not a time", `{"lat":-6.3,"lng":106.6,"recorded_at":"yesterday"}`, `"code":"VALIDATION_ERROR"`},
		{"not JSON", `{`, `"code":"VALIDATION_ERROR"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeTracking{}

			rec := ct.DoRequestWithToken(newTrackingRouter(uc), http.MethodPost, passengerLocationURL, tt.body, validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, tt.wantBody)
			if uc.calls != 0 {
				t.Errorf("use case called %d times, want 0", uc.calls)
			}
		})
	}
}
