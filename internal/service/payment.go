package service

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"time"

	"ryde-service/internal/model"
)

// PaymentStore is what PaymentService needs from the data layer. repository.PaymentRepository satisfies it.
type PaymentStore interface {
	PreparePayment(ctx context.Context, req model.PaymentPrepare) (model.PaymentAttempt, error)
	ApplyPaymentEvent(ctx context.Context, ev model.PaymentEvent) (model.PaymentEventNote, error)
}

// PaymentGateway is the payment provider. payment.MidtransClient satisfies it.
type PaymentGateway interface {
	CreateCheckout(ctx context.Context, in model.CheckoutRequest) (string, error)
	VerifySignature(orderID, statusCode, grossAmount, signatureKey string) bool
	TransactionStatus(ctx context.Context, orderID string) (model.GatewayStatus, error)
}

// eventIDSeparator joins the gateway transaction ID and status into an event ID: Midtrans sends one
// notification per status change of a transaction and has no event ID of its own.
const eventIDSeparator = ":"

// PaymentService implements the passenger payment and the gateway notifications
// (api_contract/passenger/passenger_payment.yaml, api_contract/system/system_payment_webhook.yaml).
type PaymentService struct {
	store   PaymentStore
	gateway PaymentGateway
	now     Clock
}

// NewPaymentService returns a PaymentService backed by the given store and Midtrans gateway.
func NewPaymentService(store PaymentStore, gateway PaymentGateway, now Clock) *PaymentService {
	return &PaymentService{store: store, gateway: gateway, now: clockOrDefault(now)}
}

// CreatePayment opens a checkout for the passenger's driver_accepted booking at the gateway, for
// the booking's fixed fare. The checkout closes at the booking's payment deadline. It returns the
// errors of the store (model.ErrBookingNotFound, ErrAlreadyPaid, ErrDriverNotAccepted,
// ErrReservationExpired, ErrInvalidStatus) and model.ErrGatewayUnavailable. A failed gateway call
// leaves a pending payment row behind; the next attempt overwrites it.
func (s *PaymentService) CreatePayment(ctx context.Context, passengerID, bookingID, returnURL string) (model.Checkout, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.Checkout{}, err
	}
	now := s.now()
	attempt, err := s.store.PreparePayment(ctx, model.PaymentPrepare{
		BookingID: bookingID, PassengerID: passengerID, Gateway: model.PaymentGatewayMidtrans, Now: now,
	})
	if err != nil {
		return model.Checkout{}, err
	}
	p := attempt.Payment
	url, err := s.gateway.CreateCheckout(ctx, model.CheckoutRequest{
		OrderID:       *p.GatewayRef,
		Amount:        p.Amount,
		FinishURL:     returnURL,
		Start:         now,
		ExpiryMinutes: CheckoutExpiryMinutes(now, attempt.DueBy),
	})
	if err != nil {
		return model.Checkout{}, err
	}
	return model.Checkout{PaymentID: p.ID, Amount: p.Amount, CheckoutURL: url, ExpiresAt: attempt.DueBy}, nil
}

// HandleMidtransNotification checks the signature of a Midtrans notification, asks Midtrans for the
// order's real status and applies that once.
//
// The signature covers order_id, status_code and gross_amount only: a captured notification with its
// transaction_status edited would still verify. So the body only says "look at this order"; status,
// amount, method and transaction ID come from the status API (Midtrans recommends this check).
//
// A bad signature returns model.ErrInvalidSignature and is logged as a security event; nothing is
// stored, so a forged event cannot take the ID of a real one. When the status API cannot be reached
// it returns model.ErrGatewayUnavailable without storing anything, so Midtrans sends the
// notification again. Every other notification returns nil, also when it changed nothing, so
// Midtrans stops retrying; what needs a person is logged as an error.
func (s *PaymentService) HandleMidtransNotification(ctx context.Context, n model.MidtransNotification) error {
	if !s.gateway.VerifySignature(n.OrderID, n.StatusCode, n.GrossAmount, n.SignatureKey) {
		slog.WarnContext(ctx, "security: payment notification with invalid signature",
			"gateway", model.PaymentGatewayMidtrans, "order_id", n.OrderID)
		return model.ErrInvalidSignature
	}
	status, err := s.gateway.TransactionStatus(ctx, n.OrderID)
	if err != nil {
		return err
	}
	note, err := s.store.ApplyPaymentEvent(ctx, paymentEventOf(n, status, s.now()))
	if err != nil {
		return err
	}
	logPaymentNote(ctx, n.OrderID, status, note)
	return nil
}

// paymentEventOf builds the event from the verified status; the notification adds only the order ID
// and the payload hash. An order the gateway does not know gives an event with no outcome.
func paymentEventOf(n model.MidtransNotification, status model.GatewayStatus, now time.Time) model.PaymentEvent {
	bookingID := model.BookingIDOfOrder(n.OrderID)
	if checkBookingID(bookingID) != nil {
		bookingID = ""
	}
	transactionID := status.TransactionID
	if transactionID == "" {
		transactionID = n.TransactionID
	}
	outcome := model.PaymentOutcomeNone
	if status.Found {
		outcome = model.MidtransOutcome(status.TransactionStatus, status.FraudStatus)
	}
	amount, amountOK := model.ParseGatewayAmount(status.GrossAmount)
	var method *string
	if status.PaymentType != "" {
		method = &status.PaymentType
	}
	return model.PaymentEvent{
		Gateway:     model.PaymentGatewayMidtrans,
		EventID:     transactionID + eventIDSeparator + strings.ToLower(status.TransactionStatus),
		OrderID:     n.OrderID,
		BookingID:   bookingID,
		Outcome:     outcome,
		Amount:      amount,
		AmountOK:    amountOK,
		Method:      method,
		PayloadHash: n.PayloadHash,
		Now:         now,
	}
}

// logPaymentNote logs what a notification did. An amount mismatch is a security event (plan A5); a
// paid superseded checkout needs a refund by hand; both are errors.
func logPaymentNote(ctx context.Context, orderID string, status model.GatewayStatus, note model.PaymentEventNote) {
	msg, level := "payment notification", slog.LevelInfo
	switch {
	case note == model.NoteAmountMismatch:
		msg, level = "security: payment notification amount differs from the payment", slog.LevelError
	case note.NeedsAttention():
		level = slog.LevelError
	}
	slog.Log(ctx, level, msg, "gateway", model.PaymentGatewayMidtrans, "order_id", orderID,
		"transaction_status", status.TransactionStatus, "gross_amount", status.GrossAmount, "result", string(note))
}

// CheckoutExpiryMinutes is how long a checkout opened at now stays open to reach dueBy, in the whole
// minutes the gateway takes: rounded up, at least 1. Rounding up may let a payment arrive a little
// after dueBy; the webhook treats that as a late payment.
func CheckoutExpiryMinutes(now, dueBy time.Time) int {
	return max(1, int(math.Ceil(dueBy.Sub(now).Minutes())))
}
