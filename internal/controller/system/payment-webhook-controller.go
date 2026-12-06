// Package system holds the controllers called by other systems, not by an app.
package system

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/model"
)

const (
	paymentWebhookPath = "/webhooks/payments/:gateway"
	gatewayKey         = "gateway"
)

// PaymentWebhookUseCase is what PaymentWebhookController needs from the service layer.
type PaymentWebhookUseCase interface {
	HandleMidtransNotification(ctx context.Context, n model.MidtransNotification) error
}

// PaymentWebhookController serves api_contract/system/system_payment_webhook.yaml. It needs no access
// token: the gateway proves itself with the signature in the body.
type PaymentWebhookController struct {
	payments PaymentWebhookUseCase
}

// NewPaymentWebhookController returns a controller for the payment gateway notifications.
func NewPaymentWebhookController(payments PaymentWebhookUseCase) *PaymentWebhookController {
	return &PaymentWebhookController{payments: payments}
}

// RegisterRoutes mounts POST /webhooks/payments/:gateway on the given group (e.g. /api/v1).
func (ctrl *PaymentWebhookController) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(paymentWebhookPath, ctrl.notify)
}

// notify handles a gateway notification. Only Midtrans is supported (plan A9); another gateway is
// 404. The raw body is hashed before binding, so the stored hash is of exactly what was received.
func (ctrl *PaymentWebhookController) notify(c *gin.Context) {
	if c.Param(gatewayKey) != string(model.PaymentGatewayMidtrans) {
		httperror.Write(c, model.ErrUnknownGateway)
		return
	}
	raw, err := c.GetRawData()
	if err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	var req dto.MidtransNotificationRequest
	if err := binding.JSON.BindBody(raw, &req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	sum := sha256.Sum256(raw)
	err = ctrl.payments.HandleMidtransNotification(c.Request.Context(), model.MidtransNotification{
		TransactionID:     req.TransactionID,
		OrderID:           req.OrderID,
		StatusCode:        req.StatusCode,
		GrossAmount:       req.GrossAmount,
		SignatureKey:      req.SignatureKey,
		TransactionStatus: req.TransactionStatus,
		FraudStatus:       req.FraudStatus,
		PaymentType:       req.PaymentType,
		PayloadHash:       hex.EncodeToString(sum[:]),
	})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.PaymentWebhookResponse{Received: true})
}
