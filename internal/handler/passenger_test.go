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
	apiPrefix      = "/api/v1"
	passengersPath = apiPrefix + "/passengers"
	validBody      = `{"email":"budi@example.com","phone":"+628123456789","fullName":"Budi",` +
		`"password":"s3cret-pass","consentVersion":"2026-12"}`
)

// fakeUseCase is a hand-written handler.PassengerUseCase that returns canned results.
type fakeUseCase struct {
	passenger model.Passenger
	err       error
}

func (f fakeUseCase) Register(_ context.Context, in service.RegisterPassengerInput) (model.Passenger, error) {
	if f.err != nil {
		return model.Passenger{}, f.err
	}
	return model.Passenger{ID: "p-1", Email: in.Email, Phone: in.Phone, FullName: in.FullName, PasswordHash: "secret-hash"}, nil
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
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestCreatePassenger(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		useCaseErr error
		wantStatus int
		wantBody   string
	}{
		{name: "created", body: validBody, wantStatus: http.StatusCreated, wantBody: `"id":"p-1"`},
		{name: "missing password", body: `{"email":"budi@example.com","phone":"+628123456789","fullName":"Budi","consentVersion":"1"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid email", body: strings.Replace(validBody, "budi@example.com", "not-an-email", 1), wantStatus: http.StatusBadRequest},
		{name: "malformed json", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "invalid input from service", body: validBody, useCaseErr: model.ErrInvalidInput, wantStatus: http.StatusBadRequest},
		{name: "email taken", body: validBody, useCaseErr: model.ErrEmailTaken, wantStatus: http.StatusConflict},
		{name: "phone taken", body: validBody, useCaseErr: model.ErrPhoneTaken, wantStatus: http.StatusConflict},
		{
			name:       "unexpected error is hidden",
			body:       validBody,
			useCaseErr: errors.New("db down"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   `"error":"internal server error"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newTestRouter(fakeUseCase{err: tt.useCaseErr})

			rec := doRequest(router, http.MethodPost, passengersPath, tt.body)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body = %s, want it to contain %s", rec.Body, tt.wantBody)
			}
		})
	}
}

func TestCreatePassenger_ResponseHidesPasswordHash(t *testing.T) {
	router := newTestRouter(fakeUseCase{})

	rec := doRequest(router, http.MethodPost, passengersPath, validBody)

	if strings.Contains(rec.Body.String(), "secret-hash") || strings.Contains(rec.Body.String(), "password") {
		t.Errorf("response leaks the password hash: %s", rec.Body)
	}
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

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body)
			}
		})
	}
}
