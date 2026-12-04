package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// DriverUseCase is what DriverHandler needs from the service layer.
type DriverUseCase interface {
	Register(ctx context.Context, in service.RegisterDriverInput) (service.RegisteredDriver, error)
}

// DriverHandler serves driver registration.
type DriverHandler struct {
	drivers DriverUseCase
}

// NewDriverHandler returns a handler that delegates to the given use case.
func NewDriverHandler(drivers DriverUseCase) *DriverHandler {
	return &DriverHandler{drivers: drivers}
}

// RegisterRoutes mounts the driver endpoints on the given group (e.g. /api/v1).
func (h *DriverHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(DriverAuthPrefix+registerPath, h.register)
}

// register handles POST /driver/auth/register (registration step 1).
func (h *DriverHandler) register(c *gin.Context) {
	var req dto.RegisterDriverRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeBindingError(c, err)
		return
	}

	registered, err := h.drivers.Register(c.Request.Context(), service.RegisterDriverInput{
		AccountInput:  accountInput(req.AccountRequest),
		LicenceNumber: req.LicenceNumber,
		Vehicle: service.VehicleInput{
			Type:        req.Vehicle.Type,
			Make:        req.Vehicle.Make,
			Model:       req.Vehicle.Model,
			Colour:      req.Vehicle.Colour,
			Year:        req.Vehicle.Year,
			PlateNumber: req.Vehicle.PlateNumber,
			Seats:       req.Vehicle.Seats,
		},
		PayoutAccount: service.PayoutAccountInput{
			BankCode:          req.PayoutAccount.BankCode,
			AccountNumber:     req.PayoutAccount.AccountNumber,
			AccountHolderName: req.PayoutAccount.AccountHolderName,
		},
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.RegisterDriverResponse{
		UserID:              registered.Driver.ID,
		Role:                string(model.RoleDriver),
		VehicleID:           registered.Vehicle.ID,
		Status:              dto.StatusTOTPSetupRequired,
		SetupToken:          registered.SetupToken.Token,
		SetupTokenExpiresIn: seconds(registered.SetupToken.ExpiresIn),
	})
}
