// Package payment talks to the Midtrans payment gateway: Snap checkout pages, direct refunds and the
// signature check of its HTTP notifications. The Server Key travels only in the Authorization
// header and the Signature Secret Key never leaves the process, so neither shows up in URLs or logs.
package payment

import (
	"bytes"
	"context"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"ryde-service/internal/httpclient"
	"ryde-service/internal/model"
)

// Midtrans endpoints, sandbox and production.
const (
	SandboxSnapURL       = "https://app.sandbox.midtrans.com/snap/v1/transactions"
	ProductionSnapURL    = "https://app.midtrans.com/snap/v1/transactions"
	SandboxAPIBaseURL    = "https://api.sandbox.midtrans.com"
	ProductionAPIBaseURL = "https://api.midtrans.com"
)

const (
	refundPathFormat = "%s/v2/%s/refund/online/direct" // API base URL, order ID
	statusPathFormat = "%s/v2/%s/status"               // API base URL, order ID
	statusNotFound   = "404"                           // status_code of an order Midtrans does not know

	requestTimeout = 10 * time.Second

	// snapTimeLayout is the expiry start_time format Snap expects, always in WIB.
	snapTimeLayout = "2006-01-02 15:04:05 -0700"
	expiryUnit     = "minute"

	// Body status_code values of the refund API.
	refundStatusOK            = "200"
	refundStatusAlreadyExists = "406" // the same refund_key was refunded before: our earlier attempt went through
	serverErrorPrefix         = '5'
)

// wib is Western Indonesia Time (+07:00), the time zone of Snap's expiry start_time.
var wib = time.FixedZone("WIB", int((7 * time.Hour).Seconds()))

// refundableMethods are the Snap payment types that Midtrans can refund through the API, partially
// as well as in full, so every cancellation fee and refund can be automated (plan D6). Sources:
// docs.midtrans.com/reference/request-body-json-parameter (enabled_payments values) and
// docs.midtrans.com/docs/what-payment-method-that-have-refund-feature. Left out: bank transfers and
// convenience stores (not refundable) and OVO (full refunds only, so no cancellation fee).
var refundableMethods = []string{"credit_card", "gopay", "shopeepay", "dana", "other_qris", "akulaku", "kredivo"}

// RefundableMethods returns a copy of the Snap payment types offered at checkout.
func RefundableMethods() []string {
	return slices.Clone(refundableMethods)
}

// MidtransConfig holds the keys and endpoints of one Midtrans merchant account.
type MidtransConfig struct {
	ServerKey          string // API authentication
	SignatureSecretKey string // notification signatures (replaced the Server Key there on 2026-10-28)
	SnapURL            string // empty means SandboxSnapURL
	APIBaseURL         string // empty means SandboxAPIBaseURL
}

// Endpoints returns the Snap URL and API base URL of the sandbox or of production.
func Endpoints(production bool) (snapURL, apiBaseURL string) {
	if production {
		return ProductionSnapURL, ProductionAPIBaseURL
	}
	return SandboxSnapURL, SandboxAPIBaseURL
}

// MidtransClient calls the Snap and Core APIs of Midtrans.
type MidtransClient struct {
	cfg  MidtransConfig
	auth string // "Basic " + base64(ServerKey + ":")
	http *http.Client
}

// NewMidtransClient returns a client for cfg. A nil httpClient gets one with a 10 s timeout.
// Redirects are never followed, on any client: Go would forward the Authorization header.
func NewMidtransClient(cfg MidtransConfig, httpClient *http.Client) *MidtransClient {
	sandboxSnap, sandboxAPI := Endpoints(false)
	if cfg.SnapURL == "" {
		cfg.SnapURL = sandboxSnap
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = sandboxAPI
	}
	return &MidtransClient{
		cfg:  cfg,
		auth: "Basic " + base64.StdEncoding.EncodeToString([]byte(cfg.ServerKey+":")),
		http: httpclient.New(requestTimeout, httpClient),
	}
}

type snapRequest struct {
	TransactionDetails struct {
		OrderID     string `json:"order_id"`
		GrossAmount int64  `json:"gross_amount"`
	} `json:"transaction_details"`
	EnabledPayments []string `json:"enabled_payments"`
	Callbacks       struct {
		Finish string `json:"finish"`
	} `json:"callbacks"`
	Expiry struct {
		StartTime string `json:"start_time"`
		Unit      string `json:"unit"`
		Duration  int    `json:"duration"`
	} `json:"expiry"`
}

type snapResponse struct {
	Token       string `json:"token"`
	RedirectURL string `json:"redirect_url"`
}

// CreateCheckout creates a Snap transaction and returns its hosted checkout URL. Any failure is
// wrapped in model.ErrGatewayUnavailable; the client only ever sees that sentinel.
func (c *MidtransClient) CreateCheckout(ctx context.Context, in model.CheckoutRequest) (string, error) {
	var body snapRequest
	body.TransactionDetails.OrderID = in.OrderID
	body.TransactionDetails.GrossAmount = in.Amount
	body.EnabledPayments = RefundableMethods()
	body.Callbacks.Finish = in.FinishURL
	body.Expiry.StartTime = in.Start.In(wib).Format(snapTimeLayout)
	body.Expiry.Unit = expiryUnit
	body.Expiry.Duration = in.ExpiryMinutes

	resp, err := c.postJSON(ctx, c.cfg.SnapURL, body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		httpclient.Drain(resp.Body) // only the status is kept
		return "", fmt.Errorf("%w: snap answered %d", model.ErrGatewayUnavailable, resp.StatusCode)
	}
	var decoded snapResponse
	if err := httpclient.DecodeJSON(resp.Body, &decoded); err != nil {
		return "", fmt.Errorf("%w: decode snap answer: %w", model.ErrGatewayUnavailable, err)
	}
	if decoded.RedirectURL == "" {
		return "", fmt.Errorf("%w: snap answer without redirect_url", model.ErrGatewayUnavailable)
	}
	return decoded.RedirectURL, nil
}

type refundRequest struct {
	RefundKey string `json:"refund_key"`
	Amount    int64  `json:"amount"`
	Reason    string `json:"reason"`
}

type refundResponse struct {
	StatusCode    string `json:"status_code"`
	StatusMessage string `json:"status_message"`
}

// DirectRefund asks Midtrans to send a refund to the customer's payment provider. It returns nil when
// the refund went through, also when the same refund key was already refunded. A refusal that a
// retry cannot change is wrapped in model.ErrRefundRejected; anything that may pass on a later try
// (network, 5xx) in model.ErrGatewayUnavailable.
func (c *MidtransClient) DirectRefund(ctx context.Context, in model.RefundRequest) error {
	endpoint := fmt.Sprintf(refundPathFormat, c.cfg.APIBaseURL, url.PathEscape(in.OrderID))
	resp, err := c.postJSON(ctx, endpoint, refundRequest{RefundKey: in.RefundKey, Amount: in.Amount, Reason: in.Reason})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		httpclient.Drain(resp.Body)
		return fmt.Errorf("%w: refund api answered %d", model.ErrGatewayUnavailable, resp.StatusCode)
	}
	var decoded refundResponse
	if err := httpclient.DecodeJSON(resp.Body, &decoded); err != nil {
		return fmt.Errorf("%w: decode refund answer: %w", model.ErrGatewayUnavailable, err)
	}
	switch {
	case decoded.StatusCode == refundStatusOK, decoded.StatusCode == refundStatusAlreadyExists:
		return nil
	case decoded.StatusCode == "" || decoded.StatusCode[0] == serverErrorPrefix:
		return fmt.Errorf("%w: refund status %q", model.ErrGatewayUnavailable, decoded.StatusCode)
	}
	return fmt.Errorf("%w: %s %s", model.ErrRefundRejected, decoded.StatusCode, decoded.StatusMessage)
}

type statusResponse struct {
	StatusCode        string `json:"status_code"`
	TransactionID     string `json:"transaction_id"`
	TransactionStatus string `json:"transaction_status"`
	FraudStatus       string `json:"fraud_status"`
	GrossAmount       string `json:"gross_amount"`
	PaymentType       string `json:"payment_type"`
}

// TransactionStatus asks Midtrans for the current status of an order (GET /v2/{order_id}/status).
// The webhook trusts this answer, not the notification body: the notification signature covers
// order_id, status_code and gross_amount only, not transaction_status. An order Midtrans does not
// know comes back with Found false. Failing to get an answer is model.ErrGatewayUnavailable.
func (c *MidtransClient) TransactionStatus(ctx context.Context, orderID string) (model.GatewayStatus, error) {
	endpoint := fmt.Sprintf(statusPathFormat, c.cfg.APIBaseURL, url.PathEscape(orderID))
	resp, err := c.send(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return model.GatewayStatus{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		httpclient.Drain(resp.Body)
		return model.GatewayStatus{}, fmt.Errorf("%w: status api answered %d", model.ErrGatewayUnavailable, resp.StatusCode)
	}
	var decoded statusResponse
	if err := httpclient.DecodeJSON(resp.Body, &decoded); err != nil {
		return model.GatewayStatus{}, fmt.Errorf("%w: decode status answer: %w", model.ErrGatewayUnavailable, err)
	}
	switch {
	case decoded.StatusCode == statusNotFound:
		return model.GatewayStatus{}, nil
	case decoded.StatusCode == "" || decoded.StatusCode[0] == serverErrorPrefix || decoded.TransactionStatus == "":
		return model.GatewayStatus{}, fmt.Errorf("%w: status %q", model.ErrGatewayUnavailable, decoded.StatusCode)
	}
	return model.GatewayStatus{
		Found:             true,
		TransactionID:     decoded.TransactionID,
		TransactionStatus: decoded.TransactionStatus,
		FraudStatus:       decoded.FraudStatus,
		GrossAmount:       decoded.GrossAmount,
		PaymentType:       decoded.PaymentType,
	}, nil
}

// VerifySignature reports whether signatureKey is SHA512(orderID + statusCode + grossAmount +
// SignatureSecretKey) in hex, as Midtrans signs its notifications. The comparison takes constant time.
func (c *MidtransClient) VerifySignature(orderID, statusCode, grossAmount, signatureKey string) bool {
	sum := sha512.Sum512([]byte(orderID + statusCode + grossAmount + c.cfg.SignatureSecretKey))
	want := hex.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(want), []byte(signatureKey)) == 1
}

// postJSON sends body as JSON with the Server Key. Failing to reach Midtrans is ErrGatewayUnavailable.
func (c *MidtransClient) postJSON(ctx context.Context, endpoint string, body any) (*http.Response, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("payment: encode request: %w", err)
	}
	return c.send(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
}

// send makes one request with the Server Key; body may be nil. Failing to reach Midtrans is
// ErrGatewayUnavailable.
func (c *MidtransClient) send(ctx context.Context, method, endpoint string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("payment: build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", httpclient.ContentTypeJSON)
	}
	req.Header.Set("Accept", httpclient.ContentTypeJSON)
	req.Header.Set("Authorization", c.auth)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", model.ErrGatewayUnavailable, err)
	}
	return resp, nil
}
