package dto

import "time"

// AvailabilityRequest is the body of PUT /api/v1/drivers/me/availability. Online is a pointer so
// that a missing field is rejected instead of read as false (going offline).
type AvailabilityRequest struct {
	Online *bool `json:"online" binding:"required"`
}

// AvailabilityResponse is the 200 body of PUT /api/v1/drivers/me/availability. Since is always set
// by the store (created_at until the first change); the pointer only mirrors model.DriverState.
type AvailabilityResponse struct {
	Online       bool    `json:"online"`
	DriverStatus string  `json:"driver_status"`
	Since        *string `json:"since"`
}

// DriverLocationRequest is the body of POST /api/v1/drivers/me/location. Lat and Lng are pointers
// so that 0 (a valid coordinate) is not taken as missing. Heading and speed_kmh are checked but not
// stored: drivers keeps only the last position.
type DriverLocationRequest struct {
	Lat        *float64  `json:"lat" binding:"required,min=-90,max=90"`
	Lng        *float64  `json:"lng" binding:"required,min=-180,max=180"`
	Heading    *int      `json:"heading" binding:"omitempty,min=0,max=360"`
	SpeedKMH   *float64  `json:"speed_kmh" binding:"omitempty,min=0"`
	RecordedAt time.Time `json:"recorded_at" binding:"required"`
}

// DriverStatusResponse is the 200 body of GET /api/v1/drivers/me/status. The offer and booking
// fields are null unless the driver status sets them (see the contract), never left out.
type DriverStatusResponse struct {
	DriverStatus   string  `json:"driver_status"`
	Since          *string `json:"since"`
	OfferID        *string `json:"offer_id"`
	OfferExpiresAt *string `json:"offer_expires_at"`
	BookingID      *string `json:"booking_id"`
	PaymentDueBy   *string `json:"payment_due_by"`
}
