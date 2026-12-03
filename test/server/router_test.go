package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/handler"
	"ryde-service/internal/server"
)

// TestNewRouter_RejectsOversizedBody sends a body over the 64 KiB cap. The handler is never reached
// with the full body; reading stops at the cap and the request is answered as a validation error.
func TestNewRouter_RejectsOversizedBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := server.NewRouter(server.Handlers{
		Passenger:     handler.NewPassengerHandler(nil),
		Driver:        handler.NewDriverHandler(nil),
		Booking:       handler.NewBookingHandler(nil, nil),
		PassengerAuth: handler.NewAuthHandler(nil),
		DriverAuth:    handler.NewAuthHandler(nil),
	})
	body := `{"identifier":"` + strings.Repeat("a", 70<<10) + `","password":"x"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/passenger/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"VALIDATION_ERROR"`) {
		t.Errorf("status = %d, body %s; want 400 VALIDATION_ERROR", rec.Code, rec.Body)
	}
}
