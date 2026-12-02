// Package handler is the HTTP layer (the @RestController of Spring Boot).
// Handlers stay thin: bind and validate the request, call the service, write the response.
package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	passengerIDPath = "/passengers/:id"
	passengerIDKey  = "id"
)

// PassengerUseCase is what PassengerHandler needs from the service layer.
// Declared on the consumer side, like service.PassengerStore, so handler tests can use a fake.
type PassengerUseCase interface {
	Register(ctx context.Context, in service.RegisterPassengerInput) (service.RegisteredPassenger, error)
	Get(ctx context.Context, id string) (model.Passenger, error)
}

// PassengerHandler serves passenger registration and the /passengers endpoints.
type PassengerHandler struct {
	passengers PassengerUseCase
}

// NewPassengerHandler returns a handler that delegates to the given use case.
func NewPassengerHandler(passengers PassengerUseCase) *PassengerHandler {
	return &PassengerHandler{passengers: passengers}
}

// RegisterRoutes mounts the passenger endpoints on the given group (e.g. /api/v1).
func (h *PassengerHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(PassengerAuthPrefix+registerPath, h.register)
	rg.GET(passengerIDPath, h.get)
}

// register handles POST /passenger/auth/register (registration step 1).
func (h *PassengerHandler) register(c *gin.Context) {
	var req dto.RegisterPassengerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeBindingError(c, err)
		return
	}

	registered, err := h.passengers.Register(c.Request.Context(), service.RegisterPassengerInput{
		AccountInput: accountInput(req.AccountRequest),
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.RegisterPassengerResponse{
		UserID:              registered.Passenger.ID,
		Role:                string(model.RolePassenger),
		Status:              dto.StatusTOTPSetupRequired,
		SetupToken:          registered.SetupToken.Token,
		SetupTokenExpiresIn: seconds(registered.SetupToken.ExpiresIn),
	})
}

// get handles GET /passengers/:id.
func (h *PassengerHandler) get(c *gin.Context) {
	passenger, err := h.passengers.Get(c.Request.Context(), c.Param(passengerIDKey))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.NewPassengerResponse(passenger))
}

// accountInput maps the registration fields both roles share.
func accountInput(req dto.AccountRequest) service.AccountInput {
	return service.AccountInput{
		Email:          req.Email,
		Phone:          req.Phone,
		FullName:       req.FullName,
		Password:       req.Password,
		ConsentVersion: req.ConsentVersion,
	}
}
