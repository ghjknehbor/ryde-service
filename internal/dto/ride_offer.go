package dto

// RejectOfferRequest is the optional body of POST /api/v1/ride-offers/{offer_id}/reject.
// The column ride_offers.reject_reason holds at most 100 characters.
type RejectOfferRequest struct {
	Reason *string `json:"reason" binding:"omitempty,max=100"`
}

// RideOfferResponse is the 200 body of GET /api/v1/drivers/me/offers/current (RideOfferDto).
type RideOfferResponse struct {
	OfferID        string                 `json:"offer_id"`
	BookingID      string                 `json:"booking_id"`
	Status         string                 `json:"status"`
	MatchMethod    *string                `json:"match_method"`
	ExpiresAt      string                 `json:"expires_at"`
	ETAToPickupMin *int                   `json:"eta_to_pickup_min"`
	Pickup         DriverPickupResponse   `json:"pickup"`
	Destination    OfferDestination       `json:"destination"`
	Route          RouteResponse          `json:"route"` // no polyline: the driver gets it from GET /drivers/me/current-booking
	Passenger      OfferPassengerResponse `json:"passenger"`
	FareTotal      int64                  `json:"fare_total"`
}

// DriverPickupResponse is the pickup point as the driver sees it. PlaceName, PhotoURL and
// PhotoAttribution are always null: bookings store no place name and no Street View pano
// (README Known gaps).
type DriverPickupResponse struct {
	Label            *string `json:"label"`
	PlaceName        *string `json:"place_name"`
	Lat              float64 `json:"lat"`
	Lng              float64 `json:"lng"`
	PhotoURL         *string `json:"photo_url"`
	PhotoAttribution *string `json:"photo_attribution"`
	Note             *string `json:"note"`
}

// OfferDestination is the destination as the driver sees it (DestinationDto of driver_trip.yaml).
type OfferDestination struct {
	Label *string `json:"label"`
	Lat   float64 `json:"lat"`
	Lng   float64 `json:"lng"`
}

// OfferPassengerResponse is the passenger as shown on an offer. Rating is null before the first rating.
type OfferPassengerResponse struct {
	FirstName      string   `json:"first_name"`
	Rating         *float64 `json:"rating"`
	PassengerCount int      `json:"passenger_count"`
}

// AcceptOfferResponse is the 200 body of POST /api/v1/ride-offers/{offer_id}/accept. DriverStatus
// is on_booking and PaymentDueBy null when the booking was already paid (README, Driver offers).
type AcceptOfferResponse struct {
	OfferID      string  `json:"offer_id"`
	Status       string  `json:"status"`
	BookingID    string  `json:"booking_id"`
	DriverStatus string  `json:"driver_status"`
	PaymentDueBy *string `json:"payment_due_by"`
}

// RejectOfferResponse is the 200 body of POST /api/v1/ride-offers/{offer_id}/reject.
type RejectOfferResponse struct {
	OfferID      string `json:"offer_id"`
	Status       string `json:"status"`
	DriverStatus string `json:"driver_status"`
}
