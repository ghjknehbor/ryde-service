// Package handler is the HTTP layer (the @RestController of Spring Boot).
// Handlers stay thin: bind and validate the request, call the service, write the response.
package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	passengersPath  = "/passengers"
	passengerIDPath = "/passengers/:id"
	passengerIDKey  = "id"

	msgInternalError = "internal server error"
)

// PassengerUseCase is what PassengerHandler needs from the service layer.
// Declared on the consumer side, like service.PassengerStore, so handler tests can use a fake.
type PassengerUseCase interface {
	Register(ctx context.Context, in service.RegisterPassengerInput) (model.Passenger, error)
	Get(ctx context.Context, id string) (model.Passenger, error)
}

// PassengerHandler serves the /passengers endpoints.
type PassengerHandler struct {
	passengers PassengerUseCase
}

// NewPassengerHandler returns a handler that delegates to the given use case.
func NewPassengerHandler(passengers PassengerUseCase) *PassengerHandler {
	return &PassengerHandler{passengers: passengers}
}

// RegisterRoutes mounts the passenger endpoints on the given group (e.g. /api/v1).
func (h *PassengerHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(passengersPath, h.create)
	rg.GET(passengerIDPath, h.get)
}

// create handles POST /passengers.
func (h *PassengerHandler) create(c *gin.Context) {
	var req dto.CreatePassengerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, dto.ErrorResponse{Error: err.Error()})
		return
	}

	passenger, err := h.passengers.Register(c.Request.Context(), service.RegisterPassengerInput{
		Email:          req.Email,
		Phone:          req.Phone,
		FullName:       req.FullName,
		Password:       req.Password,
		ConsentVersion: req.ConsentVersion,
	})
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.NewPassengerResponse(passenger))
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

// writeError maps domain errors to HTTP status codes, like @ControllerAdvice.
// Unknown errors are logged and hidden behind a generic 500 so internals never leak to clients.
func writeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrInvalidInput):
		c.JSON(http.StatusBadRequest, dto.ErrorResponse{Error: err.Error()})
	case errors.Is(err, model.ErrPassengerNotFound):
		c.JSON(http.StatusNotFound, dto.ErrorResponse{Error: err.Error()})
	case errors.Is(err, model.ErrEmailTaken), errors.Is(err, model.ErrPhoneTaken):
		c.JSON(http.StatusConflict, dto.ErrorResponse{Error: err.Error()})
	default:
		slog.ErrorContext(c.Request.Context(), "request failed", "path", c.FullPath(), "error", err)
		c.JSON(http.StatusInternalServerError, dto.ErrorResponse{Error: msgInternalError})
	}
}
