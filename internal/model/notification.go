package model

import (
	"strconv"
	"strings"
	"time"
)

// PaymentOutcome is what a gateway notification means for our payment.
type PaymentOutcome string

// Payment outcomes of a notification.
const (
	PaymentOutcomePaid    PaymentOutcome = "paid"    // money received
	PaymentOutcomeFailed  PaymentOutcome = "failed"  // denied, cancelled or failed at the gateway
	PaymentOutcomeExpired PaymentOutcome = "expired" // the checkout ran out unpaid
	PaymentOutcomeNone    PaymentOutcome = "none"    // nothing to do (pending, refund, under review)
)

// Midtrans transaction_status and fraud_status values (docs.midtrans.com/docs/https-notification-webhooks).
const (
	midtransCapture       = "capture"
	midtransSettlement    = "settlement"
	midtransDeny          = "deny"
	midtransCancel        = "cancel"
	midtransFailure       = "failure"
	midtransExpire        = "expire"
	midtransFraudAccept   = "accept"
	gatewayAmountDecimals = "00" // Midtrans writes IDR with two zero decimals: "55600.00"
)

// MidtransOutcome maps a Midtrans transaction_status and fraud_status to a PaymentOutcome, ignoring
// case (the status API writes some, such as DANA's "PENDING", in capitals). A card capture counts as
// paid only when the fraud check accepted it (or there was none); a capture under review waits for
// its settlement or deny notification.
func MidtransOutcome(transactionStatus, fraudStatus string) PaymentOutcome {
	fraudStatus = strings.ToLower(fraudStatus)
	switch strings.ToLower(transactionStatus) {
	case midtransSettlement:
		return PaymentOutcomePaid
	case midtransCapture:
		if fraudStatus == "" || fraudStatus == midtransFraudAccept {
			return PaymentOutcomePaid
		}
	case midtransDeny, midtransCancel, midtransFailure:
		return PaymentOutcomeFailed
	case midtransExpire:
		return PaymentOutcomeExpired
	}
	return PaymentOutcomeNone
}

// ParseGatewayAmount reads a gateway amount, "55600.00" or "55600", as whole rupiah. Only that exact
// shape counts: a positive number without sign or leading zeros, and no decimals other than ".00".
// Anything else reports false, so one amount has one spelling only.
func ParseGatewayAmount(s string) (int64, bool) {
	whole, fraction, hasFraction := strings.Cut(s, ".")
	if hasFraction && fraction != gatewayAmountDecimals {
		return 0, false
	}
	if whole == "" || whole[0] < '1' || whole[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// MidtransNotification is the part of a Midtrans HTTP notification the service uses, as received
// (amounts and codes are strings), plus the SHA-256 of the raw body.
type MidtransNotification struct {
	TransactionID     string
	OrderID           string
	StatusCode        string
	GrossAmount       string
	SignatureKey      string
	TransactionStatus string
	FraudStatus       string
	PaymentType       string
	PayloadHash       string
}

// GatewayStatus is the status of an order as the gateway's status API reports it.
type GatewayStatus struct {
	Found             bool // false: the gateway does not know the order
	TransactionID     string
	TransactionStatus string
	FraudStatus       string
	GrossAmount       string
	PaymentType       string
}

// PaymentEvent is a signature-checked gateway notification, ready to be applied once.
type PaymentEvent struct {
	Gateway     PaymentGateway
	EventID     string // unique per gateway; a repeat is ignored
	OrderID     string
	BookingID   string // from the order ID; "" when the order ID holds no booking ID
	Outcome     PaymentOutcome
	Amount      int64
	AmountOK    bool    // false when the amount could not be read
	Method      *string // e.g. gopay, credit_card
	PayloadHash string  // SHA-256 of the raw body, hex
	Now         time.Time
}

// PaymentEventNote says what applying a payment event did, for the log.
type PaymentEventNote string

// What applying a payment event did. The ones that need a person are logged as errors.
const (
	NoteDuplicate         PaymentEventNote = "duplicate event, ignored"
	NoteUnknownOrder      PaymentEventNote = "no booking or payment for this order, ignored"
	NoteStaleOrder        PaymentEventNote = "event for a superseded checkout, ignored"
	NoteStaleOrderPaid    PaymentEventNote = "superseded checkout was paid: refund it by hand in the Midtrans dashboard"
	NoteAmountMismatch    PaymentEventNote = "paid amount differs from the payment: not marked paid, check by hand"
	NoteNoChange          PaymentEventNote = "nothing to change"
	NoteAlreadyPaid       PaymentEventNote = "payment already recorded"
	NotePaymentClosed     PaymentEventNote = "payment marked failed or expired"
	NoteAssigned          PaymentEventNote = "paid, booking assigned"
	NoteRematching        PaymentEventNote = "late payment, automatic offer round started"
	NoteNoDriverRefunded  PaymentEventNote = "late payment while another booking is active: no_driver, full refund"
	NotePaidWhileOffering PaymentEventNote = "paid while offering: the accepting driver is assigned directly"
	NoteRefundedClosed    PaymentEventNote = "paid after the booking ended: full refund"
)

// NeedsAttention reports whether a note asks a person to act.
func (n PaymentEventNote) NeedsAttention() bool {
	return n == NoteStaleOrderPaid || n == NoteAmountMismatch
}
