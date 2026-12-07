package system_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/system"
	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const (
	midtransURL = ct.APIPrefix + "/webhooks/payments/midtrans"
	orderID     = "7c9e6679-7425-40de-944b-e07fc1f90ae7-1"
	// settlementBody is a Midtrans notification with fields the service does not read.
	settlementBody = `{"transaction_time":"2026-11-30 16:03:10","transaction_status":"settlement",` +
		`"transaction_id":"tx-1","status_message":"midtrans payment notification","status_code":"200",` +
		`"signature_key":"sig","settlement_time":"2026-11-30 16:03:12","payment_type":"gopay",` +
		`"order_id":"` + orderID + `","merchant_id":"M1","gross_amount":"55600.00","fraud_status":"accept","currency":"IDR"}`
)

// fakeWebhook is a system.PaymentWebhookUseCase that records the notification and returns err.
type fakeWebhook struct {
	err   error
	calls int
	got   model.MidtransNotification
}

func (f *fakeWebhook) HandleMidtransNotification(_ context.Context, n model.MidtransNotification) error {
	f.calls++
	f.got = n
	return f.err
}

func newWebhookRouter(uc system.PaymentWebhookUseCase) *gin.Engine {
	router := ct.NewRouter()
	system.NewPaymentWebhookController(uc).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

// TestPaymentWebhook_Received also shows that no access token is needed: DoRequest sends none.
func TestPaymentWebhook_Received(t *testing.T) {
	uc := &fakeWebhook{}

	rec := ct.DoRequest(newWebhookRouter(uc), http.MethodPost, midtransURL, settlementBody)

	ct.AssertResponse(t, rec, http.StatusOK, `{"received":true}`)
	sum := sha256.Sum256([]byte(settlementBody))
	want := model.MidtransNotification{TransactionID: "tx-1", OrderID: orderID, StatusCode: "200",
		GrossAmount: "55600.00", SignatureKey: "sig", TransactionStatus: "settlement", FraudStatus: "accept",
		PaymentType: "gopay", PayloadHash: hex.EncodeToString(sum[:])}
	if uc.got != want {
		t.Errorf("use case got %+v, want %+v", uc.got, want)
	}
}

func TestPaymentWebhook_Errors(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		body       string
		err        error
		wantStatus int
		wantBody   string
		wantCalls  int
	}{
		{name: "xendit not supported", path: ct.APIPrefix + "/webhooks/payments/xendit", body: settlementBody,
			wantStatus: http.StatusNotFound, wantBody: `"code":"NOT_FOUND"`},
		{name: "missing signature", path: midtransURL, body: `{"order_id":"` + orderID + `"}`,
			wantStatus: http.StatusBadRequest, wantBody: "signature_key fails required"},
		{name: "not JSON", path: midtransURL, body: `{`, wantStatus: http.StatusBadRequest, wantBody: `"code":"VALIDATION_ERROR"`},
		{name: "invalid signature", path: midtransURL, body: settlementBody, err: model.ErrInvalidSignature,
			wantStatus: http.StatusUnauthorized, wantBody: `"code":"INVALID_SIGNATURE"`, wantCalls: 1},
		{name: "database down", path: midtransURL, body: settlementBody, err: errors.New("db down"),
			wantStatus: http.StatusInternalServerError, wantBody: `"code":"INTERNAL_ERROR"`, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeWebhook{err: tt.err}

			rec := ct.DoRequest(newWebhookRouter(uc), http.MethodPost, tt.path, tt.body)

			ct.AssertResponse(t, rec, tt.wantStatus, tt.wantBody)
			if uc.calls != tt.wantCalls {
				t.Errorf("use case called %d times, want %d", uc.calls, tt.wantCalls)
			}
		})
	}
}
