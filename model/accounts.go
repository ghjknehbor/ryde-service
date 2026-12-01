package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type Driver struct {
	ID                    uuid.UUID      `db:"id"`
	Email                 string         `db:"email"`
	Phone                 string         `db:"phone"`
	FullName              string         `db:"full_name"`
	ProfilePhotoURL       *string        `db:"profile_photo_url"`
	PasswordHash          string         `db:"password_hash"`
	TOTPSecret            *string        `db:"totp_secret"`
	TOTPEnabledAt         *time.Time     `db:"totp_enabled_at"`
	BiometricPublicKey    *string        `db:"biometric_public_key"`
	BiometricRegisteredAt *time.Time     `db:"biometric_registered_at"`
	DeviceID              *string        `db:"device_id"`
	LicenceNumber         string         `db:"licence_number"`
	Status                DriverStatus   `db:"status"`
	PayoutAccountRef      *string        `db:"payout_account_ref"`
	IsOnline              bool           `db:"is_online"`
	LastLat               pgtype.Numeric `db:"last_lat"`
	LastLng               pgtype.Numeric `db:"last_lng"`
	LastSeenAt            *time.Time     `db:"last_seen_at"`
	RatingAvg             pgtype.Numeric `db:"rating_avg"`
	RatingCount           int32          `db:"rating_count"`
	FailedLoginCount      int16          `db:"failed_login_count"`
	LockedUntil           *time.Time     `db:"locked_until"`
	ConsentVersion        string         `db:"consent_version"`
	ConsentAt             time.Time      `db:"consent_at"`
	LastLoginAt           *time.Time     `db:"last_login_at"`
	CreatedAt             time.Time      `db:"created_at"`
	UpdatedAt             time.Time      `db:"updated_at"`
	DeletedAt             *time.Time     `db:"deleted_at"`
}

type Passenger struct {
	ID                    uuid.UUID      `db:"id"`
	Email                 string         `db:"email"`
	Phone                 string         `db:"phone"`
	FullName              string         `db:"full_name"`
	ProfilePhotoURL       *string        `db:"profile_photo_url"`
	PasswordHash          string         `db:"password_hash"`
	TOTPSecret            *string        `db:"totp_secret"`
	TOTPEnabledAt         *time.Time     `db:"totp_enabled_at"`
	BiometricPublicKey    *string        `db:"biometric_public_key"`
	BiometricRegisteredAt *time.Time     `db:"biometric_registered_at"`
	DeviceID              *string        `db:"device_id"`
	RatingAvg             pgtype.Numeric `db:"rating_avg"`
	RatingCount           int32          `db:"rating_count"`
	FailedLoginCount      int16          `db:"failed_login_count"`
	LockedUntil           *time.Time     `db:"locked_until"`
	ConsentVersion        string         `db:"consent_version"`
	ConsentAt             time.Time      `db:"consent_at"`
	LastLoginAt           *time.Time     `db:"last_login_at"`
	CreatedAt             time.Time      `db:"created_at"`
	UpdatedAt             time.Time      `db:"updated_at"`
	DeletedAt             *time.Time     `db:"deleted_at"`
}

type Vehicle struct {
	ID          uuid.UUID   `db:"id"`
	DriverID    uuid.UUID   `db:"driver_id"`
	VehicleType VehicleType `db:"vehicle_type"`
	Make        string      `db:"make"`
	Model       string      `db:"model"`
	Colour      string      `db:"colour"`
	Year        int16       `db:"year"`
	PlateNumber string      `db:"plate_number"`
	Seats       int16       `db:"seats"`
	CreatedAt   time.Time   `db:"created_at"`
	UpdatedAt   time.Time   `db:"updated_at"`
}

type BackupCode struct {
	ID          uuid.UUID  `db:"id"`
	PassengerID *uuid.UUID `db:"passenger_id"`
	DriverID    *uuid.UUID `db:"driver_id"`
	CodeHash    string     `db:"code_hash"`
	UsedAt      *time.Time `db:"used_at"`
	CreatedAt   time.Time  `db:"created_at"`
}

type RefreshToken struct {
	ID          uuid.UUID  `db:"id"`
	PassengerID *uuid.UUID `db:"passenger_id"`
	DriverID    *uuid.UUID `db:"driver_id"`
	TokenHash   string     `db:"token_hash"`
	DeviceID    *string    `db:"device_id"`
	ExpiresAt   time.Time  `db:"expires_at"`
	RevokedAt   *time.Time `db:"revoked_at"`
	ReplacedBy  *uuid.UUID `db:"replaced_by"`
	CreatedAt   time.Time  `db:"created_at"`
}

type DeviceToken struct {
	ID          uuid.UUID  `db:"id"`
	PassengerID *uuid.UUID `db:"passenger_id"`
	DriverID    *uuid.UUID `db:"driver_id"`
	FCMToken    string     `db:"fcm_token"`
	Platform    string     `db:"platform"`
	CreatedAt   time.Time  `db:"created_at"`
	LastSeenAt  *time.Time `db:"last_seen_at"`
}

type PasswordResetCode struct {
	ID          uuid.UUID  `db:"id"`
	PassengerID *uuid.UUID `db:"passenger_id"`
	DriverID    *uuid.UUID `db:"driver_id"`
	CodeHash    string     `db:"code_hash"`
	ExpiresAt   time.Time  `db:"expires_at"`
	UsedAt      *time.Time `db:"used_at"`
	CreatedAt   time.Time  `db:"created_at"`
}
