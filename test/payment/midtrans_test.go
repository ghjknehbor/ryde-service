package payment_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/payment"
)

const (
	testServerKey    = "SB-Mid-server-test"
	testSignatureKey = "signature-secret"
	testOrderID      = "7c9e6679-7425-40de-944b-e07fc1f90ae7-1"
	testRefundID     = "b2c3d4e5-6f70-4812-9a3b-4c5d6e7f8091"
	// testSignature is SHA512(testOrderID + "200" + "55600.00" + testSignatureKey), computed outside Go.
	testSignature = "e9f02660163252fa171e4b62074ed03942c89582f84c2fd37d1573cb816ffe74" +
		"2414f605111d5b730f33f866e9730a2594e3b88e447ea365dd59c621fd020ccc"
)

// midtransServer answers like Midtrans and records the last request.
type midtransServer struct {
	status int
	body   string
	path   string
	header http.Header
	req    map[string]any
}

func (s *midtransServer) start(t *testing.T) *payment.MidtransClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.path, s.header = r.URL.Path, r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&s.req)
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(srv.Close)
	return payment.NewMidtransClient(payment.MidtransConfig{ServerKey: testServerKey, SignatureSecretKey: testSignatureKey,
		SnapURL: srv.URL + "/snap/v1/transactions", APIBaseURL: srv.URL}, srv.Client())
}

func checkout() model.CheckoutRequest {
	return model.CheckoutRequest{OrderID: testOrderID, Amount: 55600, FinishURL: "ryde://payment-result",
		Start: time.Date(2026, 11, 30, 9, 3, 0, 0, time.UTC), ExpiryMinutes: 3}
}

func TestCreateCheckout_OK(t *testing.T) {
	s := &midtransServer{status: http.StatusCreated,
		body: `{"token":"tok","redirect_url":"https://app.sandbox.midtrans.com/snap/v4/redirection/tok"}`}
	client := s.start(t)

	url, err := client.CreateCheckout(context.Background(), checkout())

	if err != nil || url != "https://app.sandbox.midtrans.com/snap/v4/redirection/tok" {
		t.Fatalf("CreateCheckout() = %q, %v; want the redirect URL", url, err)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testServerKey+":"))
	if s.path != "/snap/v1/transactions" || s.header.Get("Authorization") != wantAuth {
		t.Errorf("request to %s with Authorization %q; want the Snap path and Basic auth of the server key", s.path, s.header.Get("Authorization"))
	}
	body, _ := json.Marshal(s.req)
	for _, want := range []string{
		`"transaction_details":{"gross_amount":55600,"order_id":"` + testOrderID + `"}`,
		`"callbacks":{"finish":"ryde://payment-result"}`,
		`"expiry":{"duration":3,"start_time":"2026-11-30 16:03:00 +0700","unit":"minute"}`,
		`"enabled_payments":["credit_card","gopay","shopeepay","dana","other_qris","akulaku","kredivo"]`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("snap request %s, want it to contain %s", body, want)
		}
	}
}

func TestCreateCheckout_Errors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{name: "rejected", status: http.StatusBadRequest, body: `{"error_messages":["order_id has already been taken"]}`},
		{name: "server error", status: http.StatusInternalServerError, body: `oops`},
		{name: "not JSON", status: http.StatusCreated, body: `<html>`},
		{name: "no redirect url", status: http.StatusCreated, body: `{"token":"tok"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := (&midtransServer{status: tt.status, body: tt.body}).start(t)

			_, err := client.CreateCheckout(context.Background(), checkout())

			if !errors.Is(err, model.ErrGatewayUnavailable) || strings.Contains(err.Error(), "order_id has already") {
				t.Errorf("CreateCheckout() error = %v, want ErrGatewayUnavailable without the answer body", err)
			}
		})
	}
}

func TestDirectRefund(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{name: "approved", status: http.StatusOK, body: `{"status_code":"200","status_message":"Success"}`},
		{name: "refund key already refunded", status: http.StatusOK, body: `{"status_code":"406","status_message":"exists"}`},
		{name: "denied by the bank", status: http.StatusOK, body: `{"status_code":"202","status_message":"Refund denied by the bank"}`,
			wantErr: model.ErrRefundRejected},
		{name: "not refundable", status: http.StatusOK, body: `{"status_code":"412","status_message":"cannot modify"}`,
			wantErr: model.ErrRefundRejected},
		{name: "midtrans error in body", status: http.StatusOK, body: `{"status_code":"500","status_message":"internal"}`,
			wantErr: model.ErrGatewayUnavailable},
		{name: "http 503", status: http.StatusServiceUnavailable, body: `down`, wantErr: model.ErrGatewayUnavailable},
		{name: "http 401, wrong server key", status: http.StatusUnauthorized,
			body: `{"status_code":"401","status_message":"Access denied"}`, wantErr: model.ErrRefundRejected},
		{name: "not JSON", status: http.StatusOK, body: `<html>`, wantErr: model.ErrGatewayUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &midtransServer{status: tt.status, body: tt.body}
			client := s.start(t)

			err := client.DirectRefund(context.Background(),
				model.RefundRequest{OrderID: testOrderID, RefundKey: testRefundID, Amount: 50600, Reason: "passenger_cancel"})

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("DirectRefund() error = %v, want %v", err, tt.wantErr)
			}
			if s.path != "/v2/"+testOrderID+"/refund/online/direct" || s.req["refund_key"] != testRefundID ||
				s.req["amount"] != float64(50600) {
				t.Errorf("request %s %v; want the direct refund path, refund key and amount", s.path, s.req)
			}
		})
	}
}

func TestTransactionStatus(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    model.GatewayStatus
		wantErr error
	}{
		{name: "settled", status: http.StatusOK,
			body: `{"status_code":"200","transaction_id":"tx-1","transaction_status":"settlement","fraud_status":"accept",` +
				`"gross_amount":"55600.00","payment_type":"gopay","order_id":"` + testOrderID + `"}`,
			want: model.GatewayStatus{Found: true, TransactionID: "tx-1", TransactionStatus: "settlement",
				FraudStatus: "accept", GrossAmount: "55600.00", PaymentType: "gopay"}},
		{name: "DANA pending answers 200", status: http.StatusOK,
			body: `{"status_code":"200","transaction_id":"tx-2","transaction_status":"PENDING","gross_amount":"55600.00","payment_type":"dana"}`,
			want: model.GatewayStatus{Found: true, TransactionID: "tx-2", TransactionStatus: "PENDING",
				GrossAmount: "55600.00", PaymentType: "dana"}},
		{name: "unknown order", status: http.StatusNotFound, body: `{"status_code":"404","status_message":"not found"}`},
		{name: "server error", status: http.StatusInternalServerError, body: `oops`, wantErr: model.ErrGatewayUnavailable},
		{name: "500 in body", status: http.StatusOK, body: `{"status_code":"500"}`, wantErr: model.ErrGatewayUnavailable},
		{name: "no transaction status", status: http.StatusOK, body: `{"status_code":"200"}`, wantErr: model.ErrGatewayUnavailable},
		{name: "not JSON", status: http.StatusOK, body: `<html>`, wantErr: model.ErrGatewayUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &midtransServer{status: tt.status, body: tt.body}
			client := s.start(t)

			got, err := client.TransactionStatus(context.Background(), testOrderID)

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) || got != tt.want {
				t.Fatalf("TransactionStatus() = %+v, %v; want %+v, %v", got, err, tt.want, tt.wantErr)
			}
			wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(testServerKey+":"))
			if s.path != "/v2/"+testOrderID+"/status" || s.header.Get("Authorization") != wantAuth {
				t.Errorf("request to %s, auth %q; want the status path with the server key", s.path, s.header.Get("Authorization"))
			}
		})
	}
}

func TestVerifySignature(t *testing.T) {
	client := payment.NewMidtransClient(payment.MidtransConfig{ServerKey: testServerKey, SignatureSecretKey: testSignatureKey}, nil)
	tests := []struct {
		name                         string
		orderID, status, amount, sig string
		want                         bool
	}{
		{name: "valid", orderID: testOrderID, status: "200", amount: "55600.00", sig: testSignature, want: true},
		{name: "amount changed", orderID: testOrderID, status: "200", amount: "1.00", sig: testSignature},
		{name: "status changed", orderID: testOrderID, status: "201", amount: "55600.00", sig: testSignature},
		{name: "upper-case hex", orderID: testOrderID, status: "200", amount: "55600.00", sig: strings.ToUpper(testSignature)},
		{name: "empty", orderID: testOrderID, status: "200", amount: "55600.00", sig: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := client.VerifySignature(tt.orderID, tt.status, tt.amount, tt.sig); got != tt.want {
				t.Errorf("VerifySignature() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestVerifySignature_UsesSignatureSecretKeyNotServerKey(t *testing.T) {
	client := payment.NewMidtransClient(payment.MidtransConfig{ServerKey: testSignatureKey, SignatureSecretKey: "other"}, nil)

	if client.VerifySignature(testOrderID, "200", "55600.00", testSignature) {
		t.Error("VerifySignature() = true with the secret only as server key; want the signature secret key used")
	}
}

func TestMidtrans_UnreachableHidesKey(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	client := payment.NewMidtransClient(payment.MidtransConfig{ServerKey: testServerKey, SnapURL: url, APIBaseURL: url}, nil)

	_, err := client.CreateCheckout(context.Background(), checkout())

	if !errors.Is(err, model.ErrGatewayUnavailable) || strings.Contains(err.Error(), testServerKey) {
		t.Errorf("CreateCheckout() error = %v, want ErrGatewayUnavailable without the key", err)
	}
}

func TestEndpoints(t *testing.T) {
	snap, api := payment.Endpoints(true)
	if snap != payment.ProductionSnapURL || api != payment.ProductionAPIBaseURL {
		t.Errorf("Endpoints(true) = %s, %s; want production", snap, api)
	}
	snap, api = payment.Endpoints(false)
	if snap != payment.SandboxSnapURL || api != payment.SandboxAPIBaseURL {
		t.Errorf("Endpoints(false) = %s, %s; want sandbox", snap, api)
	}
}
