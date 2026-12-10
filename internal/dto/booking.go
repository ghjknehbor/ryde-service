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

// CancelBookingRequest is the optional body of POST /api/v1/bookings/{booking_id}/cancel.
// The reason is checked against the passenger's allowed reasons in the service.
type CancelBookingRequest struct {
	Reason *string `json:"reason" binding:"omitempty,max=50"`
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

// BookingDetailResponse is the 200 body of GET /api/v1/bookings/{booking_id}.
type BookingDetailResponse struct {
	BookingID      string                    `json:"booking_id"`
	Status         string                    `json:"status"`
	Matching       MatchingResponse          `json:"matching"`
	VehicleType    string                    `json:"vehicle_type"`
	PassengerCount int                       `json:"passenger_count"`
	Pickup         PickupResponse            `json:"pickup"`
	Destination    DestinationResponse       `json:"destination"`
	Route          RouteResponse             `json:"route"` // no polyline: passenger_booking.yaml sends it by POST /bookings only
	Fare           FareResponse              `json:"fare"`
	Driver         *BookingDriverResponse    `json:"driver"` // null when the passenger may not see one
	PaymentDueBy   *string                   `json:"payment_due_by"`
	Timestamps     BookingTimestampsResponse `json:"timestamps"`
}

// PickupResponse is the stored pickup point.
type PickupResponse struct {
	PlaceID    *string `json:"place_id"`
	EntranceID *string `json:"entrance_id"` // always null: accepted on create but not stored (no column)
	Label      *string `json:"label"`
	Lat        float64 `json:"lat"`
	Lng        float64 `json:"lng"`
	Note       *string `json:"note"`
}

// DestinationResponse is the stored destination point.
type DestinationResponse struct {
	PlaceID *string `json:"place_id"`
	Label   *string `json:"label"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
}

// BookingDriverResponse is the driver of a booking. Unlike DriverCard it has a plate number,
// which is null until the booking is assigned.
type BookingDriverResponse struct {
	DriverID        string                 `json:"driver_id"`
	FirstName       string                 `json:"first_name"`
	Rating          *float64               `json:"rating"`
	ProfilePhotoURL *string                `json:"profile_photo_url"`
	ETAMin          *int                   `json:"eta_min"`
	Vehicle         BookingVehicleResponse `json:"vehicle"`
}

// BookingVehicleResponse is VehicleResponse plus the plate number.
type BookingVehicleResponse struct {
	VehicleResponse
	PlateNumber *string `json:"plate_number"`
}

// BookingTimestampsResponse holds when each step happened; each is null until it does.
type BookingTimestampsResponse struct {
	CreatedAt        string  `json:"created_at"`
	DriverAcceptedAt *string `json:"driver_accepted_at"`
	PaidAt           *string `json:"paid_at"`
	AssignedAt       *string `json:"assigned_at"`
	ArrivedAt        *string `json:"arrived_at"`
	StartedAt        *string `json:"started_at"`
	CompletedAt      *string `json:"completed_at"`
	CancelledAt      *string `json:"cancelled_at"`
}

// CancelBookingResponse is the 200 body of POST /api/v1/bookings/{booking_id}/cancel, amounts in IDR.
type CancelBookingResponse struct {
	BookingID string `json:"booking_id"`
	Status    string `json:"status"`
	Fee       int64  `json:"fee"`
	Refund    int64  `json:"refund"`
}
