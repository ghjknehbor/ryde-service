// Package controllertest holds the HTTP helpers the controller test packages share
// (test/controller/auth, passenger, driver).
package controllertest

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// APIPrefix is the group every controller is mounted on in the real router.
const APIPrefix = "/api/v1"

// NewRouter returns a Gin engine in test mode with nothing mounted.
func NewRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	return gin.New()
}

// DoRequest sends a JSON request without a token.
func DoRequest(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	return DoRequestWithToken(router, method, path, body, "")
}

// DoRequestWithToken sends a JSON request with "Authorization: Bearer <bearer>" unless bearer is "".
func DoRequestWithToken(router *gin.Engine, method, path, body, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// AssertResponse checks the status and, when wantBody is not "", that the body contains it.
func AssertResponse(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantBody string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Errorf("status = %d, want %d (body %s)", rec.Code, wantStatus, rec.Body)
	}
	if wantBody != "" && !strings.Contains(rec.Body.String(), wantBody) {
		t.Errorf("body = %s, want it to contain %s", rec.Body, wantBody)
	}
}
