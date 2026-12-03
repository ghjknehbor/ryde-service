package dto

// CreateBookingRequest is the body of POST /api/v1/bookings. The app never sends a price.
type CreateBookingRequest struct {
	Pickup         *PickupRequest      `json:"pickup" binding:"required"`
	Destination    *DestinationRequest `json:"destination" binding:"required"`
	VehicleType    string              `json:"vehicle_type" binding:"required,oneof=car motorbike"`
	PassengerCount int                 `json:"passenger_count" binding:"required,min=1"`
}

// PickupRequest is the pickup point: a place entrance or a dropped pin.
// Lat and Lng are pointers so that 0 (a valid coordinate) is not taken as missing.
type PickupRequest struct {
	PlaceID    *string  `json:"place_id" binding:"omitempty,max=255"`
	EntranceID *string  `json:"entrance_id" binding:"omitempty,max=100"` // accepted, not stored (no column)
	Label      *string  `json:"label" binding:"omitempty,max=150"`
	Lat        *float64 `json:"lat" binding:"required,min=-90,max=90"`
	Lng        *float64 `json:"lng" binding:"required,min=-180,max=180"`
	Note       *string  `json:"note" binding:"omitempty,max=200"`
}

// DestinationRequest is the destination point.
type DestinationRequest struct {
	PlaceID *string  `json:"place_id" binding:"omitempty,max=255"`
	Label   *string  `json:"label" binding:"omitempty,max=255"`
	Lat     *float64 `json:"lat" binding:"required,min=-90,max=90"`
	Lng     *float64 `json:"lng" binding:"required,min=-180,max=180"`
}

// MatchRequest is the body of POST /api/v1/bookings/{booking_id}/match.
type MatchRequest struct {
	Mode     string  `json:"mode" binding:"required,oneof=manual automatic"`
	DriverID *string `json:"driver_id" binding:"required_if=Mode manual,omitempty,uuid"`
}

// CreateBookingResponse is the 201 body of POST /api/v1/bookings.
type CreateBookingResponse struct {
	BookingID      string        `json:"booking_id"`
	Status         string        `json:"status"`
	VehicleType    string        `json:"vehicle_type"`
	PassengerCount int           `json:"passenger_count"`
	Route          RouteResponse `json:"route"`
	Fare           FareResponse  `json:"fare"`
	ExpiresAt      string        `json:"expires_at"`
}

// RouteResponse is the calculated route. Polyline is sent by POST /bookings only.
type RouteResponse struct {
	DistanceKM  float64 `json:"distance_km"`
	DurationMin int     `json:"duration_min"`
	Polyline    string  `json:"polyline,omitempty"`
}

// FareResponse is the server-calculated fare in whole rupiah.
type FareResponse struct {
	Base       int64 `json:"base"`
	Distance   int64 `json:"distance"`
	Time       int64 `json:"time"`
	BookingFee int64 `json:"booking_fee"`
	Total      int64 `json:"total"`
}

// NearbyDriversResponse is the 200 body of GET /bookings/{booking_id}/nearby-drivers.
type NearbyDriversResponse struct {
	RadiusKM int          `json:"radius_km"`
	Drivers  []DriverCard `json:"drivers"`
}

// DriverCard is a driver as shown before assignment: no plate number, no exact position.
// Rating is null for a driver without ratings yet.
type DriverCard struct {
	DriverID        string          `json:"driver_id"`
	FirstName       string          `json:"first_name"`
	Rating          *float64        `json:"rating"`
	ProfilePhotoURL *string         `json:"profile_photo_url"`
	Vehicle         VehicleResponse `json:"vehicle"`
	ETAMin          int             `json:"eta_min"`
}

// VehicleResponse is the vehicle as shown before assignment.
type VehicleResponse struct {
	Make   string `json:"make"`
	Model  string `json:"model"`
	Colour string `json:"colour"`
}

// MatchResponse is the 200 body of POST /bookings/{booking_id}/match.
type MatchResponse struct {
	BookingID     string           `json:"booking_id"`
	Status        string           `json:"status"`
	Matching      MatchingResponse `json:"matching"`
	OfferedDriver *DriverCard      `json:"offered_driver"` // manual mode only
}

// MatchingResponse is the matching state of a booking; every field is null before the first match.
type MatchingResponse struct {
	Method         *string `json:"method"`
	OfferExpiresAt *string `json:"offer_expires_at"`
	LastResult     *string `json:"last_result"`
}
