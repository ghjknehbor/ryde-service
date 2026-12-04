package passenger

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/model"
)

const (
	passengerIDPath = "/passengers/:id"
	passengerIDKey  = "id"
)

// ProfileUseCase is what ProfileController needs from the service layer.
type ProfileUseCase interface {
	Get(ctx context.Context, id string) (model.Passenger, error)
}

// ProfileController serves GET /passengers/:id.
type ProfileController struct {
	profiles ProfileUseCase
}

// NewProfileController returns a controller that delegates to the given use case.
func NewProfileController(profiles ProfileUseCase) *ProfileController {
	return &ProfileController{profiles: profiles}
}

// RegisterRoutes mounts the profile endpoints on the given group (e.g. /api/v1).
func (ctrl *ProfileController) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET(passengerIDPath, ctrl.get)
}

// get handles GET /passengers/:id.
func (ctrl *ProfileController) get(c *gin.Context) {
	passenger, err := ctrl.profiles.Get(c.Request.Context(), c.Param(passengerIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.NewPassengerResponse(passenger))
}
