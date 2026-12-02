package handler_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/handler"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	authPrefix  = apiPrefix + "/passenger/auth"
	validAccess = "valid-access-token"
	testUserID  = "p-1"
	refreshBody = `{"refresh_token":"rt_abc"}`
	loginBody   = `{"identifier":"budi@example.com","password":"S3cure-pass!"}`
	twoFABody   = `{"mfa_token":"mfa","code":"492039"}`
	verifyBody  = `{"code":"492039"}`
)

// fakeAuth is a handler.AuthUseCase returning err from every call, or canned results.
type fakeAuth struct {
	err           error
	loggedOutUser *string
}

func (f fakeAuth) Role() model.Role { return model.RolePassenger }

func (f fakeAuth) Authenticate(token string) (string, error) {
	if token != validAccess {
		return "", model.ErrUnauthorized
	}
	return testUserID, nil
}

func (f fakeAuth) StartTOTPSetup(context.Context, string) (service.TOTPSetup, error) {
	return service.TOTPSetup{OTPAuthURI: "otpauth://totp/Ryde:budi", Secret: "JBSW"}, f.err
}

func (f fakeAuth) VerifyTOTPSetup(context.Context, string, string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []string{"7KQ2-9XMA"}, nil
}

func (f fakeAuth) Login(context.Context, string, string) (service.IssuedToken, error) {
	return service.IssuedToken{Token: "mfa", ExpiresIn: service.MFATokenTTL}, f.err
}

func (f fakeAuth) LoginTwoFactor(context.Context, string, string, string) (service.Session, error) {
	return f.session(), f.err
}

func (f fakeAuth) Refresh(context.Context, string) (service.Session, error) {
	return f.session(), f.err
}

func (f fakeAuth) Logout(_ context.Context, userID, _ string) error {
	if f.loggedOutUser != nil {
		*f.loggedOutUser = userID
	}
	return f.err
}

func (f fakeAuth) session() service.Session {
	return service.Session{AccessToken: "at", RefreshToken: "rt_new", ExpiresIn: service.AccessTokenTTL,
		Account: model.AuthAccount{ID: testUserID, FullName: "Budi Santoso"}}
}

func newAuthRouter(auth handler.AuthUseCase) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler.NewAuthHandler(auth).RegisterRoutes(router.Group(authPrefix))
	return router
}

func TestAuthEndpoints_Success(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		body       string
		bearer     string
		wantStatus int
		wantBody   string
	}{
		{name: "totp setup", path: "/totp/setup", bearer: "setup", wantStatus: http.StatusOK,
			wantBody: `{"otpauth_uri":"otpauth://totp/Ryde:budi","secret":"JBSW"}`},
		{name: "totp verify has no tokens", path: "/totp/verify", body: verifyBody, bearer: "setup", wantStatus: http.StatusOK,
			wantBody: `{"status":"active","backup_codes":["7KQ2-9XMA"]}`},
		{name: "login", path: "/login", body: loginBody, wantStatus: http.StatusOK,
			wantBody: `{"mfa_token":"mfa","expires_in":300}`},
		{name: "login 2fa", path: "/login/2fa", body: twoFABody, wantStatus: http.StatusOK,
			wantBody: `{"access_token":"at","refresh_token":"rt_new","expires_in":900,` +
				`"user":{"id":"p-1","role":"PASSENGER","full_name":"Budi Santoso","profile_photo_url":null}}`},
		{name: "refresh", path: "/refresh", body: refreshBody, wantStatus: http.StatusOK,
			wantBody: `{"access_token":"at","refresh_token":"rt_new","expires_in":900}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequestWithToken(newAuthRouter(fakeAuth{}), http.MethodPost, authPrefix+tt.path, tt.body, tt.bearer)

			assertResponse(t, rec, tt.wantStatus, tt.wantBody)
		})
	}
}

func TestAuthEndpoints_ErrorEnvelope(t *testing.T) {
	lockedUntil := time.Date(2026, 11, 30, 9, 17, 0, 0, time.UTC)
	tests := []struct {
		name       string
		path       string
		body       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{name: "setup token invalid", path: "/totp/setup", err: model.ErrInvalidSetupToken,
			wantStatus: http.StatusUnauthorized, wantBody: `"code":"INVALID_SETUP_TOKEN"`},
		{name: "setup already done", path: "/totp/setup", err: model.ErrTOTPAlreadyEnabled,
			wantStatus: http.StatusConflict, wantBody: `"code":"TOTP_ALREADY_ENABLED"`},
		{name: "verify wrong code is 400", path: "/totp/verify", body: verifyBody, err: model.ErrInvalidCode,
			wantStatus: http.StatusBadRequest, wantBody: `"code":"INVALID_CODE"`},
		{name: "verify too many attempts", path: "/totp/verify", body: verifyBody, err: model.ErrTooManyAttempts,
			wantStatus: http.StatusTooManyRequests, wantBody: `"code":"TOO_MANY_ATTEMPTS"`},
		{name: "verify code not 6 digits", path: "/totp/verify", body: `{"code":"12ab"}`,
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "login invalid credentials", path: "/login", body: loginBody, err: model.ErrInvalidCredentials,
			wantStatus: http.StatusUnauthorized, wantBody: `"code":"INVALID_CREDENTIALS"`},
		{name: "login setup required carries setup token", path: "/login", body: loginBody,
			err: &model.SetupRequiredError{SetupToken: "new-setup"}, wantStatus: http.StatusForbidden,
			wantBody: `"code":"TOTP_SETUP_REQUIRED","message":"authenticator setup is not finished","setup_token":"new-setup"`},
		{name: "login locked carries WIB time", path: "/login", body: loginBody,
			err: &model.AccountLockedError{Until: lockedUntil}, wantStatus: http.StatusLocked,
			wantBody: `"locked_until":"2026-11-30T16:17:00+07:00"`},
		{name: "2fa wrong code is 401", path: "/login/2fa", body: twoFABody, err: model.ErrInvalidCode,
			wantStatus: http.StatusUnauthorized, wantBody: `"code":"INVALID_CODE"`},
		{name: "2fa mfa token expired", path: "/login/2fa", body: twoFABody, err: model.ErrMFATokenExpired,
			wantStatus: http.StatusUnauthorized, wantBody: `"code":"MFA_TOKEN_EXPIRED"`},
		{name: "2fa both codes", path: "/login/2fa", body: twoFABody, err: model.ErrInvalidInput,
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "2fa missing mfa token", path: "/login/2fa", body: `{"code":"492039"}`,
			wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "refresh revoked", path: "/refresh", body: refreshBody, err: model.ErrTokenRevoked,
			wantStatus: http.StatusUnauthorized, wantBody: `"code":"TOKEN_REVOKED"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(newAuthRouter(fakeAuth{err: tt.err}), http.MethodPost, authPrefix+tt.path, tt.body)

			assertResponse(t, rec, tt.wantStatus, tt.wantBody)
		})
	}
}

func TestLogout(t *testing.T) {
	var loggedOut string
	router := newAuthRouter(fakeAuth{loggedOutUser: &loggedOut})

	rec := doRequestWithToken(router, http.MethodPost, authPrefix+"/logout", refreshBody, validAccess)

	assertResponse(t, rec, http.StatusNoContent, "")
	if loggedOut != testUserID {
		t.Errorf("Logout got user %q, want the user from the access token %q", loggedOut, testUserID)
	}
}

func TestLogout_RequiresAccessToken(t *testing.T) {
	for _, bearer := range []string{"", "forged-token"} {
		t.Run("bearer="+bearer, func(t *testing.T) {
			rec := doRequestWithToken(newAuthRouter(fakeAuth{}), http.MethodPost, authPrefix+"/logout", refreshBody, bearer)

			assertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
		})
	}
}
