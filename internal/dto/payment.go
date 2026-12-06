package dto

// CurrencyIDR is the only currency of the service; amounts are whole rupiah.
const CurrencyIDR = "IDR"

// CreatePaymentRequest is the body of POST /api/v1/bookings/{booking_id}/payment.
type CreatePaymentRequest struct {
	ReturnURL string `json:"return_url" binding:"required,uri,max=500"` // deep link the checkout returns to
}

// CreatePaymentResponse is the 201 body of POST /api/v1/bookings/{booking_id}/payment.
type CreatePaymentResponse struct {
	PaymentID   string `json:"payment_id"`
	Amount      int64  `json:"amount"`
	Currency    string `json:"currency"`
	CheckoutURL string `json:"checkout_url"`
	ExpiresAt   string `json:"expires_at"`
}
