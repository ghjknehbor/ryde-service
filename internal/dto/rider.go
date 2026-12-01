// Package dto holds the HTTP request and response shapes.
// Only the handler layer uses it, so JSON and validation tags never leak into the domain model.
package dto

import (
	"time"

	"ryde-service/internal/model"
)

// CreateRiderRequest is the body of POST /api/v1/riders.
// The binding tags are checked by Gin's validator (go-playground/validator),
// similar to @Valid with @NotBlank in Spring.
type CreateRiderRequest struct {
	Name  string `json:"name" binding:"required,min=1,max=100"`
	Phone string `json:"phone" binding:"required,e164"`
}

// RiderResponse is the JSON representation of a rider.
type RiderResponse struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Phone     string    `json:"phone"`
	CreatedAt time.Time `json:"createdAt"`
}

// ErrorResponse is the body of every error response.
type ErrorResponse struct {
	Error string `json:"error"`
}

// NewRiderResponse maps the domain model to its JSON representation.
func NewRiderResponse(r model.Rider) RiderResponse {
	return RiderResponse{
		ID:        r.ID,
		Name:      r.Name,
		Phone:     r.Phone,
		CreatedAt: r.CreatedAt,
	}
}
