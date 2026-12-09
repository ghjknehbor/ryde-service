package passenger

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/profile"
	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"
)

const (
	passengerIDPath = "/passengers/:id"
	passengerIDKey  = "id"

	// MeRoute is the passenger's own profile, the prefix of the profile routes
	// (api_contract/passenger/passenger_profile.yaml).
	MeRoute = "/passengers/me"
	// PhotoRoute is the photo upload route; the router gives it a larger body cap.
	PhotoRoute = MeRoute + profile.PhotoPath
)

// ProfileUseCase is what ProfileController needs to read passengers.
type ProfileUseCase interface {
	Get(ctx context.Context, id string) (model.Passenger, error)
	Profile(ctx context.Context, id string) (model.Passenger, error)
}

// ProfileController serves api_contract/passenger/passenger_profile.yaml (GET and PATCH
// /passengers/me, PUT and DELETE /passengers/me/photo, behind the passenger token) and the older
// GET /passengers/:id, which is in no contract and needs no token (README gap G-5).
type ProfileController struct {
	profiles ProfileUseCase
	account  profile.AccountUseCase
	auth     middleware.AccessTokenAuthenticator
}

// NewProfileController returns the passenger profile controller; account must be bound to the
// PASSENGER role, and auth checks passenger access tokens.
func NewProfileController(profiles ProfileUseCase, account profile.AccountUseCase, auth middleware.AccessTokenAuthenticator) *ProfileController {
	return &ProfileController{profiles: profiles, account: account, auth: auth}
}

// RegisterRoutes mounts the profile endpoints on the given group (e.g. /api/v1). Gin matches the
// fixed /passengers/me before the parameter /passengers/:id.
func (ctrl *ProfileController) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET(passengerIDPath, ctrl.get)

	me := rg.Group(MeRoute, middleware.RequireAccessToken(ctrl.auth))
	me.GET("", ctrl.me)
	me.PATCH("", ctrl.update)
	profile.NewPhotoEndpoints(ctrl.account, ctrl.me).RegisterRoutes(me)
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

// me handles GET /passengers/me, and writes the response of every profile change.
func (ctrl *ProfileController) me(c *gin.Context) {
	passenger, err := ctrl.profiles.Profile(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.NewPassengerProfileResponse(passenger))
}

// update handles PATCH /passengers/me.
func (ctrl *ProfileController) update(c *gin.Context) {
	var req dto.UpdateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	if err := ctrl.account.UpdateAccount(c.Request.Context(), middleware.UserID(c), profile.ChangesInput(req)); err != nil {
		httperror.Write(c, err)
		return
	}
	ctrl.me(c)
}
