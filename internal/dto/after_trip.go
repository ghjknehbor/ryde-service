package dto

// RatingRequest is the body of POST /api/v1/bookings/{booking_id}/rating. The ranges (stars 1-5,
// comment up to 300 characters) are checked by the service (one home, service.validateRating); the
// binding only requires stars. Stars is a pointer so that 0 reaches the range check instead of
// reading as missing.
type RatingRequest struct {
	Stars   *int    `json:"stars" binding:"required"`
	Comment *string `json:"comment"`
}

// RatingResponse is the 201 body of POST /api/v1/bookings/{booking_id}/rating.
type RatingResponse struct {
	RatingID  string `json:"rating_id"`
	BookingID string `json:"booking_id"`
	Stars     int    `json:"stars"`
	CreatedAt string `json:"created_at"`
}

// ReceiptResponse is the 200 body of GET /api/v1/bookings/{booking_id}/receipt, amounts in IDR.
// DriverFirstName and Vehicle are null when the booking was never assigned; Payment is null when
// nothing was paid.
type ReceiptResponse struct {
	BookingID        string                  `json:"booking_id"`
	Date             string                  `json:"date"`
	PickupLabel      *string                 `json:"pickup_label"`
	DestinationLabel *string                 `json:"destination_label"`
	DriverFirstName  *string                 `json:"driver_first_name"`
	Vehicle          *BookingVehicleResponse `json:"vehicle"`
	DistanceKM       float64                 `json:"distance_km"`
	DurationMin      int                     `json:"duration_min"`
	Fare             FareResponse            `json:"fare"`
	Payment          *ReceiptPaymentResponse `json:"payment"`
	Refunds          []RefundResponse        `json:"refunds"`
	TotalPaid        int64                   `json:"total_paid"`
}

// ReceiptPaymentResponse is how the booking was paid. Method is the gateway's payment type.
type ReceiptPaymentResponse struct {
	Method *string `json:"method"`
	PaidAt *string `json:"paid_at"`
}

// RefundResponse is one refund on a receipt. The contract leaves the item fields open (README G-38).
type RefundResponse struct {
	Amount    int64  `json:"amount"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
}

// BookingHistoryQuery is the query of GET /api/v1/me/bookings. The ranges and the status value are
// checked by the service (one home, service.historyQuery); the binding only parses the numbers.
// The json tags name the fields in binding errors.
type BookingHistoryQuery struct {
	Page   *int    `form:"page" json:"page"`
	Limit  *int    `form:"limit" json:"limit"`
	Status *string `form:"status" json:"status"`
}

// BookingHistoryResponse is the 200 body of GET /api/v1/me/bookings.
type BookingHistoryResponse struct {
	Page  int                          `json:"page"`
	Limit int                          `json:"limit"`
	Total int                          `json:"total"`
	Items []BookingHistoryItemResponse `json:"items"`
}

// BookingHistoryItemResponse is one booking in the history, fare in IDR.
type BookingHistoryItemResponse struct {
	BookingID        string  `json:"booking_id"`
	CreatedAt        string  `json:"created_at"`
	Status           string  `json:"status"`
	PickupLabel      *string `json:"pickup_label"`
	DestinationLabel *string `json:"destination_label"`
	FareTotal        int64   `json:"fare_total"`
}
