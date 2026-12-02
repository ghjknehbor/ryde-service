package model

import "time"

// Passenger seat limits per vehicle type (CHECK vehicles_seats_chk).
const (
	MaxCarSeats       = 6
	MaxMotorbikeSeats = 1
)

// Driver is a driver account (table drivers).
// The login columns (TOTP, lockout, biometric) are read through AuthAccount, not mapped here.
type Driver struct {
	ID                    string
	Email                 string
	Phone                 string // normalized +62
	FullName              string
	ProfilePhotoURL       *string // shown to the passenger after assignment
	PasswordHash          string  // Argon2id encoded hash; never sent to clients
	LicenceNumberEnc      string  // AES-GCM ciphertext
	Status                DriverStatus
	PayoutAccountRef      *string // gateway reference; no account number is stored
	Availability          DriverAvailability
	AvailabilityChangedAt *time.Time
	LastLat               *float64 // last known position; live matching uses the Redis geo index
	LastLng               *float64
	LastSeenAt            *time.Time // available or offered drivers go offline after 2 min without an update
	RatingAvg             *float64
	RatingCount           int
	ConsentVersion        string
	ConsentAt             time.Time
	LastLoginAt           *time.Time
	CreatedAt             time.Time
	UpdatedAt             time.Time
	DeletedAt             *time.Time // soft delete
}

// Vehicle is the one vehicle of a driver (table vehicles).
type Vehicle struct {
	ID          string
	DriverID    string
	Type        VehicleType
	Make        string
	Model       string
	Colour      string
	Year        int
	PlateNumber string // upper case, single spaces, e.g. "B 1234 XYZ"
	Seats       int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
