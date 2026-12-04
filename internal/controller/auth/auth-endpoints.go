// Package auth holds the auth endpoints both roles share (TOTP setup, login, 2FA, refresh,
// logout). The role controllers (passenger.AuthController, driver.AuthController) mount them
// under their own prefix next to their role-specific registration.
package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// RegisterPath is the registration route under each role prefix; the role controllers serve it.
const RegisterPath = "/register"

const (
	totpSetupPath  = "/totp/setup"
	totpVerifyPath = "/totp/verify"
	loginPath      = "/login"
	loginTwoFAPath = "/login/2fa"
	refreshPath    = "/refresh"
	logoutPath     = "/logout"
)

// UseCase is what Endpoints needs from service.AuthService, bound to one role.
type UseCase interface {
	middleware.AccessTokenAuthenticator
	Role() model.Role
	StartTOTPSetup(ctx context.Context, setupToken string) (service.TOTPSetup, error)
	VerifyTOTPSetup(ctx context.Context, setupToken, code string) ([]string, error)
	Login(ctx context.Context, identifier, password string) (service.IssuedToken, error)
	LoginTwoFactor(ctx context.Context, mfaToken, code, backupCode string) (service.Session, error)
	Refresh(ctx context.Context, refreshToken string) (service.Session, error)
	Logout(ctx context.Context, userID, refreshToken string) error
}

// Endpoints serves the role-independent auth endpoints for the role of its use case. Tokens
// issued for one role are rejected by the other role's Endpoints.
type Endpoints struct {
	auth UseCase
}

// NewEndpoints returns the shared auth endpoints for the role of authUseCase.
func NewEndpoints(authUseCase UseCase) *Endpoints {
	return &Endpoints{auth: authUseCase}
}

// RegisterRoutes mounts the endpoints on rg, which must be the role prefix group
// (e.g. /api/v1/passenger/auth).
func (e *Endpoints) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(totpSetupPath, e.startTOTPSetup)
	rg.POST(totpVerifyPath, e.verifyTOTPSetup)
	rg.POST(loginPath, e.login)
	rg.POST(loginTwoFAPath, e.loginTwoFactor)
	rg.POST(refreshPath, e.refresh)
	rg.POST(logoutPath, middleware.RequireAccessToken(e.auth), e.logout)
}

// startTOTPSetup handles POST .../totp/setup (Bearer setup token, no body).
func (e *Endpoints) startTOTPSetup(c *gin.Context) {
	setup, err := e.auth.StartTOTPSetup(c.Request.Context(), middleware.BearerToken(c))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.TOTPSetupResponse{OTPAuthURI: setup.OTPAuthURI, Secret: setup.Secret})
}

// verifyTOTPSetup handles POST .../totp/verify (Bearer setup token).
func (e *Endpoints) verifyTOTPSetup(c *gin.Context) {
	var req dto.TOTPVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	backupCodes, err := e.auth.VerifyTOTPSetup(c.Request.Context(), middleware.BearerToken(c), req.Code)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.TOTPVerifyResponse{Status: dto.StatusActive, BackupCodes: backupCodes})
}

// login handles POST .../login.
func (e *Endpoints) login(c *gin.Context) {
	var req dto.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	mfa, err := e.auth.Login(c.Request.Context(), req.Identifier, req.Password)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.LoginResponse{MFAToken: mfa.Token, ExpiresIn: Seconds(mfa.ExpiresIn)})
}

// loginTwoFactor handles POST .../login/2fa.
func (e *Endpoints) loginTwoFactor(c *gin.Context) {
	var req dto.LoginTwoFactorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	session, err := e.auth.LoginTwoFactor(c.Request.Context(), req.MFAToken, req.Code, req.BackupCode)
	if errors.Is(err, model.ErrInvalidCode) {
		httperror.WriteWithStatus(c, err, http.StatusUnauthorized) // the login contract answers 401, setup 400
		return
	}
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.LoginTwoFactorResponse{
		TokenResponse: tokenResponse(session),
		User: dto.UserResponse{
			ID:              session.Account.ID,
			Role:            string(e.auth.Role()),
			FullName:        session.Account.FullName,
			ProfilePhotoURL: session.Account.ProfilePhotoURL,
		},
	})
}

// refresh handles POST .../refresh (public: the refresh token is the credential).
func (e *Endpoints) refresh(c *gin.Context) {
	var req dto.RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	session, err := e.auth.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, tokenResponse(session))
}

// logout handles POST .../logout (Bearer access token).
func (e *Endpoints) logout(c *gin.Context) {
	var req dto.LogoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	if err := e.auth.Logout(c.Request.Context(), middleware.UserID(c), req.RefreshToken); err != nil {
		httperror.Write(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func tokenResponse(s service.Session) dto.TokenResponse {
	return dto.TokenResponse{AccessToken: s.AccessToken, RefreshToken: s.RefreshToken, ExpiresIn: Seconds(s.ExpiresIn)}
}

// Seconds converts a token lifetime to the whole seconds the contracts' expires_in fields use.
func Seconds(d time.Duration) int {
	return int(d / time.Second)
}

// AccountInput maps the registration fields both roles share.
func AccountInput(req dto.AccountRequest) service.AccountInput {
	return service.AccountInput{
		Email:          req.Email,
		Phone:          req.Phone,
		FullName:       req.FullName,
		Password:       req.Password,
		ConsentVersion: req.ConsentVersion,
	}
}
