package driver_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/auth"
	"ryde-service/internal/controller/driver"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
	ct "ryde-service/test/controller/controllertest"
)

const (
	driverRegisterPath = ct.APIPrefix + "/driver/auth/register"
	driverLoginPath    = ct.APIPrefix + "/driver/auth/login"
	validDriverBody    = `{"email":"andi@example.com","phone":"+6281298765432","full_name":"Andi Pratama",` +
		`"password":"Dr1ver-pass!","consent_version":"2026-11","licence_number":"1234-5678-901234",` +
		`"vehicle":{"type":"car","make":"Toyota","model":"Avanza","colour":"Silver","year":2021,"plate_number":"B 1234 XYZ","seats":6},` +
		`"payout_account":{"bank_code":"BCA","account_number":"1234567890","account_holder_name":"Andi Pratama"}}`
)

// fakeRegistration records the input it got and returns a canned result or error.
type fakeRegistration struct {
	err error
	got *service.RegisterDriverInput
}

func (f fakeRegistration) Register(_ context.Context, in service.RegisterDriverInput) (service.RegisteredDriver, error) {
	if f.got != nil {
		*f.got = in
	}
	if f.err != nil {
		return service.RegisteredDriver{}, f.err
	}
	return service.RegisteredDriver{
		Driver:     model.Driver{ID: "d-1"},
		Vehicle:    model.Vehicle{ID: "v-1"},
		SetupToken: service.IssuedToken{Token: "setup-d-1", ExpiresIn: service.SetupTokenTTL},
	}, nil
}

func newAuthRouter(registration driver.RegistrationUseCase, authUseCase auth.UseCase) *gin.Engine {
	router := ct.NewRouter()
	driver.NewAuthController(registration, authUseCase).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestRegisterDriver(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		useCaseErr error
		wantStatus int
		wantBody   string
	}{
		{name: "created", body: validDriverBody, wantStatus: http.StatusCreated,
			wantBody: `{"user_id":"d-1","role":"DRIVER","vehicle_id":"v-1","status":"totp_setup_required","setup_token":"setup-d-1","setup_token_expires_in":900}`},
		{name: "unknown vehicle type", body: strings.Replace(validDriverBody, `"type":"car"`, `"type":"truck"`, 1),
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "missing payout account", body: strings.Split(validDriverBody, `,"payout_account"`)[0] + "}",
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "binding error names the json path", body: strings.Replace(validDriverBody, `"type":"car"`, `"type":"truck"`, 1),
			wantStatus: http.StatusBadRequest, wantBody: `"message":"invalid fields: vehicle.type fails oneof=car motorbike"`},
		{name: "binding error hides embedded struct name", body: strings.Replace(validDriverBody, `"password":"Dr1ver-pass!",`, "", 1),
			wantStatus: http.StatusBadRequest, wantBody: `"message":"invalid fields: password fails required"`},
		{name: "wrong json type hides go internals", body: strings.Replace(validDriverBody, `"year":2021`, `"year":"2021"`, 1),
			wantStatus: http.StatusBadRequest, wantBody: `"message":"request body is not valid JSON or a field has the wrong type"`},
		{name: "plate taken", body: validDriverBody, useCaseErr: model.ErrPlateTaken,
			wantStatus: http.StatusConflict, wantBody: `"code":"PLATE_TAKEN"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newAuthRouter(fakeRegistration{err: tt.useCaseErr}, nil)

			rec := ct.DoRequest(router, http.MethodPost, driverRegisterPath, tt.body)

			ct.AssertResponse(t, rec, tt.wantStatus, tt.wantBody)
		})
	}
}

func TestRegisterDriver_MapsNestedFields(t *testing.T) {
	var got service.RegisterDriverInput
	router := newAuthRouter(fakeRegistration{got: &got}, nil)

	ct.DoRequest(router, http.MethodPost, driverRegisterPath, validDriverBody)

	if got.Vehicle.PlateNumber != "B 1234 XYZ" || got.Vehicle.Seats != 6 || got.PayoutAccount.BankCode != "BCA" ||
		got.LicenceNumber != "1234-5678-901234" || got.Email != "andi@example.com" {
		t.Errorf("service input = %+v, want the request fields", got)
	}
}

func TestDriverAuth_MountsSharedEndpointsUnderDriverPrefix(t *testing.T) {
	router := newAuthRouter(fakeRegistration{}, ct.LoginOnlyAuth{})

	rec := ct.DoRequest(router, http.MethodPost, driverLoginPath, `{"identifier":"andi@example.com","password":"x"}`)

	ct.AssertResponse(t, rec, http.StatusOK, ct.LoginResponse)
}
