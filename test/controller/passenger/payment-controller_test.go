package passenger_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const (
	paymentURL  = bookingsPath + "/" + bookingID + "/payment"
	paymentBody = `{"return_url":"ryde://payment-result"}`
)

// fakePayments is a passenger.PaymentUseCase returning err, or a canned checkout.
type fakePayments struct {
	err         error
	calls       int
	passengerID string
	bookingID   string
	returnURL   string
}

func (f *fakePayments) CreatePayment(_ context.Context, passengerID, bookingID, returnURL string) (model.Checkout, error) {
	f.calls++
	f.passengerID, f.bookingID, f.returnURL = passengerID, bookingID, returnURL
	return model.Checkout{PaymentID: "b2c3d4e5-6f70-4812-9a3b-4c5d6e7f8091", Amount: 55600,
		CheckoutURL: "https://app.sandbox.midtrans.com/snap/v4/redirection/tok",
		ExpiresAt:   time.Date(2026, 11, 30, 9, 5, 0, 0, time.UTC)}, f.err
}

func newPaymentRouter(uc passenger.PaymentUseCase) *gin.Engine {
	router := ct.NewRouter()
	passenger.NewPaymentController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestCreatePayment_Created(t *testing.T) {
	uc := &fakePayments{}

	rec := ct.DoRequestWithToken(newPaymentRouter(uc), http.MethodPost, paymentURL, paymentBody, validAccess)

	ct.AssertResponse(t, rec, http.StatusCreated, `{"payment_id":"b2c3d4e5-6f70-4812-9a3b-4c5d6e7f8091",`+
		`"amount":55600,"currency":"IDR","checkout_url":"https://app.sandbox.midtrans.com/snap/v4/redirection/tok",`+
		`"expires_at":"2026-11-30T16:05:00+07:00"}`)
	if uc.passengerID != testUserID || uc.bookingID != bookingID || uc.returnURL != "ryde://payment-result" {
		t.Errorf("use case got %s, %s, %s; want the caller, the path booking and the return URL",
			uc.passengerID, uc.bookingID, uc.returnURL)
	}
}

func TestCreatePayment_RequiresAccessToken(t *testing.T) {
	rec := ct.DoRequestWithToken(newPaymentRouter(&fakePayments{}), http.MethodPost, paymentURL, paymentBody, "wrong-token")

	ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
}

func TestCreatePayment_BindingErrors(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantBody string
	}{
		{name: "missing return url", body: `{}`, wantBody: "return_url fails required"},
		{name: "not a url", body: `{"return_url":"not a url"}`, wantBody: "return_url fails uri"},
		{name: "too long", body: `{"return_url":"ryde://` + strings.Repeat("x", 500) + `"}`, wantBody: "return_url fails max=500"},
		{name: "not JSON", body: `{`, wantBody: `"code":"VALIDATION_ERROR"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakePayments{}

			rec := ct.DoRequestWithToken(newPaymentRouter(uc), http.MethodPost, paymentURL, tt.body, validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, tt.wantBody)
			if uc.calls != 0 {
				t.Errorf("CreatePayment called %d times, want 0", uc.calls)
			}
		})
	}
}

func TestCreatePayment_Errors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{"not found", model.ErrBookingNotFound, http.StatusNotFound, `"code":"BOOKING_NOT_FOUND"`},
		{"not accepted", model.ErrDriverNotAccepted, http.StatusConflict, `"code":"DRIVER_NOT_ACCEPTED"`},
		{"reservation expired", model.ErrReservationExpired, http.StatusConflict, `"code":"RESERVATION_EXPIRED"`},
		{"already paid", model.ErrAlreadyPaid, http.StatusConflict, `"code":"ALREADY_PAID"`},
		{"ended", model.ErrInvalidStatus, http.StatusConflict, `"code":"INVALID_STATUS"`},
		{"gateway down, cause hidden", errors.Join(model.ErrGatewayUnavailable, errors.New("snap answered 401")),
			http.StatusBadGateway, `{"error":{"code":"GATEWAY_UNAVAILABLE","message":"payment service unavailable, please try again"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := ct.DoRequestWithToken(newPaymentRouter(&fakePayments{err: tt.err}), http.MethodPost, paymentURL, paymentBody, validAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, tt.wantBody)
		})
	}
}
