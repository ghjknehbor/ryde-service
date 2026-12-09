package driver

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/profile"
	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/service"
)

const (
	// MeRoute is the driver's own profile, the prefix of the profile routes
	// (api_contract/driver/driver_profile.yaml).
	MeRoute = "/drivers/me"
	// PhotoRoute is the photo upload route; the router gives it a larger body cap.
	PhotoRoute = MeRoute + profile.PhotoPath

	vehiclePath       = "/vehicle"
	payoutAccountPath = "/payout-account"
)

// ProfileUseCase is what ProfileController needs for the driver-only parts of the profile;
// service.DriverProfileService satisfies it.
type ProfileUseCase interface {
	Profile(ctx context.Context, driverID string) (service.DriverProfile, error)
	ReplaceVehicle(ctx context.Context, driverID string, in service.VehicleInput) error
	UpdatePayoutAccount(ctx context.Context, driverID string, in service.PayoutAccountInput) error
}

// ProfileController serves api_contract/driver/driver_profile.yaml behind the driver token.
type ProfileController struct {
	profiles ProfileUseCase
	account  profile.AccountUseCase
	auth     middleware.AccessTokenAuthenticator
}

// NewProfileController returns the driver profile controller; account must be bound to the
// DRIVER role, and auth checks driver access tokens.
func NewProfileController(profiles ProfileUseCase, account profile.AccountUseCase, auth middleware.AccessTokenAuthenticator) *ProfileController {
	return &ProfileController{profiles: profiles, account: account, auth: auth}
}

// RegisterRoutes mounts /drivers/me, /drivers/me/vehicle, /drivers/me/payout-account and
// /drivers/me/photo on the given group (e.g. /api/v1).
func (ctrl *ProfileController) RegisterRoutes(rg *gin.RouterGroup) {
	me := rg.Group(MeRoute, middleware.RequireAccessToken(ctrl.auth))
	me.GET("", ctrl.me)
	me.PATCH("", ctrl.update)
	me.PUT(vehiclePath, ctrl.replaceVehicle)
	me.PUT(payoutAccountPath, ctrl.updatePayoutAccount)
	profile.NewPhotoEndpoints(ctrl.account, ctrl.me).RegisterRoutes(me)
}

// me handles GET /drivers/me, and writes the response of every profile change.
func (ctrl *ProfileController) me(c *gin.Context) {
	p, err := ctrl.profiles.Profile(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, driverProfileResponse(p))
}

// update handles PATCH /drivers/me.
func (ctrl *ProfileController) update(c *gin.Context) {
	var req dto.UpdateDriverProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	in := profile.ChangesInput(req.UpdateProfileRequest)
	in.LicenceNumber = req.LicenceNumber
	if err := ctrl.account.UpdateAccount(c.Request.Context(), middleware.UserID(c), in); err != nil {
		httperror.Write(c, err)
		return
	}
	ctrl.me(c)
}

// replaceVehicle handles PUT /drivers/me/vehicle.
func (ctrl *ProfileController) replaceVehicle(c *gin.Context) {
	var req dto.VehicleRegistration
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	if err := ctrl.profiles.ReplaceVehicle(c.Request.Context(), middleware.UserID(c), vehicleInput(req)); err != nil {
		httperror.Write(c, err)
		return
	}
	ctrl.me(c)
}

// updatePayoutAccount handles PUT /drivers/me/payout-account.
func (ctrl *ProfileController) updatePayoutAccount(c *gin.Context) {
	var req dto.PayoutAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	if err := ctrl.profiles.UpdatePayoutAccount(c.Request.Context(), middleware.UserID(c), payoutAccountInput(req)); err != nil {
		httperror.Write(c, err)
		return
	}
	ctrl.me(c)
}

// vehicleInput maps the vehicle body of registration and of PUT /drivers/me/vehicle.
func vehicleInput(req dto.VehicleRegistration) service.VehicleInput {
	return service.VehicleInput{
		Type:        req.Type,
		Make:        req.Make,
		Model:       req.Model,
		Colour:      req.Colour,
		Year:        req.Year,
		PlateNumber: req.PlateNumber,
		Seats:       req.Seats,
	}
}

// payoutAccountInput maps the bank details of registration and of PUT /drivers/me/payout-account.
func payoutAccountInput(req dto.PayoutAccountRequest) service.PayoutAccountInput {
	return service.PayoutAccountInput{
		BankCode:          req.BankCode,
		AccountNumber:     req.AccountNumber,
		AccountHolderName: req.AccountHolderName,
	}
}

func driverProfileResponse(p service.DriverProfile) dto.DriverProfileResponse {
	d, v := p.Driver, p.Vehicle
	return dto.DriverProfileResponse{
		ID:                  d.ID,
		Email:               d.Email,
		Phone:               d.Phone,
		FullName:            d.FullName,
		ProfilePhotoURL:     d.ProfilePhotoURL,
		LicenceNumberLast4:  p.LicenceLast4,
		AccountStatus:       string(d.Status),
		RatingAvg:           d.RatingAvg,
		RatingCount:         d.RatingCount,
		PayoutAccountLinked: p.PayoutAccountLinked(),
		Vehicle: dto.VehicleProfileResponse{
			ID:          v.ID,
			Type:        string(v.Type),
			Make:        v.Make,
			Model:       v.Model,
			Colour:      v.Colour,
			Year:        v.Year,
			PlateNumber: v.PlateNumber,
			Seats:       v.Seats,
		},
		CreatedAt: dto.FormatTime(&d.CreatedAt),
	}
}
