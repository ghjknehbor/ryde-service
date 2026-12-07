package passenger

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
	trackingPath          = "/:booking_id/tracking"
	passengerLocationPath = "/:booking_id/passenger-location"
)

// TrackingUseCase is what TrackingController needs from the service layer.
type TrackingUseCase interface {
	Tracking(ctx context.Context, passengerID, bookingID string) (service.TrackingView, error)
	SharePassengerLocation(ctx context.Context, passengerID, bookingID string, in model.PassengerLocation) error
}

// TrackingController serves api_contract/passenger/passenger_tracking.yaml.
type TrackingController struct {
	tracking TrackingUseCase
	auth     middleware.AccessTokenAuthenticator
}

// NewTrackingController returns a controller whose routes need a passenger access token checked by auth.
func NewTrackingController(tracking TrackingUseCase, auth middleware.AccessTokenAuthenticator) *TrackingController {
	return &TrackingController{tracking: tracking, auth: auth}
}

// RegisterRoutes mounts GET /bookings/:booking_id/tracking and POST /bookings/:booking_id/passenger-location
// on the given group (e.g. /api/v1), behind the access token.
func (ctrl *TrackingController) RegisterRoutes(rg *gin.RouterGroup) {
	bookings := rg.Group(bookingsPath, middleware.RequireAccessToken(ctrl.auth))
	bookings.GET(trackingPath, ctrl.get)
	bookings.POST(passengerLocationPath, ctrl.sharePassengerLocation)
}

// get handles GET /bookings/:booking_id/tracking.
func (ctrl *TrackingController) get(c *gin.Context) {
	view, err := ctrl.tracking.Tracking(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, trackingResponse(view))
}

// sharePassengerLocation handles POST /bookings/:booking_id/passenger-location; 204 on success.
func (ctrl *TrackingController) sharePassengerLocation(c *gin.Context) {
	var req dto.PassengerLocationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	err := ctrl.tracking.SharePassengerLocation(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey),
		model.PassengerLocation{
			Point:      model.LatLng{Lat: *req.Lat, Lng: *req.Lng},
			AccuracyM:  req.AccuracyM,
			RecordedAt: req.RecordedAt,
		})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func trackingResponse(v service.TrackingView) dto.TrackingResponse {
	resp := dto.TrackingResponse{BookingID: v.Booking.ID, Status: string(v.Booking.Status), ETAMin: v.ETAMin}
	d := v.Driver
	if d == nil {
		return resp
	}
	if d.Position != nil {
		resp.DriverLocation = &dto.DriverLocationResponse{
			Lat: d.Position.Lat, Lng: d.Position.Lng, UpdatedAt: dto.OptionalTime(d.PositionAt),
		}
	}
	resp.Driver = &dto.TrackingDriverResponse{
		FirstName:       d.FirstName(),
		Rating:          d.RatingAvg,
		ProfilePhotoURL: d.ProfilePhotoURL,
		Vehicle:         bookingVehicleResponse(d.BookingDriver),
	}
	return resp
}
