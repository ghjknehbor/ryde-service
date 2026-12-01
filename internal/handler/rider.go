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
)

const (
	ridersPath  = "/riders"
	riderIDPath = "/riders/:id"
	riderIDKey  = "id"

	msgInternalError = "internal server error"
)

// RiderUseCase is what RiderHandler needs from the service layer.
// Declared on the consumer side, like service.RiderStore, so handler tests can use a fake.
type RiderUseCase interface {
	Register(ctx context.Context, name, phone string) (model.Rider, error)
	Get(ctx context.Context, id string) (model.Rider, error)
}

// RiderHandler serves the /riders endpoints.
type RiderHandler struct {
	riders RiderUseCase
}

// NewRiderHandler returns a handler that delegates to the given use case.
func NewRiderHandler(riders RiderUseCase) *RiderHandler {
	return &RiderHandler{riders: riders}
}

// RegisterRoutes mounts the rider endpoints on the given group (e.g. /api/v1).
func (h *RiderHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(ridersPath, h.create)
	rg.GET(riderIDPath, h.get)
}

// create handles POST /riders.
func (h *RiderHandler) create(c *gin.Context) {
	var req dto.CreateRiderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, dto.ErrorResponse{Error: err.Error()})
		return
	}

	rider, err := h.riders.Register(c.Request.Context(), req.Name, req.Phone)
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.NewRiderResponse(rider))
}

// get handles GET /riders/:id.
func (h *RiderHandler) get(c *gin.Context) {
	rider, err := h.riders.Get(c.Request.Context(), c.Param(riderIDKey))
	if err != nil {
		writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.NewRiderResponse(rider))
}

// writeError maps domain errors to HTTP status codes, like @ControllerAdvice.
// Unknown errors are logged and hidden behind a generic 500 so internals never leak to clients.
func writeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrInvalidInput):
		c.JSON(http.StatusBadRequest, dto.ErrorResponse{Error: err.Error()})
	case errors.Is(err, model.ErrRiderNotFound):
		c.JSON(http.StatusNotFound, dto.ErrorResponse{Error: err.Error()})
	case errors.Is(err, model.ErrPhoneTaken):
		c.JSON(http.StatusConflict, dto.ErrorResponse{Error: err.Error()})
	default:
		slog.ErrorContext(c.Request.Context(), "request failed", "path", c.FullPath(), "error", err)
		c.JSON(http.StatusInternalServerError, dto.ErrorResponse{Error: msgInternalError})
	}
}
