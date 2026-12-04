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

// UserID returns the account ID RequireAccessToken stored, or "" on a route without it.
func UserID(c *gin.Context) string {
	return c.GetString(userIDKey)
}

// BearerToken returns the token of an "Authorization: Bearer <token>" header, or "".
func BearerToken(c *gin.Context) string {
	header := c.GetHeader(authorizationHeader)
	if len(header) < len(bearerPrefix) || !strings.EqualFold(header[:len(bearerPrefix)], bearerPrefix) {
		return ""
	}
	return strings.TrimSpace(header[len(bearerPrefix):])
}

// LimitRequestBody caps the request body at maxBytes. Reading past the cap fails, which the
// controllers answer as a malformed body, so a huge body cannot tie up memory.
func LimitRequestBody(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
