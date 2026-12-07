package dto

import "time"

// PassengerLocationRequest is the body of POST /api/v1/bookings/{booking_id}/passenger-location.
// Lat and Lng are pointers so that 0 (a valid coordinate) is not taken as missing. accuracy_m is
// capped by trip_locations.accuracy_m (numeric(6,1)).
type PassengerLocationRequest struct {
	Lat        *float64  `json:"lat" binding:"required,min=-90,max=90"`
	Lng        *float64  `json:"lng" binding:"required,min=-180,max=180"`
	AccuracyM  *float64  `json:"accuracy_m" binding:"omitempty,min=0,max=99999.9"`
	RecordedAt time.Time `json:"recorded_at" binding:"required"`
}

// TrackingResponse is the 200 body of GET /api/v1/bookings/{booking_id}/tracking (and, later, the
// WebSocket message). eta_min and driver_location are left out while unknown.
type TrackingResponse struct {
	BookingID      string                  `json:"booking_id"`
	Status         string                  `json:"status"`
	ETAMin         *int                    `json:"eta_min,omitempty"`
	DriverLocation *DriverLocationResponse `json:"driver_location,omitempty"`
	Driver         *TrackingDriverResponse `json:"driver,omitempty"`
}

// DriverLocationResponse is the driver's last known position. Heading is always null until the
// driver location API stores it (plan T-13 D2).
type DriverLocationResponse struct {
	Lat       float64 `json:"lat"`
	Lng       float64 `json:"lng"`
	Heading   *int    `json:"heading"`
	UpdatedAt *string `json:"updated_at"`
}

// TrackingDriverResponse is the driver as shown while tracking, plate number included.
type TrackingDriverResponse struct {
	FirstName       string                 `json:"first_name"`
	Rating          *float64               `json:"rating"`
	ProfilePhotoURL *string                `json:"profile_photo_url"`
	Vehicle         BookingVehicleResponse `json:"vehicle"`
}
