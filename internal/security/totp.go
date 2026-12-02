package security

import (
	"crypto/subtle"
	"fmt"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

// TOTP parameters compatible with Google Authenticator: SHA-1, 6 digits, 30-second period.
// skewSteps accepts the previous and the next code too, so a phone clock a few seconds off still works.
const (
	totpIssuer     = "Ryde"
	totpPeriodSecs = 30
	totpSecretSize = 20 // 160 bits, the size RFC 4226 recommends
	totpSkewSteps  = 1
)

var totpOpts = totp.ValidateOpts{
	Period:    totpPeriodSecs,
	Digits:    otp.DigitsSix,
	Algorithm: otp.AlgorithmSHA1,
}

// TOTPEnrollment is a new authenticator secret and the otpauth:// URI the app opens.
type TOTPEnrollment struct {
	Secret string // base32, shown to the user as text
	URI    string // otpauth://totp/Ryde:<account>?secret=...&issuer=Ryde
}

// TOTP generates and checks time-based one-time passwords (RFC 6238).
type TOTP struct{}

// NewTOTP returns a TOTP helper with the Google Authenticator parameters.
func NewTOTP() *TOTP {
	return &TOTP{}
}

// Generate creates a random secret for accountName (the user's email).
func (TOTP) Generate(accountName string) (TOTPEnrollment, error) {
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      totpIssuer,
		AccountName: accountName,
		Period:      totpPeriodSecs,
		SecretSize:  totpSecretSize,
		Digits:      totpOpts.Digits,
		Algorithm:   totpOpts.Algorithm,
	})
	if err != nil {
		return TOTPEnrollment{}, fmt.Errorf("security: generate totp secret: %w", err)
	}
	return TOTPEnrollment{Secret: key.Secret(), URI: key.URL()}, nil
}

// Validate checks code against secret at time now, allowing one step of clock skew.
// On success it returns the time step (Unix seconds / 30) of the matching code, which the caller
// stores so the same code cannot be used twice (replay protection).
func (TOTP) Validate(secret, code string, now time.Time) (step int64, ok bool) {
	for offset := -totpSkewSteps; offset <= totpSkewSteps; offset++ {
		at := now.Add(time.Duration(offset*totpPeriodSecs) * time.Second)
		want, err := totp.GenerateCodeCustom(secret, at, totpOpts)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return at.Unix() / totpPeriodSecs, true
		}
	}
	return 0, false
}

// Code returns the code for secret at time at. Used by tests and local tooling.
func (TOTP) Code(secret string, at time.Time) (string, error) {
	return totp.GenerateCodeCustom(secret, at, totpOpts)
}
