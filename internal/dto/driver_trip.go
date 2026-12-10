package dto

// TripPositionRequest is the body of POST /api/v1/bookings/{booking_id}/arrived (ArrivedRequestDto).
// Lat and Lng are pointers so that 0 (a valid coordinate) is not taken as missing.
type TripPositionRequest struct {
	Lat *float64 `json:"lat" binding:"required,min=-90,max=90"`
	Lng *float64 `json:"lng" binding:"required,min=-180,max=180"`
}

// CompleteTripRequest is the body of POST /api/v1/bookings/{booking_id}/complete. Reason is null or
// passenger_got_off_early; the service checks the value.
type CompleteTripRequest struct {
	TripPositionRequest
	Reason *string `json:"reason" binding:"omitempty,max=50"`
}

// CurrentBookingResponse is the 200 body of GET /api/v1/drivers/me/current-booking.
type CurrentBookingResponse struct {
	BookingID   string                 `json:"booking_id"`
	Status      string                 `json:"status"`
	Pickup      DriverPickupResponse   `json:"pickup"`
	Destination OfferDestination       `json:"destination"`
	Route       TripRouteResponse      `json:"route"`
	Passenger   OfferPassengerResponse `json:"passenger"`
	FareTotal   int64                  `json:"fare_total"`
	AssignedAt  *string                `json:"assigned_at"`
}

// TripRouteResponse is the booking's route, pickup to destination (TripRouteDto). Polyline is the
// route the passenger got from POST /bookings; null for bookings created before it was stored.
type TripRouteResponse struct {
	DistanceKM  float64 `json:"distance_km"`
	DurationMin int     `json:"duration_min"`
	Polyline    *string `json:"polyline"`
}

// PassengerPositionResponse is the 200 body of GET /api/v1/bookings/{booking_id}/passenger-location
// (PassengerLocationResponseDto). Every field but sharing is null while sharing is false.
type PassengerPositionResponse struct {
	Sharing           bool     `json:"sharing"`
	Lat               *float64 `json:"lat"`
	Lng               *float64 `json:"lng"`
	AccuracyM         *float64 `json:"accuracy_m"`
	DistanceToPickupM *int     `json:"distance_to_pickup_m"`
	UpdatedAt         *string  `json:"updated_at"`
}

// ArrivedResponse is the 200 body of POST /api/v1/bookings/{booking_id}/arrived.
type ArrivedResponse struct {
	BookingID         string `json:"booking_id"`
	Status            string `json:"status"`
	ArrivedAt         string `json:"arrived_at"`
	NoShowAllowedFrom string `json:"no_show_allowed_from"`
}

// StartTripResponse is the 200 body of POST /api/v1/bookings/{booking_id}/start.
type StartTripResponse struct {
	BookingID string `json:"booking_id"`
	Status    string `json:"status"`
	StartedAt string `json:"started_at"`
}

// CompleteTripResponse is the 200 body of POST /api/v1/bookings/{booking_id}/complete.
type CompleteTripResponse struct {
	BookingID   string         `json:"booking_id"`
	Status      string         `json:"status"`
	CompletedAt string         `json:"completed_at"`
	Payout      PayoutResponse `json:"payout"`
}

// PayoutResponse is the driver's payout of a trip, IDR (PayoutDto).
type PayoutResponse struct {
	GrossAmount      int64  `json:"gross_amount"`
	BookingFee       int64  `json:"booking_fee"`
	CommissionAmount int64  `json:"commission_amount"`
	NetAmount        int64  `json:"net_amount"`
	Status           string `json:"status"`
}

// DriverCancelBookingResponse is the 200 body of POST /api/v1/bookings/{booking_id}/cancel for a
// driver (CancelBookingResponseDto of driver_trip.yaml).
type DriverCancelBookingResponse struct {
	BookingID    string `json:"booking_id"`
	Status       string `json:"status"`
	Rematching   bool   `json:"rematching"`
	DriverStatus string `json:"driver_status"`
}
