package security

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// TokenType tells what a signed token may be used for. A token is accepted only
// where its type is expected, so a setup token can never act as an access token.
type TokenType string

// Token types issued by the auth flow.
const (
	TokenTypeSetup  TokenType = "setup"  // authenticator setup after registration
	TokenTypeMFA    TokenType = "mfa"    // second login step
	TokenTypeAccess TokenType = "access" // API calls
)

// MinJWTSecretLength is the smallest HS256 key accepted, in bytes: 256 bits, the size of the hash output.
const MinJWTSecretLength = 32

// Token errors. ErrTokenExpired is separate so callers can tell "too late" from "forged".
var (
	ErrTokenExpired = errors.New("security: token expired")
	ErrTokenInvalid = errors.New("security: token invalid")
	ErrWeakSecret   = fmt.Errorf("security: JWT secret must have at least %d bytes", MinJWTSecretLength)
)

// Claims is the payload of every token. Role is "PASSENGER" or "DRIVER".
type Claims struct {
	Role string    `json:"role"`
	Type TokenType `json:"typ"`
	jwt.RegisteredClaims
}

// TokenIssuer signs and parses HS256 JWTs.
type TokenIssuer struct {
	secret []byte
	now    func() time.Time
}

// NewTokenIssuer returns an issuer using secret as HMAC key. now is the clock; nil means time.Now.
func NewTokenIssuer(secret []byte, now func() time.Time) (*TokenIssuer, error) {
	if len(secret) < MinJWTSecretLength {
		return nil, ErrWeakSecret
	}
	if now == nil {
		now = time.Now
	}
	return &TokenIssuer{secret: secret, now: now}, nil
}

// Issue returns a signed token for userID with the given role, type and lifetime.
func (i *TokenIssuer) Issue(userID, role string, typ TokenType, ttl time.Duration) (string, error) {
	now := i.now()
	claims := Claims{
		Role: role,
		Type: typ,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(i.secret)
	if err != nil {
		return "", fmt.Errorf("security: sign token: %w", err)
	}
	return signed, nil
}

// Parse verifies the signature and expiry and checks that the token has the wanted type and role.
// It returns ErrTokenExpired for an expired but otherwise valid token, ErrTokenInvalid for anything else.
func (i *TokenIssuer) Parse(token string, typ TokenType, role string) (Claims, error) {
	var claims Claims
	_, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) { return i.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithTimeFunc(i.now),
		jwt.WithExpirationRequired(),
	)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return Claims{}, ErrTokenExpired
	}
	if err != nil || claims.Type != typ || claims.Role != role || claims.Subject == "" {
		return Claims{}, ErrTokenInvalid
	}
	return claims, nil
}
