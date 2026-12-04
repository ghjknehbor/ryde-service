package handler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/handler"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	apiPrefix             = "/api/v1"
	passengersPath        = apiPrefix + "/passengers"
	passengerRegisterPath = apiPrefix + "/passenger/auth/register"
	validBody             = `{"email":"budi@example.com","phone":"+628123456789","full_name":"Budi",` +
		`"password":"s3cret-pass","consent_version":"2026-12"}`
)

// fakeUseCase is a hand-written handler.PassengerUseCase that returns canned results.
type fakeUseCase struct {
	passenger model.Passenger
	err       error
}

func (f fakeUseCase) Register(_ context.Context, in service.RegisterPassengerInput) (service.RegisteredPassenger, error) {
	if f.err != nil {
		return service.RegisteredPassenger{}, f.err
	}
	return service.RegisteredPassenger{
		Passenger:  model.Passenger{ID: "p-1", Email: in.Email, Phone: in.Phone, FullName: in.FullName, PasswordHash: "secret-hash"},
		SetupToken: service.IssuedToken{Token: "setup-p-1", ExpiresIn: service.SetupTokenTTL},
	}, nil
}

func (f fakeUseCase) Get(_ context.Context, _ string) (model.Passenger, error) {
	return f.passenger, f.err
}

func newTestRouter(uc handler.PassengerUseCase) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler.NewPassengerHandler(uc).RegisterRoutes(router.Group(apiPrefix))
	return router
}

func doRequest(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	return doRequestWithToken(router, method, path, body, "")
}

func doRequestWithToken(router *gin.Engine, method, path, body, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func assertResponse(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantBody string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Errorf("status = %d, want %d (body %s)", rec.Code, wantStatus, rec.Body)
	}
	if wantBody != "" && !strings.Contains(rec.Body.String(), wantBody) {
		t.Errorf("body = %s, want it to contain %s", rec.Body, wantBody)
	}
}

func TestRegisterPassenger(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		useCaseErr error
		wantStatus int
		wantBody   string
	}{
		{name: "created", body: validBody, wantStatus: http.StatusCreated,
			wantBody: `{"user_id":"p-1","role":"PASSENGER","status":"totp_setup_required","setup_token":"setup-p-1","setup_token_expires_in":900}`},
		{name: "missing password", body: `{"email":"budi@example.com","phone":"+628123456789","full_name":"Budi","consent_version":"1"}`,
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "invalid email", body: strings.Replace(validBody, "budi@example.com", "not-an-email", 1),
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "malformed json", body: `{`, wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "invalid input from service", body: validBody, useCaseErr: model.ErrInvalidInput,
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "weak password", body: validBody, useCaseErr: model.ErrWeakPassword,
			wantStatus: http.StatusBadRequest, wantBody: `"code":"WEAK_PASSWORD"`},
		{name: "email taken", body: validBody, useCaseErr: model.ErrEmailTaken,
			wantStatus: http.StatusConflict, wantBody: `"code":"EMAIL_TAKEN"`},
		{name: "phone taken", body: validBody, useCaseErr: model.ErrPhoneTaken,
			wantStatus: http.StatusConflict, wantBody: `"code":"PHONE_TAKEN"`},
		{name: "unexpected error is hidden", body: validBody, useCaseErr: errors.New("db down"),
			wantStatus: http.StatusInternalServerError, wantBody: `{"error":{"code":"INTERNAL_ERROR","message":"internal server error"}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newTestRouter(fakeUseCase{err: tt.useCaseErr})

			rec := doRequest(router, http.MethodPost, passengerRegisterPath, tt.body)

			assertResponse(t, rec, tt.wantStatus, tt.wantBody)
		})
	}
}

func TestRegisterPassenger_ResponseHidesPasswordHash(t *testing.T) {
	router := newTestRouter(fakeUseCase{})

	rec := doRequest(router, http.MethodPost, passengerRegisterPath, validBody)

	if strings.Contains(rec.Body.String(), "secret-hash") || strings.Contains(rec.Body.String(), "password") {
		t.Errorf("response leaks the password hash: %s", rec.Body)
	}
}

func TestOldCreatePassengerRouteIsGone(t *testing.T) {
	router := newTestRouter(fakeUseCase{})

	rec := doRequest(router, http.MethodPost, passengersPath, validBody)

	assertResponse(t, rec, http.StatusNotFound, "")
}

func TestGetPassenger(t *testing.T) {
	tests := []struct {
		name       string
		useCase    fakeUseCase
		wantStatus int
	}{
		{name: "found", useCase: fakeUseCase{passenger: model.Passenger{ID: "p-1"}}, wantStatus: http.StatusOK},
		{name: "not found", useCase: fakeUseCase{err: model.ErrPassengerNotFound}, wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newTestRouter(tt.useCase)

			rec := doRequest(router, http.MethodGet, passengersPath+"/p-1", "")

			assertResponse(t, rec, tt.wantStatus, "")
		})
	}
}
