package controllertest

import (
	"context"

	"ryde-service/internal/controller/auth"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// Credentials FakeAuthenticator accepts.
const (
	ValidAccess = "valid-access-token"
	TestUserID  = "p-1"
)

// FakeAuthenticator accepts ValidAccess as the token of TestUserID and rejects every other token
// with model.ErrUnauthorized, standing in for the JWT check behind middleware.RequireAccessToken.
type FakeAuthenticator struct{}

// Authenticate implements middleware.AccessTokenAuthenticator.
func (FakeAuthenticator) Authenticate(token string) (string, error) {
	if token != ValidAccess {
		return "", model.ErrUnauthorized
	}
	return TestUserID, nil
}

// LoginOnlyAuth is an auth.UseCase that answers Login; any other call panics on the nil embedded
// interface, so a test fails loudly if it reaches one. Used to prove a role controller mounts the
// shared auth endpoints under its prefix.
type LoginOnlyAuth struct{ auth.UseCase }

// LoginResponse is the body LoginOnlyAuth's Login produces through the login endpoint.
const LoginResponse = `{"mfa_token":"mfa","expires_in":300}`

// Login returns a fixed MFA token.
func (LoginOnlyAuth) Login(context.Context, string, string) (service.IssuedToken, error) {
	return service.IssuedToken{Token: "mfa", ExpiresIn: service.MFATokenTTL}, nil
}
