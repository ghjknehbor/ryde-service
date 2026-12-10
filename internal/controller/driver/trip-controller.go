package driver

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"
)

const (
	currentBookingPath    = "/drivers/me/current-booking"
	tripBookingsPath      = "/bookings"
	bookingIDKey          = "booking_id"
	passengerLocationPath = "/:" + bookingIDKey + "/passenger-location"
	arrivedPath           = "/:" + bookingIDKey + "/arrived"
	startPath             = "/:" + bookingIDKey + "/start"
	completePath          = "/:" + bookingIDKey + "/complete"
)

// TripUseCase is what TripController needs from the service layer.
type TripUseCase interface {
	CurrentBooking(ctx context.Context, driverID string) (*model.CurrentBooking, error)
	PassengerLocation(ctx context.Context, driverID, bookingID string) (model.PassengerPosition, error)
	Arrive(ctx context.Context, driverID, bookingID string, position model.LatLng) (model.TripStep, error)
	Start(ctx context.Context, driverID, bookingID string) (model.TripStep, error)
	Complete(ctx context.Context, driverID, bookingID string, position model.LatLng, reason *model.CompleteReason) (model.CompletedTrip, error)
}

// TripController serves the Driver Trip endpoints of api_contract/driver/driver_trip.yaml except
// the cancel, which drivers share with passengers (booking.CancelController). The driver is always
// the owner of the access token; a booking of another driver is not found.
type TripController struct {
	trips TripUseCase
	auth  middleware.AccessTokenAuthenticator
}

// NewTripController returns a controller whose routes need an access token checked by auth, which
// must be bound to the DRIVER role.
func NewTripController(trips TripUseCase, auth middleware.AccessTokenAuthenticator) *TripController {
	return &TripController{trips: trips, auth: auth}
}

// RegisterRoutes mounts GET /drivers/me/current-booking, GET /bookings/{id}/passenger-location and
// POST /bookings/{id}/arrived, /start and /complete on the given group (e.g. /api/v1), behind the
// access token. The passenger's POST /bookings/{id}/passenger-location shares the path, not the method.
func (ctrl *TripController) RegisterRoutes(rg *gin.RouterGroup) {
	requireToken := middleware.RequireAccessToken(ctrl.auth)
	rg.GET(currentBookingPath, requireToken, ctrl.currentBooking)
	bookings := rg.Group(tripBookingsPath, requireToken)
	bookings.GET(passengerLocationPath, ctrl.passengerLocation)
	bookings.POST(arrivedPath, ctrl.arrived)
	bookings.POST(startPath, ctrl.start)
	bookings.POST(completePath, ctrl.complete)
}

// currentBooking handles GET /drivers/me/current-booking: 200 with the booking, 204 without one.
func (ctrl *TripController) currentBooking(c *gin.Context) {
	current, err := ctrl.trips.CurrentBooking(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	if current == nil {
		c.Status(http.StatusNoContent)
		return
	}
	b := current.Booking
	c.JSON(http.StatusOK, dto.CurrentBookingResponse{
		BookingID:   b.ID,
		Status:      string(b.Status),
		Pickup:      dto.DriverPickupResponse{Label: b.PickupPointLabel, Lat: b.PickupLat, Lng: b.PickupLng, Note: b.PickupNote},
		Destination: dto.OfferDestination{Label: b.DestLabel, Lat: b.DestLat, Lng: b.DestLng},
		Route:       dto.TripRouteResponse{DistanceKM: b.DistanceKM, DurationMin: b.DurationMin, Polyline: b.RoutePolyline},
		Passenger: dto.OfferPassengerResponse{
			FirstName:      current.Passenger.FirstName(),
			Rating:         current.Passenger.RatingAvg,
			PassengerCount: b.PassengerCount,
		},
		FareTotal:  b.FareTotal,
		AssignedAt: dto.OptionalTime(b.AssignedAt),
	})
}

// passengerLocation handles GET /bookings/{id}/passenger-location.
func (ctrl *TripController) passengerLocation(c *gin.Context) {
	p, err := ctrl.trips.PassengerLocation(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	resp := dto.PassengerPositionResponse{
		Sharing:           p.Sharing,
		AccuracyM:         p.AccuracyM,
		DistanceToPickupM: p.DistanceToPickupM,
		UpdatedAt:         dto.OptionalTime(p.UpdatedAt),
	}
	if p.Point != nil {
		resp.Lat, resp.Lng = &p.Point.Lat, &p.Point.Lng
	}
	c.JSON(http.StatusOK, resp)
}

// arrived handles POST /bookings/{id}/arrived.
func (ctrl *TripController) arrived(c *gin.Context) {
	var req dto.TripPositionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	step, err := ctrl.trips.Arrive(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey), tripPosition(req))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	allowedFrom := model.NoShowAllowedFrom(step.At)
	c.JSON(http.StatusOK, dto.ArrivedResponse{
		BookingID:         step.BookingID,
		Status:            string(step.Status),
		ArrivedAt:         dto.FormatTime(&step.At),
		NoShowAllowedFrom: dto.FormatTime(&allowedFrom),
	})
}

// start handles POST /bookings/{id}/start. The contract defines no request body.
func (ctrl *TripController) start(c *gin.Context) {
	step, err := ctrl.trips.Start(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.StartTripResponse{BookingID: step.BookingID, Status: string(step.Status), StartedAt: dto.FormatTime(&step.At)})
}

// complete handles POST /bookings/{id}/complete.
func (ctrl *TripController) complete(c *gin.Context) {
	var req dto.CompleteTripRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	var reason *model.CompleteReason
	if req.Reason != nil {
		r := model.CompleteReason(*req.Reason)
		reason = &r
	}
	done, err := ctrl.trips.Complete(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey), tripPosition(req.TripPositionRequest), reason)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	p := done.Payout
	c.JSON(http.StatusOK, dto.CompleteTripResponse{
		BookingID:   done.BookingID,
		Status:      string(done.Status),
		CompletedAt: dto.FormatTime(&done.At),
		Payout: dto.PayoutResponse{
			GrossAmount: p.Gross, BookingFee: p.BookingFee, CommissionAmount: p.Commission, NetAmount: p.Net,
			Status: string(done.PayoutStatus),
		},
	})
}

// tripPosition reads the position of a bound trip step body (binding made both pointers non-nil).
func tripPosition(req dto.TripPositionRequest) model.LatLng {
	return model.LatLng{Lat: *req.Lat, Lng: *req.Lng}
}
