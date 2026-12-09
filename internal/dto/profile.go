package dto

import (
	"ryde-service/internal/model"
)

// UpdateProfileRequest is the body of PATCH /passengers/me, and the shared part of PATCH
// /drivers/me. Every field is optional: a field left out (nil) keeps its value. The service checks
// that at least one is sent and applies the rules of registration.
type UpdateProfileRequest struct {
	FullName *string `json:"full_name" binding:"omitempty,max=150"`
	Email    *string `json:"email" binding:"omitempty,email,max=150"`
	Phone    *string `json:"phone" binding:"omitempty,max=30"`
	Password *string `json:"password" binding:"omitempty,max=128"`
}

// UpdateDriverProfileRequest is the body of PATCH /drivers/me.
type UpdateDriverProfileRequest struct {
	UpdateProfileRequest
	LicenceNumber *string `json:"licence_number" binding:"omitempty,max=50"`
}

// PassengerProfileResponse is the body of the passenger profile endpoints.
type PassengerProfileResponse struct {
	ID              string   `json:"id"`
	Email           string   `json:"email"`
	Phone           string   `json:"phone"`
	FullName        string   `json:"full_name"`
	ProfilePhotoURL *string  `json:"profile_photo_url"`
	RatingAvg       *float64 `json:"rating_avg"`
	RatingCount     int      `json:"rating_count"`
	CreatedAt       string   `json:"created_at"`
}

// NewPassengerProfileResponse maps a passenger to the profile body.
func NewPassengerProfileResponse(p model.Passenger) PassengerProfileResponse {
	return PassengerProfileResponse{
		ID:              p.ID,
		Email:           p.Email,
		Phone:           p.Phone,
		FullName:        p.FullName,
		ProfilePhotoURL: p.ProfilePhotoURL,
		RatingAvg:       p.RatingAvg,
		RatingCount:     p.RatingCount,
		CreatedAt:       FormatTime(&p.CreatedAt),
	}
}

// DriverProfileResponse is the body of the driver profile endpoints. The licence number is never
// sent in full (README A5).
type DriverProfileResponse struct {
	ID                  string                 `json:"id"`
	Email               string                 `json:"email"`
	Phone               string                 `json:"phone"`
	FullName            string                 `json:"full_name"`
	ProfilePhotoURL     *string                `json:"profile_photo_url"`
	LicenceNumberLast4  string                 `json:"licence_number_last4"`
	AccountStatus       string                 `json:"account_status"`
	RatingAvg           *float64               `json:"rating_avg"`
	RatingCount         int                    `json:"rating_count"`
	PayoutAccountLinked bool                   `json:"payout_account_linked"`
	Vehicle             VehicleProfileResponse `json:"vehicle"`
	CreatedAt           string                 `json:"created_at"`
}

// VehicleProfileResponse is the driver's vehicle on the profile.
type VehicleProfileResponse struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Make        string `json:"make"`
	Model       string `json:"model"`
	Colour      string `json:"colour"`
	Year        int    `json:"year"`
	PlateNumber string `json:"plate_number"`
	Seats       int    `json:"seats"`
}
