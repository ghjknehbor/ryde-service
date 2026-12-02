package model

import "time"

// Role is the kind of account. It decides the table, the route prefix and the JWT "role" claim.
type Role string

// The two account roles. Passengers and drivers are separate accounts in separate tables:
// someone who wants to drive registers again as a driver.
const (
	RolePassenger Role = "PASSENGER"
	RoleDriver    Role = "DRIVER"
)

// AuthAccount is the part of a passenger or driver row the auth flow needs.
// Passenger and driver share these columns, so one auth service serves both roles.
type AuthAccount struct {
	ID                 string
	Role               Role
	Email              string
	Phone              string
	FullName           string
	ProfilePhotoURL    *string
	PasswordHash       string
	TOTPSecretEnc      *string    // AES-GCM ciphertext; set at setup start, before it is enabled
	TOTPEnabledAt      *time.Time // nil until the first code was verified
	FailedLoginCount   int
	LockedUntil        *time.Time
	TOTPFailedAttempts int    // wrong codes during setup verification
	TOTPLastUsedStep   *int64 // last accepted TOTP time step; older or equal steps are replays
}

// TOTPEnabled reports whether the authenticator setup is finished.
func (a AuthAccount) TOTPEnabled() bool {
	return a.TOTPEnabledAt != nil
}

// LockedAt reports whether the account is locked at time now.
func (a AuthAccount) LockedAt(now time.Time) bool {
	return a.LockedUntil != nil && a.LockedUntil.After(now)
}

// BackupCode is one stored backup code hash.
type BackupCode struct {
	ID       string
	CodeHash string // Argon2id hash of the normalized code
}

// RefreshToken is one stored refresh token (only its SHA-256 hash is kept).
type RefreshToken struct {
	ID        string
	UserID    string
	ExpiresAt time.Time
	RevokedAt *time.Time
}
