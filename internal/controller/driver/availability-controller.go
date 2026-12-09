package driver

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	driverMePath     = "/drivers/me"
	availabilityPath = "/availability"
	statusPath       = "/status"
	locationPath     = "/location"
)

// AvailabilityUseCase is what AvailabilityController needs from the service layer.
type AvailabilityUseCase interface {
	SetAvailability(ctx context.Context, driverID string, online bool) (model.DriverState, error)
	Status(ctx context.Context, driverID string) (model.DriverStatusView, error)
	RecordLocation(ctx context.Context, driverID string, in service.DriverLocation) error
}

// AvailabilityController serves api_contract/driver/driver_availability.yaml. The driver is always
// the owner of the access token: the paths say "me" and take no driver ID.
type AvailabilityController struct {
	availability AvailabilityUseCase
	auth         middleware.AccessTokenAuthenticator
}

// NewAvailabilityController returns a controller whose routes need an access token checked by
// auth, which must be bound to the DRIVER role.
func NewAvailabilityController(availability AvailabilityUseCase, auth middleware.AccessTokenAuthenticator) *AvailabilityController {
	return &AvailabilityController{availability: availability, auth: auth}
}

// RegisterRoutes mounts PUT /drivers/me/availability, GET /drivers/me/status and
// POST /drivers/me/location on the given group (e.g. /api/v1), behind the access token.
func (ctrl *AvailabilityController) RegisterRoutes(rg *gin.RouterGroup) {
	me := rg.Group(driverMePath, middleware.RequireAccessToken(ctrl.auth))
	me.PUT(availabilityPath, ctrl.setAvailability)
	me.GET(statusPath, ctrl.status)
	me.POST(locationPath, ctrl.recordLocation)
}

// setAvailability handles PUT /drivers/me/availability.
func (ctrl *AvailabilityController) setAvailability(c *gin.Context) {
	var req dto.AvailabilityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	state, err := ctrl.availability.SetAvailability(c.Request.Context(), middleware.UserID(c), *req.Online)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.AvailabilityResponse{
		Online:       state.Availability != model.DriverAvailabilityOffline,
		DriverStatus: string(state.Availability),
		Since:        dto.OptionalTime(state.Since),
	})
}

// status handles GET /drivers/me/status.
func (ctrl *AvailabilityController) status(c *gin.Context) {
	view, err := ctrl.availability.Status(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.DriverStatusResponse{
		DriverStatus:   string(view.Availability),
		Since:          dto.OptionalTime(view.Since),
		OfferID:        view.OfferID,
		OfferExpiresAt: dto.OptionalTime(view.OfferExpiresAt),
		BookingID:      view.BookingID,
		PaymentDueBy:   dto.OptionalTime(view.PaymentDueBy),
	})
}

// recordLocation handles POST /drivers/me/location; 204 on success.
func (ctrl *AvailabilityController) recordLocation(c *gin.Context) {
	var req dto.DriverLocationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	err := ctrl.availability.RecordLocation(c.Request.Context(), middleware.UserID(c), service.DriverLocation{
		Point:      model.LatLng{Lat: *req.Lat, Lng: *req.Lng},
		RecordedAt: req.RecordedAt,
	})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
