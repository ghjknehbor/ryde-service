// Package dto holds the HTTP request and response shapes.
// Only the HTTP layer (controller, httperror) uses it, so JSON and validation tags never leak into
// the domain model. time.go formats times in WIB, as the contracts do.
package dto

import (
	"time"

	"ryde-service/internal/model"
)

// RegisterPassengerRequest is the body of POST /api/v1/passenger/auth/register.
// The binding tags are checked by Gin's validator (go-playground/validator),
// similar to @Valid with @NotBlank in Spring. Phone format and the common-password rule are checked
// by the service, which also accepts local phone forms such as 0812... and normalizes them to +62.
type RegisterPassengerRequest struct {
	AccountRequest
}

// AccountRequest holds the fields every registration has, passenger or driver.
// Embedded without a JSON name, so its fields sit at the top level of the body.
type AccountRequest struct {
	Email          string `json:"email" binding:"required,email,max=150"`
	Phone          string `json:"phone" binding:"required,max=30"`
	FullName       string `json:"full_name" binding:"required,max=150"`
	Password       string `json:"password" binding:"required,max=128"`
	ConsentVersion string `json:"consent_version" binding:"required,max=20"`
}

// RegisterPassengerResponse is the 201 body of passenger registration.
type RegisterPassengerResponse struct {
	UserID              string `json:"user_id"`
	Role                string `json:"role"`
	Status              string `json:"status"`
	SetupToken          string `json:"setup_token"`
	SetupTokenExpiresIn int    `json:"setup_token_expires_in"`
}

// PassengerResponse is the public JSON representation of a passenger (GET /passengers/:id).
// It deliberately leaves out the password hash and other secrets.
type PassengerResponse struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Phone     string    `json:"phone"`
	FullName  string    `json:"fullName"`
	CreatedAt time.Time `json:"createdAt"`
}

// NewPassengerResponse maps the domain model to its JSON representation.
func NewPassengerResponse(p model.Passenger) PassengerResponse {
	return PassengerResponse{
		ID:        p.ID,
		Email:     p.Email,
		Phone:     p.Phone,
		FullName:  p.FullName,
		CreatedAt: p.CreatedAt,
	}
}
