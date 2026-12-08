package driver

import (
	"context"
	"net/http"
	"ryde-service/internal/dto"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"

	"github.com/gin-gonic/gin"
)

const (
	driversBasePath  = "/drivers/me"
	availabilityPath = "/availability"
	locationPath     = "/location"
	statusPath       = "/status"
	driverIDKey      = "driver_id"
)

type AvailUseCase interface {
	PutAvailability(ctx context.Context, id string) (dto.AvailabilityResponseDto, error)
	PostLocation(ctx context.Context, req dto.LocationUpdateRequestDto) error
	GetStatus(ctx context.Context, id string) (model.Driver, error)
}

type AvailController struct {
	avail AvailUseCase
	auth  middleware.AccessTokenAuthenticator
}

func NewAvailabilityController(avail AvailUseCase) *AvailController {
	return &AvailController{avail: avail}
}

func (ctrl *AvailController) RegisterRoutes(rg *gin.RouterGroup) {
	avails := rg.Group(driversBasePath, middleware.RequireAccessToken(ctrl.auth))
	avails.GET(statusPath, ctrl.GetStatus)
	avails.PUT(availabilityPath, ctrl.PutAvailability)
	avails.POST(locationPath, ctrl.PostLocation)
}

func (c *AvailController) GetStatus(ctx *gin.Context) {
	id := ctx.Param(driverIDKey)

	if id == "" {
		ctx.JSON(http.StatusBadRequest, nil)
		return
	}

	status, err := c.avail.GetStatus(ctx.Request.Context(), id)

	if err != nil {
		ctx.JSON(http.StatusInternalServerError, nil)
		return
	}

	ctx.JSON(http.StatusOK, status)
}

func (c *AvailController) PostLocation(ctx *gin.Context) {

	var req dto.LocationUpdateRequestDto

	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, nil)
	}

	if err := c.avail.PostLocation(ctx, req); err != nil {
		ctx.JSON(http.StatusInternalServerError, nil)
	}

	ctx.JSON(http.StatusNoContent, nil)

}

func (c *AvailController) PutAvailability(ctx *gin.Context) {
	id := ctx.Param(driverIDKey)

	if id == "" {
		ctx.JSON(http.StatusBadRequest, nil)
		return
	}

	availability, err := c.avail.PutAvailability(ctx.Request.Context(), id)

	switch err {
	case model.ErrDriverSuspended:
		ctx.JSON(http.StatusForbidden, nil)
		return

	case model.ErrActiveBooking:
		ctx.JSON(http.StatusConflict, nil)
		return

	case model.ErrPendingOffer:
		ctx.JSON(http.StatusConflict, nil)
		return

	case nil:
		ctx.JSON(http.StatusOK, availability)
		return

	default:
		ctx.JSON(http.StatusInternalServerError, nil)
		return
	}
}
