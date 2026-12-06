package dto

// MidtransNotificationRequest is the part of a Midtrans HTTP notification
// (POST /api/v1/webhooks/payments/midtrans) the service reads. Midtrans sends amounts and codes as
// strings ("55600.00", "200"); other fields of its body are ignored.
type MidtransNotificationRequest struct {
	TransactionID     string `json:"transaction_id" binding:"required,max=100"`
	OrderID           string `json:"order_id" binding:"required,max=50"`
	StatusCode        string `json:"status_code" binding:"required,max=10"`
	GrossAmount       string `json:"gross_amount" binding:"required,max=30"`
	SignatureKey      string `json:"signature_key" binding:"required,max=256"`
	TransactionStatus string `json:"transaction_status" binding:"required,max=30"`
	FraudStatus       string `json:"fraud_status" binding:"max=30"`
	PaymentType       string `json:"payment_type" binding:"max=30"`
}

// PaymentWebhookResponse is the 200 body of the payment webhook, also for duplicate events.
type PaymentWebhookResponse struct {
	Received bool `json:"received"`
}
