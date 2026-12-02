package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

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
// (401 UNAUTHORIZED) and stores the account ID in the Gin context for the handler.
func RequireAccessToken(auth AccessTokenAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, err := auth.Authenticate(bearerToken(c))
		if err != nil {
			writeError(c, model.ErrUnauthorized)
			return
		}
		c.Set(userIDKey, userID)
		c.Next()
	}
}

// bearerToken returns the token of an "Authorization: Bearer <token>" header, or "".
func bearerToken(c *gin.Context) string {
	header := c.GetHeader(authorizationHeader)
	if len(header) < len(bearerPrefix) || !strings.EqualFold(header[:len(bearerPrefix)], bearerPrefix) {
		return ""
	}
	return strings.TrimSpace(header[len(bearerPrefix):])
}

// LimitRequestBody caps the request body at maxBytes. Reading past the cap fails, which the
// handlers answer as a malformed body, so a huge body cannot tie up memory.
func LimitRequestBody(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
