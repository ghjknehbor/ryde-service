package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	testPaymentID = "b2c3d4e5-6f70-4812-9a3b-4c5d6e7f8091"
	testOrderID   = testBookingID + "-1"
	testReturnURL = "ryde://payment-result"
	testCheckout  = "https://app.sandbox.midtrans.com/snap/v4/redirection/tok"
)

// fakePaymentStore is an in-memory service.PaymentStore returning canned results or err, and
// recording what it was asked.
type fakePaymentStore struct {
	attempt model.PaymentAttempt
	note    model.PaymentEventNote
	err     error
	prepare *model.PaymentPrepare
	event   *model.PaymentEvent
}

func (f *fakePaymentStore) PreparePayment(_ context.Context, req model.PaymentPrepare) (model.PaymentAttempt, error) {
	f.prepare = &req
	return f.attempt, f.err
}

func (f *fakePaymentStore) ApplyPaymentEvent(_ context.Context, ev model.PaymentEvent) (model.PaymentEventNote, error) {
	f.event = &ev
	return f.note, f.err
}

// fakeGateway is a service.PaymentGateway that records what it was asked. Signatures are valid
// unless badSignature is set.
type fakeGateway struct {
	checkoutErr  error
	checkout     *model.CheckoutRequest
	badSignature bool
	status       model.GatewayStatus // what the status API answers
	statusErr    error
	statusAsked  string // the order ID the status API was asked for
}

func (f *fakeGateway) VerifySignature(_, _, _, _ string) bool { return !f.badSignature }

func (f *fakeGateway) TransactionStatus(_ context.Context, orderID string) (model.GatewayStatus, error) {
	f.statusAsked = orderID
	return f.status, f.statusErr
}

// settledStatus is what the status API answers for a paid order.
func settledStatus() model.GatewayStatus {
	return model.GatewayStatus{Found: true, TransactionID: "tx-1", TransactionStatus: "settlement",
		GrossAmount: "55600.00", PaymentType: "gopay"}
}

func (f *fakeGateway) CreateCheckout(_ context.Context, in model.CheckoutRequest) (string, error) {
	f.checkout = &in
	if f.checkoutErr != nil {
		return "", f.checkoutErr
	}
	return testCheckout, nil
}

func pendingAttempt(dueBy time.Time) model.PaymentAttempt {
	orderID := testOrderID
	return model.PaymentAttempt{
		Payment: model.Payment{ID: testPaymentID, BookingID: testBookingID, GatewayRef: &orderID, Amount: 55600,
			Status: model.PaymentStatusPending},
		DueBy: dueBy,
	}
}

func TestCreatePayment_OpensCheckoutUntilTheDeadline(t *testing.T) {
	clock := newTestClock()
	dueBy := clock.Now().Add(2*time.Minute + 30*time.Second)
	store := &fakePaymentStore{attempt: pendingAttempt(dueBy)}
	gateway := &fakeGateway{}
	svc := service.NewPaymentService(store, gateway, clock.Clock())

	got, err := svc.CreatePayment(context.Background(), testPassengerID, testBookingID, testReturnURL)

	want := model.Checkout{PaymentID: testPaymentID, Amount: 55600, CheckoutURL: testCheckout, ExpiresAt: dueBy}
	if err != nil || got != want {
		t.Fatalf("CreatePayment() = %+v, %v; want %+v", got, err, want)
	}
	wantPrepare := model.PaymentPrepare{BookingID: testBookingID, PassengerID: testPassengerID,
		Gateway: model.PaymentGatewayMidtrans, Now: clock.Now()}
	if *store.prepare != wantPrepare {
		t.Errorf("store got %+v, want %+v", *store.prepare, wantPrepare)
	}
	wantCheckout := model.CheckoutRequest{OrderID: testOrderID, Amount: 55600, FinishURL: testReturnURL,
		Start: clock.Now(), ExpiryMinutes: 3}
	if *gateway.checkout != wantCheckout {
		t.Errorf("gateway got %+v, want %+v", *gateway.checkout, wantCheckout)
	}
}

func TestCreatePayment_Errors(t *testing.T) {
	tests := []struct {
		name        string
		bookingID   string
		storeErr    error
		gatewayErr  error
		wantErr     error
		wantGateway bool
	}{
		{name: "booking ID not a UUID", bookingID: "42", wantErr: model.ErrBookingNotFound},
		{name: "not accepted", bookingID: testBookingID, storeErr: model.ErrDriverNotAccepted, wantErr: model.ErrDriverNotAccepted},
		{name: "reservation expired", bookingID: testBookingID, storeErr: model.ErrReservationExpired,
			wantErr: model.ErrReservationExpired},
		{name: "already paid", bookingID: testBookingID, storeErr: model.ErrAlreadyPaid, wantErr: model.ErrAlreadyPaid},
		{name: "gateway down", bookingID: testBookingID, gatewayErr: model.ErrGatewayUnavailable,
			wantErr: model.ErrGatewayUnavailable, wantGateway: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newTestClock()
			store := &fakePaymentStore{attempt: pendingAttempt(clock.Now().Add(time.Minute)), err: tt.storeErr}
			gateway := &fakeGateway{checkoutErr: tt.gatewayErr}
			svc := service.NewPaymentService(store, gateway, clock.Clock())

			_, err := svc.CreatePayment(context.Background(), testPassengerID, tt.bookingID, testReturnURL)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("CreatePayment() error = %v, want %v", err, tt.wantErr)
			}
			if asked := gateway.checkout != nil; asked != tt.wantGateway {
				t.Errorf("gateway asked = %v, want %v", asked, tt.wantGateway)
			}
		})
	}
}

func TestCheckoutExpiryMinutes(t *testing.T) {
	now := fixedNow
	tests := []struct {
		name  string
		left  time.Duration
		wantN int
	}{
		{name: "whole minutes", left: 3 * time.Minute, wantN: 3},
		{name: "rounded up", left: 2*time.Minute + time.Second, wantN: 3},
		{name: "under a minute", left: 10 * time.Second, wantN: 1},
		{name: "already past", left: -time.Minute, wantN: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := service.CheckoutExpiryMinutes(now, now.Add(tt.left)); got != tt.wantN {
				t.Errorf("CheckoutExpiryMinutes() = %d, want %d", got, tt.wantN)
			}
		})
	}
}

func settlement() model.MidtransNotification {
	return model.MidtransNotification{TransactionID: "tx-1", OrderID: testOrderID, StatusCode: "200",
		GrossAmount: "55600.00", SignatureKey: "sig", TransactionStatus: "settlement", PaymentType: "gopay",
		PayloadHash: "abc123"}
}

func TestHandleMidtransNotification_AppliesTheVerifiedStatus(t *testing.T) {
	clock := newTestClock()
	store := &fakePaymentStore{note: model.NoteAssigned}
	gateway := &fakeGateway{status: settledStatus()}
	svc := service.NewPaymentService(store, gateway, clock.Clock())

	err := svc.HandleMidtransNotification(context.Background(), settlement())

	if err != nil {
		t.Fatalf("HandleMidtransNotification() error = %v", err)
	}
	if gateway.statusAsked != testOrderID {
		t.Errorf("status API asked for %q, want %q", gateway.statusAsked, testOrderID)
	}
	method := "gopay"
	want := model.PaymentEvent{Gateway: model.PaymentGatewayMidtrans, EventID: "tx-1:settlement", OrderID: testOrderID,
		BookingID: testBookingID, Outcome: model.PaymentOutcomePaid, Amount: 55600, AmountOK: true,
		PayloadHash: "abc123", Now: clock.Now()}
	got := *store.event
	if got.Method == nil || *got.Method != method {
		t.Errorf("event method = %v, want gopay", got.Method)
	}
	got.Method = nil
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

// TestHandleMidtransNotification_TamperedStatusIsNotTrusted is the regression test of review finding
// I2: the signature does not cover transaction_status, so a signed pending notification edited to
// "settlement" verifies. Only the status API decides.
func TestHandleMidtransNotification_TamperedStatusIsNotTrusted(t *testing.T) {
	n := settlement() // the body claims settlement ...
	n.StatusCode = "201"
	pending := settledStatus()
	pending.TransactionStatus = "pending" // ... but Midtrans says pending
	store := &fakePaymentStore{note: model.NoteNoChange}
	svc := service.NewPaymentService(store, &fakeGateway{status: pending}, newTestClock().Clock())

	err := svc.HandleMidtransNotification(context.Background(), n)

	if err != nil || store.event.Outcome != model.PaymentOutcomeNone || store.event.EventID != "tx-1:pending" {
		t.Errorf("event = %+v, %v; want outcome none and the verified status in the event ID", store.event, err)
	}
}

func TestHandleMidtransNotification_UnreadableFields(t *testing.T) {
	n := settlement()
	n.OrderID = "not-a-booking-1"
	status := settledStatus()
	status.GrossAmount = "55600.50"
	status.PaymentType = ""
	store := &fakePaymentStore{note: model.NoteUnknownOrder}
	svc := service.NewPaymentService(store, &fakeGateway{status: status}, newTestClock().Clock())

	err := svc.HandleMidtransNotification(context.Background(), n)

	ev := store.event
	if err != nil || ev.BookingID != "" || ev.AmountOK || ev.Method != nil || ev.OrderID != n.OrderID {
		t.Errorf("event = %+v, %v; want no booking ID, amount not OK, no method, the order ID kept", ev, err)
	}
}

func TestHandleMidtransNotification_OrderUnknownToMidtrans(t *testing.T) {
	store := &fakePaymentStore{note: model.NoteNoChange}
	svc := service.NewPaymentService(store, &fakeGateway{status: model.GatewayStatus{Found: false}}, newTestClock().Clock())

	err := svc.HandleMidtransNotification(context.Background(), settlement())

	if err != nil || store.event.Outcome != model.PaymentOutcomeNone || store.event.EventID != "tx-1:" {
		t.Errorf("event = %+v, %v; want outcome none, keyed by the notification's transaction ID", store.event, err)
	}
}

func TestHandleMidtransNotification_Errors(t *testing.T) {
	tests := []struct {
		name      string
		badSig    bool
		statusErr error
		storeErr  error
		wantErr   error
		wantStore bool
	}{
		{name: "invalid signature stores nothing", badSig: true, wantErr: model.ErrInvalidSignature},
		{name: "status API down stores nothing, Midtrans retries", statusErr: model.ErrGatewayUnavailable,
			wantErr: model.ErrGatewayUnavailable},
		{name: "database down", storeErr: errors.New("db down"), wantStore: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakePaymentStore{err: tt.storeErr}
			gateway := &fakeGateway{badSignature: tt.badSig, status: settledStatus(), statusErr: tt.statusErr}
			svc := service.NewPaymentService(store, gateway, newTestClock().Clock())

			err := svc.HandleMidtransNotification(context.Background(), settlement())

			if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Errorf("HandleMidtransNotification() error = %v, want %v", err, tt.wantErr)
			}
			if asked := store.event != nil; asked != tt.wantStore {
				t.Errorf("store asked = %v, want %v", asked, tt.wantStore)
			}
		})
	}
}
