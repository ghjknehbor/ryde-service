// Package model holds the domain types shared by every layer
// (the Go counterpart of JPA entities, without any persistence annotations).
package model

import "time"

// Passenger is a customer account that requests rides (table passengers).
// Only the columns the service uses so far are mapped; add fields as features need them.
type Passenger struct {
	ID             string
	Email          string
	Phone          string // normalized +62
	FullName       string
	PasswordHash   string // Argon2id encoded hash; never sent to clients
	ConsentVersion string
	ConsentAt      time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
