// Package model holds the domain types shared by every layer
// (the Go counterpart of JPA entities, without any persistence annotations).
// Each table and enum of migrations/database.dbml has one type here. Conventions:
// IDs are strings, nullable columns are pointers, ciphertext fields end in Enc,
// money is whole rupiah in int64, and the repositories scan columns explicitly (no struct tags).
package model

import "time"

// Passenger is a customer account that requests rides (table passengers).
// The login columns (TOTP, lockout, biometric) are read through AuthAccount, not mapped here.
type Passenger struct {
	ID              string
	Email           string
	Phone           string // normalized +62
	FullName        string
	ProfilePhotoURL *string
	PasswordHash    string // Argon2id encoded hash; never sent to clients
	RatingAvg       *float64
	RatingCount     int
	ConsentVersion  string
	ConsentAt       time.Time
	LastLoginAt     *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DeletedAt       *time.Time // soft delete
}
