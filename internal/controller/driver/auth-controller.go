// Package driver holds the controllers of the driver app, one per contract in
// api_contract/driver. Auth and availability are built so far.
package driver

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/auth"
	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// AuthPrefix is the driver auth route prefix. The role comes from the path, never from the
// body: tokens issued here are rejected under the passenger prefix.
const AuthPrefix = "/driver/auth"

// RegistrationUseCase is what AuthController needs to register a driver.
type RegistrationUseCase interface {
	Register(ctx context.Context, in service.RegisterDriverInput) (service.RegisteredDriver, error)
}

// AuthController serves api_contract/driver/driver_auth.yaml: registration plus the auth
// endpoints shared with passengers.
type AuthController struct {
	registration RegistrationUseCase
	endpoints    *auth.Endpoints
}

// NewAuthController returns the driver auth controller; authUseCase must be bound to the DRIVER
// role.
func NewAuthController(registration RegistrationUseCase, authUseCase auth.UseCase) *AuthController {
	return &AuthController{registration: registration, endpoints: auth.NewEndpoints(authUseCase)}
}

// RegisterRoutes mounts /driver/auth/... on the given group (e.g. /api/v1).
func (ctrl *AuthController) RegisterRoutes(rg *gin.RouterGroup) {
	group := rg.Group(AuthPrefix)
	group.POST(auth.RegisterPath, ctrl.register)
	ctrl.endpoints.RegisterRoutes(group)
}

// register handles POST /driver/auth/register (registration step 1).
func (ctrl *AuthController) register(c *gin.Context) {
	var req dto.RegisterDriverRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}

	registered, err := ctrl.registration.Register(c.Request.Context(), service.RegisterDriverInput{
		AccountInput:  auth.AccountInput(req.AccountRequest),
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
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.RegisterDriverResponse{
		UserID:              registered.Driver.ID,
		Role:                string(model.RoleDriver),
		VehicleID:           registered.Vehicle.ID,
		Status:              dto.StatusTOTPSetupRequired,
		SetupToken:          registered.SetupToken.Token,
		SetupTokenExpiresIn: auth.Seconds(registered.SetupToken.ExpiresIn),
	})
}
