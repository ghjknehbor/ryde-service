package passenger

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"
)

const paymentPath = "/:booking_id/payment"

// PaymentUseCase is what PaymentController needs from the service layer.
type PaymentUseCase interface {
	CreatePayment(ctx context.Context, passengerID, bookingID, returnURL string) (model.Checkout, error)
}

// PaymentController serves api_contract/passenger/passenger_payment.yaml.
type PaymentController struct {
	payments PaymentUseCase
	auth     middleware.AccessTokenAuthenticator
}

// NewPaymentController returns a controller whose routes need a passenger access token checked by auth.
func NewPaymentController(payments PaymentUseCase, auth middleware.AccessTokenAuthenticator) *PaymentController {
	return &PaymentController{payments: payments, auth: auth}
}

// RegisterRoutes mounts POST /bookings/:booking_id/payment on the given group (e.g. /api/v1),
// behind the access token.
func (ctrl *PaymentController) RegisterRoutes(rg *gin.RouterGroup) {
	bookings := rg.Group(bookingsPath, middleware.RequireAccessToken(ctrl.auth))
	bookings.POST(paymentPath, ctrl.create)
}

// create handles POST /bookings/:booking_id/payment: it opens the hosted checkout.
func (ctrl *PaymentController) create(c *gin.Context) {
	var req dto.CreatePaymentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	checkout, err := ctrl.payments.CreatePayment(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey), req.ReturnURL)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.CreatePaymentResponse{
		PaymentID:   checkout.PaymentID,
		Amount:      checkout.Amount,
		Currency:    dto.CurrencyIDR,
		CheckoutURL: checkout.CheckoutURL,
		ExpiresAt:   dto.FormatTime(&checkout.ExpiresAt),
	})
}
