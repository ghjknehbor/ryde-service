package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// Route prefixes. The role comes from the path, never from the body: each prefix is served by an
// AuthHandler bound to one role, and tokens issued under one prefix are rejected under the other.
const (
	PassengerAuthPrefix = "/passenger/auth"
	DriverAuthPrefix    = "/driver/auth"

	registerPath   = "/register"
	totpSetupPath  = "/totp/setup"
	totpVerifyPath = "/totp/verify"
	loginPath      = "/login"
	loginTwoFAPath = "/login/2fa"
	refreshPath    = "/refresh"
	logoutPath     = "/logout"
)

// AuthUseCase is what AuthHandler needs from service.AuthService.
type AuthUseCase interface {
	AccessTokenAuthenticator
	Role() model.Role
	StartTOTPSetup(ctx context.Context, setupToken string) (service.TOTPSetup, error)
	VerifyTOTPSetup(ctx context.Context, setupToken, code string) ([]string, error)
	Login(ctx context.Context, identifier, password string) (service.IssuedToken, error)
	LoginTwoFactor(ctx context.Context, mfaToken, code, backupCode string) (service.Session, error)
	Refresh(ctx context.Context, refreshToken string) (service.Session, error)
	Logout(ctx context.Context, userID, refreshToken string) error
}

// AuthHandler serves the role-independent auth endpoints under one role prefix.
type AuthHandler struct {
	auth AuthUseCase
}

// NewAuthHandler returns a handler for the role of auth.
func NewAuthHandler(auth AuthUseCase) *AuthHandler {
	return &AuthHandler{auth: auth}
}

// RegisterRoutes mounts the auth endpoints on rg, which must be the role prefix group
// (e.g. /api/v1/passenger/auth).
func (h *AuthHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(totpSetupPath, h.startTOTPSetup)
	rg.POST(totpVerifyPath, h.verifyTOTPSetup)
	rg.POST(loginPath, h.login)
	rg.POST(loginTwoFAPath, h.loginTwoFactor)
	rg.POST(refreshPath, h.refresh)
	rg.POST(logoutPath, RequireAccessToken(h.auth), h.logout)
}

// startTOTPSetup handles POST .../totp/setup (Bearer setup token, no body).
func (h *AuthHandler) startTOTPSetup(c *gin.Context) {
	setup, err := h.auth.StartTOTPSetup(c.Request.Context(), bearerToken(c))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.TOTPSetupResponse{OTPAuthURI: setup.OTPAuthURI, Secret: setup.Secret})
}

// verifyTOTPSetup handles POST .../totp/verify (Bearer setup token).
func (h *AuthHandler) verifyTOTPSetup(c *gin.Context) {
	var req dto.TOTPVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeBindingError(c, err)
		return
	}
	backupCodes, err := h.auth.VerifyTOTPSetup(c.Request.Context(), bearerToken(c), req.Code)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.TOTPVerifyResponse{Status: dto.StatusActive, BackupCodes: backupCodes})
}

// login handles POST .../login.
func (h *AuthHandler) login(c *gin.Context) {
	var req dto.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeBindingError(c, err)
		return
	}
	mfa, err := h.auth.Login(c.Request.Context(), req.Identifier, req.Password)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.LoginResponse{MFAToken: mfa.Token, ExpiresIn: seconds(mfa.ExpiresIn)})
}

// loginTwoFactor handles POST .../login/2fa.
func (h *AuthHandler) loginTwoFactor(c *gin.Context) {
	var req dto.LoginTwoFactorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeBindingError(c, err)
		return
	}
	session, err := h.auth.LoginTwoFactor(c.Request.Context(), req.MFAToken, req.Code, req.BackupCode)
	if errors.Is(err, model.ErrInvalidCode) {
		writeErrorWithStatus(c, err, http.StatusUnauthorized) // the login contract answers 401, setup 400
		return
	}
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.LoginTwoFactorResponse{
		TokenResponse: tokenResponse(session),
		User: dto.UserResponse{
			ID:              session.Account.ID,
			Role:            string(h.auth.Role()),
			FullName:        session.Account.FullName,
			ProfilePhotoURL: session.Account.ProfilePhotoURL,
		},
	})
}

// refresh handles POST .../refresh (public: the refresh token is the credential).
func (h *AuthHandler) refresh(c *gin.Context) {
	var req dto.RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeBindingError(c, err)
		return
	}
	session, err := h.auth.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, tokenResponse(session))
}

// logout handles POST .../logout (Bearer access token).
func (h *AuthHandler) logout(c *gin.Context) {
	var req dto.LogoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeBindingError(c, err)
		return
	}
	if err := h.auth.Logout(c.Request.Context(), c.GetString(userIDKey), req.RefreshToken); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func tokenResponse(s service.Session) dto.TokenResponse {
	return dto.TokenResponse{AccessToken: s.AccessToken, RefreshToken: s.RefreshToken, ExpiresIn: seconds(s.ExpiresIn)}
}

func seconds(d time.Duration) int {
	return int(d / time.Second)
}
