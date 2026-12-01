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
)

const (
	apiPrefix  = "/api/v1"
	validBody  = `{"name":"Budi","phone":"+628123456789"}`
	ridersPath = apiPrefix + "/riders"
)

// fakeUseCase is a hand-written handler.RiderUseCase that returns canned results.
type fakeUseCase struct {
	rider model.Rider
	err   error
}

func (f fakeUseCase) Register(_ context.Context, name, phone string) (model.Rider, error) {
	if f.err != nil {
		return model.Rider{}, f.err
	}
	return model.Rider{ID: "r-1", Name: name, Phone: phone}, nil
}

func (f fakeUseCase) Get(_ context.Context, _ string) (model.Rider, error) {
	return f.rider, f.err
}

func newTestRouter(uc handler.RiderUseCase) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler.NewRiderHandler(uc).RegisterRoutes(router.Group(apiPrefix))
	return router
}

func doRequest(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestCreateRider(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		useCaseErr error
		wantStatus int
		wantBody   string
	}{
		{name: "created", body: validBody, wantStatus: http.StatusCreated, wantBody: `"id":"r-1"`},
		{name: "missing name", body: `{"phone":"+628123456789"}`, wantStatus: http.StatusBadRequest},
		{name: "phone not E.164", body: `{"name":"Budi","phone":"08123"}`, wantStatus: http.StatusBadRequest},
		{name: "malformed json", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "invalid input from service", body: validBody, useCaseErr: model.ErrInvalidInput, wantStatus: http.StatusBadRequest},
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

			rec := doRequest(router, http.MethodPost, ridersPath, tt.body)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body = %s, want it to contain %s", rec.Body, tt.wantBody)
			}
		})
	}
}

func TestGetRider(t *testing.T) {
	tests := []struct {
		name       string
		useCase    fakeUseCase
		wantStatus int
	}{
		{name: "found", useCase: fakeUseCase{rider: model.Rider{ID: "r-1"}}, wantStatus: http.StatusOK},
		{name: "not found", useCase: fakeUseCase{err: model.ErrRiderNotFound}, wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newTestRouter(tt.useCase)

			rec := doRequest(router, http.MethodGet, ridersPath+"/r-1", "")

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body)
			}
		})
	}
}
