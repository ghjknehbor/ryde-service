package model

import "time"

// DeviceToken is the push token of one app install (table device_tokens).
// Exactly one of PassengerID or DriverID is set.
type DeviceToken struct {
	ID          string
	PassengerID *string
	DriverID    *string
	FCMToken    string // Firebase Cloud Messaging token
	Platform    string
	CreatedAt   time.Time
	LastSeenAt  *time.Time // updated on each app start; stale tokens are removed
}

// PasswordResetCode is one hashed reset code (table password_reset_codes).
// Exactly one of PassengerID or DriverID is set.
type PasswordResetCode struct {
	ID          string
	PassengerID *string
	DriverID    *string
	CodeHash    string
	ExpiresAt   time.Time // 10 minutes after creation
	UsedAt      *time.Time
	CreatedAt   time.Time
}
