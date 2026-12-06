package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// orderIDSeparator joins a booking ID and the attempt number in a gateway order ID.
const orderIDSeparator = "-"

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

// PaymentPrepare asks to (re)open the payment of a passenger's booking at Now.
type PaymentPrepare struct {
	BookingID   string
	PassengerID string
	Gateway     PaymentGateway
	Now         time.Time
}

// PaymentAttempt is the pending payment row of one checkout attempt and when it must be paid by.
type PaymentAttempt struct {
	Payment Payment // GatewayRef holds the gateway order ID of this attempt
	DueBy   time.Time
}

// Checkout is a payment attempt with its hosted checkout page.
type Checkout struct {
	PaymentID   string
	Amount      int64
	CheckoutURL string
	ExpiresAt   time.Time
}

// NextOrderID returns the gateway order ID of the next payment attempt of a booking:
// "<booking ID>-<attempt>", attempt 1 when there was none before. A gateway accepts an order ID
// only once, and a booking can need several checkouts (payment timeout, then another driver).
// A previous order ID of another shape is an error: starting over at 1 would reuse an order ID
// the gateway already took, and every later checkout of the booking would fail.
func NextOrderID(bookingID string, previous *string) (string, error) {
	attempt := 1
	if previous != nil {
		prefix := bookingID + orderIDSeparator
		n, err := strconv.Atoi(strings.TrimPrefix(*previous, prefix))
		if !strings.HasPrefix(*previous, prefix) || err != nil || n < 1 {
			return "", fmt.Errorf("model: previous order ID %q is not %s<attempt>", *previous, prefix)
		}
		attempt = n + 1
	}
	return bookingID + orderIDSeparator + strconv.Itoa(attempt), nil
}

// BookingIDOfOrder returns the booking ID of a gateway order ID made by NextOrderID.
func BookingIDOfOrder(orderID string) string {
	if i := strings.LastIndex(orderID, orderIDSeparator); i > 0 {
		return orderID[:i]
	}
	return orderID
}

// CheckoutRequest asks the gateway for a hosted checkout page of one payment attempt.
type CheckoutRequest struct {
	OrderID       string // unique per attempt at the gateway
	Amount        int64
	FinishURL     string    // where the checkout returns to (the app's deep link)
	Start         time.Time // the expiry counts from here
	ExpiryMinutes int
}

// RefundRequest asks the gateway to send money of a paid order back.
type RefundRequest struct {
	OrderID   string
	RefundKey string // our refund ID: a retry with the same key cannot refund twice
	Amount    int64
	Reason    string
}

// RefundJob is a pending refund with what the gateway needs to send it.
type RefundJob struct {
	RefundID string
	OrderID  string // the gateway order ID of the paid payment
	Amount   int64
	Reason   string
}

// Refund reasons (refunds.reason, varchar).
const (
	RefundReasonNoDriver        = "no_driver"        // paid booking ended without a driver
	RefundReasonPassengerCancel = "passenger_cancel" // passenger cancelled a paid booking
	RefundReasonDriverCancel    = "driver_cancel"    // driver cancelled a paid booking
	RefundReasonBookingClosed   = "booking_closed"   // payment arrived after the booking had ended
)

// Refund is a full or partial refund of a payment (table refunds).
type Refund struct {
	ID         string
	PaymentID  string
	Amount     int64
	Reason     string // one of the RefundReason constants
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
