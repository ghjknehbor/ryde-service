// Package dto holds the HTTP request and response shapes.
// Only the handler layer uses it, so JSON and validation tags never leak into the domain model.
package dto

import (
	"time"

	"ryde-service/internal/model"
)

// CreatePassengerRequest is the body of POST /api/v1/passengers.
// The binding tags are checked by Gin's validator (go-playground/validator),
// similar to @Valid with @NotBlank in Spring. Phone format is checked by the service,
// which also accepts local forms such as 0812... and normalizes them to +62.
type CreatePassengerRequest struct {
	Email          string `json:"email" binding:"required,email,max=150"`
	Phone          string `json:"phone" binding:"required,max=30"`
	FullName       string `json:"fullName" binding:"required,max=150"`
	Password       string `json:"password" binding:"required,min=8,max=128"`
	ConsentVersion string `json:"consentVersion" binding:"required,max=20"`
}

// PassengerResponse is the public JSON representation of a passenger.
// It deliberately leaves out the password hash and other secrets.
type PassengerResponse struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Phone     string    `json:"phone"`
	FullName  string    `json:"fullName"`
	CreatedAt time.Time `json:"createdAt"`
}

// ErrorResponse is the body of every error response.
type ErrorResponse struct {
	Error string `json:"error"`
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
