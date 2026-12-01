// Package model holds the domain types shared by every layer
// (the Go counterpart of JPA entities, without any persistence annotations).
package model

import "time"

// Rider is a passenger who requests rides.
type Rider struct {
	ID        string
	Name      string
	Phone     string
	CreatedAt time.Time
}
