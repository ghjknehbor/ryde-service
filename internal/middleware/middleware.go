// Package middleware holds the Gin middleware the router and controllers put in front of
// routes: access-token authentication and the request body cap.
package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/httperror"
	"ryde-service/internal/model"
)

const (
	authorizationHeader = "Authorization"
	bearerPrefix        = "Bearer "

	// userIDKey is the Gin context key RequireAccessToken stores the account ID under.
	userIDKey = "auth.user_id"
	// roleKey is the Gin context key RequireAnyAccessToken stores the token's role under.
	roleKey = "auth.role"
)

// AccessTokenAuthenticator checks an access token and returns the account ID.
type AccessTokenAuthenticator interface {
	Authenticate(accessToken string) (string, error)
}

// RequireAccessToken rejects requests without a valid access token of the authenticator's role
// (401 UNAUTHORIZED) and stores the account ID in the Gin context; read it with UserID.
func RequireAccessToken(auth AccessTokenAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := auth.Authenticate(BearerToken(c))
		if err != nil {
			httperror.Write(c, model.ErrUnauthorized)
			return
		}
		c.Set(userIDKey, userID)
		c.Next()
	}
}

// RoleAuthenticator is an access-token check bound to one role. service.AuthService satisfies it.
type RoleAuthenticator interface {
	AccessTokenAuthenticator
	Role() model.Role
}

// RequireAnyAccessToken is RequireAccessToken for a route several roles share (e.g. POST
// /bookings/{id}/cancel): the first authenticator that accepts the token decides the account and the
// role, read them with UserID and Role. A token no authenticator accepts is 401 UNAUTHORIZED. Each
// authenticator accepts only tokens of its own role, so the order does not matter.
func RequireAnyAccessToken(auths ...RoleAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := BearerToken(c)
		for _, auth := range auths {
			userID, err := auth.Authenticate(token)
			if err != nil {
				continue
			}
			c.Set(userIDKey, userID)
			c.Set(roleKey, auth.Role())
			c.Next()
			return
		}
		httperror.Write(c, model.ErrUnauthorized)
	}
}

// UserID returns the account ID RequireAccessToken stored, or "" on a route without it.
func UserID(c *gin.Context) string {
	return c.GetString(userIDKey)
}

// Role returns the role RequireAnyAccessToken stored, or "" on a route without it.
func Role(c *gin.Context) model.Role {
	role, _ := c.Get(roleKey)
	r, _ := role.(model.Role)
	return r
}

// BearerToken returns the token of an "Authorization: Bearer <token>" header, or "".
func BearerToken(c *gin.Context) string {
	header := c.GetHeader(authorizationHeader)
	if len(header) < len(bearerPrefix) || !strings.EqualFold(header[:len(bearerPrefix)], bearerPrefix) {
		return ""
	}
	return strings.TrimSpace(header[len(bearerPrefix):])
}

// LimitRequestBody caps the request body at maxBytes, or at the cap larger names for the route
// (keyed by the route pattern, e.g. "/api/v1/passengers/me/photo"). Reading past the cap fails,
// which the controllers answer as a malformed body or a too large upload, so a huge body cannot
// tie up memory. It runs on the engine, where Gin has already matched the route.
func LimitRequestBody(maxBytes int64, larger map[string]int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := maxBytes
		if routeLimit, ok := larger[c.FullPath()]; ok {
			limit = routeLimit
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}
