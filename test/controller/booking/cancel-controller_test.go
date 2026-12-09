package booking_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/booking"
	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const (
	bookingID      = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	cancelURL      = ct.APIPrefix + "/bookings/" + bookingID + "/cancel"
	passengerToken = "passenger-token"
	driverToken    = "driver-token"
	passengerID    = "p-1"
	driverID       = "d-1"
)

// roleAuth accepts one token for one account of one role, standing in for service.AuthService.
type roleAuth struct {
	token, userID string
	role          model.Role
}

func (a roleAuth) Authenticate(token string) (string, error) {
	if token != a.token {
		return "", model.ErrUnauthorized
	}
	return a.userID, nil
}

func (a roleAuth) Role() model.Role { return a.role }

// fakePassengerCancel is a booking.PassengerCanceller recording its calls.
type fakePassengerCancel struct {
	err             error
	calls           int
	userID, booking string
	reason          *string
}

func (f *fakePassengerCancel) Cancel(_ context.Context, userID, bookingID string, reason *string) (model.CancelResult, error) {
	f.calls, f.userID, f.booking, f.reason = f.calls+1, userID, bookingID, reason
	return model.CancelResult{BookingID: bookingID, Status: model.BookingStatusCancelled, Fee: 5000, Refund: 50600}, f.err
}

// fakeDriverCancel is a booking.DriverCanceller recording its calls.
type fakeDriverCancel struct {
	err             error
	calls           int
	userID, booking string
	reason          *string
}

func (f *fakeDriverCancel) Cancel(_ context.Context, userID, bookingID string, reason *string) (model.DriverCancelResult, error) {
	f.calls, f.userID, f.booking, f.reason = f.calls+1, userID, bookingID, reason
	return model.DriverCancelResult{BookingID: bookingID, Status: model.BookingStatusOffering, Rematching: true,
		DriverAvailability: model.DriverAvailabilityAvailable}, f.err
}

func newCancelRouter(p *fakePassengerCancel, d *fakeDriverCancel) *gin.Engine {
	router := ct.NewRouter()
	booking.NewCancelController(p, d,
		roleAuth{token: passengerToken, userID: passengerID, role: model.RolePassenger},
		roleAuth{token: driverToken, userID: driverID, role: model.RoleDriver},
	).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestCancel_RequiresAToken(t *testing.T) {
	p, d := &fakePassengerCancel{}, &fakeDriverCancel{}

	for _, token := range []string{"", "wrong"} {
		rec := ct.DoRequestWithToken(newCancelRouter(p, d), http.MethodPost, cancelURL, "", token)
		ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
	}
	if p.calls+d.calls != 0 {
		t.Errorf("use cases called %d times, want 0", p.calls+d.calls)
	}
}

func TestCancel_PassengerWithoutBody(t *testing.T) {
	p, d := &fakePassengerCancel{}, &fakeDriverCancel{}

	rec := ct.DoRequestWithToken(newCancelRouter(p, d), http.MethodPost, cancelURL, "", passengerToken)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"`+bookingID+`","status":"cancelled","fee":5000,"refund":50600}`)
	if p.userID != passengerID || p.booking != bookingID || p.reason != nil || d.calls != 0 {
		t.Errorf("passenger got %s, %s, reason %v; driver calls %d", p.userID, p.booking, p.reason, d.calls)
	}
}

func TestCancel_PassengerPassesReason(t *testing.T) {
	p := &fakePassengerCancel{}

	rec := ct.DoRequestWithToken(newCancelRouter(p, &fakeDriverCancel{}), http.MethodPost, cancelURL,
		`{"reason":"unsafe_situation"}`, passengerToken)

	ct.AssertResponse(t, rec, http.StatusOK, `"status":"cancelled"`)
	if p.reason == nil || *p.reason != "unsafe_situation" {
		t.Errorf("reason = %v, want unsafe_situation", p.reason)
	}
}

func TestCancel_DriverGetsTheDriverResponse(t *testing.T) {
	p, d := &fakePassengerCancel{}, &fakeDriverCancel{}

	rec := ct.DoRequestWithToken(newCancelRouter(p, d), http.MethodPost, cancelURL, `{"reason":"vehicle_problem"}`, driverToken)

	ct.AssertResponse(t, rec, http.StatusOK,
		`{"booking_id":"`+bookingID+`","status":"offering","rematching":true,"driver_status":"available"}`)
	if d.userID != driverID || d.reason == nil || *d.reason != "vehicle_problem" || p.calls != 0 {
		t.Errorf("driver got %s, reason %v; passenger calls %d", d.userID, d.reason, p.calls)
	}
}

func TestCancel_DriverWithoutBodyReachesTheService(t *testing.T) {
	d := &fakeDriverCancel{err: model.ErrReasonRequired}

	rec := ct.DoRequestWithToken(newCancelRouter(&fakePassengerCancel{}, d), http.MethodPost, cancelURL, "", driverToken)

	ct.AssertResponse(t, rec, http.StatusBadRequest, `"code":"REASON_REQUIRED"`)
	if d.reason != nil {
		t.Errorf("reason = %v, want none", *d.reason)
	}
}

func TestCancel_NoShowTooEarlyCarriesTheTime(t *testing.T) {
	from := time.Date(2026, 11, 30, 9, 14, 30, 0, time.UTC)
	d := &fakeDriverCancel{err: &model.NoShowTooEarlyError{AllowedFrom: from}}

	rec := ct.DoRequestWithToken(newCancelRouter(&fakePassengerCancel{}, d), http.MethodPost, cancelURL,
		`{"reason":"passenger_no_show"}`, driverToken)

	ct.AssertResponse(t, rec, http.StatusUnprocessableEntity, `"code":"NO_SHOW_TOO_EARLY"`)
	ct.AssertResponse(t, rec, http.StatusUnprocessableEntity, `"no_show_allowed_from":"2026-11-30T16:14:30+07:00"`)
}

func TestCancel_Errors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not found", model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{"trip started", model.ErrCannotCancelInTrip, http.StatusConflict, "CANNOT_CANCEL_IN_TRIP"},
		{"ended", model.ErrInvalidStatus, http.StatusConflict, "INVALID_STATUS"},
		{"bad reason", model.ErrInvalidInput, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"unexpected", errors.New("db down"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newCancelRouter(&fakePassengerCancel{err: tt.err}, &fakeDriverCancel{err: tt.err})
			for _, token := range []string{passengerToken, driverToken} {
				rec := ct.DoRequestWithToken(router, http.MethodPost, cancelURL, `{"reason":"vehicle_problem"}`, token)
				ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
			}
		})
	}
}

func TestCancel_BindingErrors(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"not JSON", `{"reason":`, `"code":"VALIDATION_ERROR"`},
		{"reason not a string", `{"reason":5}`, `"code":"VALIDATION_ERROR"`},
		{"reason too long", `{"reason":"` + strings.Repeat("x", 51) + `"}`, "reason fails max=50"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, d := &fakePassengerCancel{}, &fakeDriverCancel{}

			for _, token := range []string{passengerToken, driverToken} {
				rec := ct.DoRequestWithToken(newCancelRouter(p, d), http.MethodPost, cancelURL, tt.body, token)
				ct.AssertResponse(t, rec, http.StatusBadRequest, tt.want)
			}
			if p.calls+d.calls != 0 {
				t.Errorf("use cases called %d times, want 0", p.calls+d.calls)
			}
		})
	}
}
