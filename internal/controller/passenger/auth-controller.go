// Package passenger holds the controllers of the passenger app, one per contract in
// api_contract/passenger: auth, booking, and the passenger profile.
package passenger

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

// AuthPrefix is the passenger auth route prefix. The role comes from the path, never from the
// body: tokens issued here are rejected under the driver prefix.
const AuthPrefix = "/passenger/auth"

// RegistrationUseCase is what AuthController needs to register a passenger.
// Declared on the consumer side, like service.PassengerStore, so controller tests can use a fake.
type RegistrationUseCase interface {
	Register(ctx context.Context, in service.RegisterPassengerInput) (service.RegisteredPassenger, error)
}

// AuthController serves api_contract/passenger/passenger_auth.yaml: registration plus the auth
// endpoints shared with drivers.
type AuthController struct {
	registration RegistrationUseCase
	endpoints    *auth.Endpoints
}

// NewAuthController returns the passenger auth controller; authUseCase must be bound to the
// PASSENGER role.
func NewAuthController(registration RegistrationUseCase, authUseCase auth.UseCase) *AuthController {
	return &AuthController{registration: registration, endpoints: auth.NewEndpoints(authUseCase)}
}

// RegisterRoutes mounts /passenger/auth/... on the given group (e.g. /api/v1).
func (ctrl *AuthController) RegisterRoutes(rg *gin.RouterGroup) {
	group := rg.Group(AuthPrefix)
	group.POST(auth.RegisterPath, ctrl.register)
	ctrl.endpoints.RegisterRoutes(group)
}

// register handles POST /passenger/auth/register (registration step 1).
func (ctrl *AuthController) register(c *gin.Context) {
	var req dto.RegisterPassengerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}

	registered, err := ctrl.registration.Register(c.Request.Context(), service.RegisterPassengerInput{
		AccountInput: auth.AccountInput(req.AccountRequest),
	})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.RegisterPassengerResponse{
		UserID:              registered.Passenger.ID,
		Role:                string(model.RolePassenger),
		Status:              dto.StatusTOTPSetupRequired,
		SetupToken:          registered.SetupToken.Token,
		SetupTokenExpiresIn: auth.Seconds(registered.SetupToken.ExpiresIn),
	})
}
