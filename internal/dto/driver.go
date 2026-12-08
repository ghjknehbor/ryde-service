package dto

import (
	"ryde-service/internal/model"
	"time"
	"uuid"
)

// RegisterDriverRequest is the body of POST /api/v1/driver/auth/register.
type RegisterDriverRequest struct {
	AccountRequest
	LicenceNumber string               `json:"licence_number" binding:"required,max=50"`
	Vehicle       VehicleRegistration  `json:"vehicle" binding:"required"`
	PayoutAccount PayoutAccountRequest `json:"payout_account" binding:"required"`
}

// VehicleRegistration is the one vehicle a driver registers with.
type VehicleRegistration struct {
	Type        string `json:"type" binding:"required,oneof=car motorbike"`
	Make        string `json:"make" binding:"required,max=60"`
	Model       string `json:"model" binding:"required,max=60"`
	Colour      string `json:"colour" binding:"required,max=30"`
	Year        int    `json:"year" binding:"required"`
	PlateNumber string `json:"plate_number" binding:"required,max=15"`
	Seats       int    `json:"seats" binding:"required,min=1"`
}

// PayoutAccountRequest is passed to the payment gateway, never stored.
type PayoutAccountRequest struct {
	BankCode          string `json:"bank_code" binding:"required,max=20"`
	AccountNumber     string `json:"account_number" binding:"required,max=34"`
	AccountHolderName string `json:"account_holder_name" binding:"required,max=150"`
}

// RegisterDriverResponse is the 201 body of driver registration.
type RegisterDriverResponse struct {
	UserID              string `json:"user_id"`
	Role                string `json:"role"`
	VehicleID           string `json:"vehicle_id"`
	Status              string `json:"status"`
	SetupToken          string `json:"setup_token"`
	SetupTokenExpiresIn int    `json:"setup_token_expires_in"`
}

// Request body of Driver Availability
type AvailabilityRequestDto struct {
	Online *bool `json:"online" binding:"required"`
}

// Response body of Driver Availability
type AvailabilityResponseDto struct {
	Online             *bool                    `json:"online"`
	DriverAvailability model.DriverAvailability `json:"driver_status"`
	Since              time.Time                `json:"since"`
}

// Request body of Location Update
type LocationUpdateRequestDto struct {
	DriverID   uuid.UUID
	Lat        float64   `json:"lat" binding:"required"`
	Long       float64   `json:"lng" binding:"required"`
	Heading    *int64    `json:"heading"`
	Speed      *float64  `json:"speed_kmh"`
	RecordedOn time.Time `json:"recorded_at" binding:"required"`
}

// Response body of Get Status
type DriverStatusResponseDto struct {
	DriverAvailability model.DriverAvailability `json:"driver_status"`
	Since              *time.Time               `json:"since"`
	OfferID            *uuid.UUID               `json:"offer_id,omitempty"`
	OfferExpiry        *time.Time               `json:"offer_expires_at,omitempty"`
	BookingID          *uuid.UUID               `json:"booking_id,omitempty"`
	PaymentDueBy       *time.Time               `json:"payment_due_by,omitempty"`
}
