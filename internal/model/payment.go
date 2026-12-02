package model

import "time"

// FareSetting holds the fare parameters for a vehicle type over a period (table fare_settings).
// Amounts are whole rupiah.
type FareSetting struct {
	ID            string
	VehicleType   VehicleType
	BaseFare      int64
	PerKM         int64
	PerMin        int64
	MinFare       int64
	BookingFee    int64
	CancelFee     int64
	CommissionPct float64 // 0-100, NUMERIC(5,2); round the rupiah result, never the percentage
	ValidFrom     time.Time
	ValidTo       *time.Time // nil = current
}

// Payment is the up-front payment of a booking (table payments). No card data is stored.
type Payment struct {
	ID         string
	BookingID  string
	Gateway    PaymentGateway
	GatewayRef *string // gateway invoice or charge ID
	Method     *string // e-wallet, virtual account, card
	Amount     int64
	Status     PaymentStatus
	PaidAt     *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// PaymentWebhookEvent is one received gateway webhook (table payment_webhook_events),
// unique per gateway and event ID so each event is processed once.
type PaymentWebhookEvent struct {
	ID          string
	Gateway     PaymentGateway
	EventID     string
	PaymentID   *string
	PayloadHash string
	SignatureOK bool
	ReceivedAt  time.Time
	ProcessedAt *time.Time
}

// Refund is a full or partial refund of a payment (table refunds).
type Refund struct {
	ID         string
	PaymentID  string
	Amount     int64
	Reason     string // no_driver, passenger_cancel, driver_cancel
	GatewayRef *string
	Status     RefundStatus
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Payout is money sent to a driver for a trip or a cancellation fee (table payouts).
type Payout struct {
	ID               string
	BookingID        string
	DriverID         string
	GrossAmount      int64
	BookingFee       int64
	CommissionAmount int64
	NetAmount        int64 // (gross - booking fee) x (1 - commission)
	GatewayRef       *string
	Status           PayoutStatus
	Attempts         int // retried 3 times, then logged for the team
	PaidAt           *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}
