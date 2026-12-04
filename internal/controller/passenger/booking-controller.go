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
	bookingsPath      = "/bookings"
	nearbyDriversPath = "/:booking_id/nearby-drivers"
	matchPath         = "/:booking_id/match"
	bookingIDKey      = "booking_id"
)

// BookingUseCase is what BookingController needs from the service layer.
type BookingUseCase interface {
	CreateDraft(ctx context.Context, passengerID string, in service.CreateBookingInput) (service.DraftBooking, error)
	NearbyDrivers(ctx context.Context, passengerID, bookingID string) (service.NearbyDrivers, error)
	Match(ctx context.Context, passengerID, bookingID string, in service.MatchInput) (model.OfferPlaced, error)
}

// BookingController serves api_contract/passenger/passenger_booking.yaml.
type BookingController struct {
	bookings BookingUseCase
	auth     middleware.AccessTokenAuthenticator
}

// NewBookingController returns a controller whose routes need a passenger access token checked by auth.
func NewBookingController(bookings BookingUseCase, auth middleware.AccessTokenAuthenticator) *BookingController {
	return &BookingController{bookings: bookings, auth: auth}
}

// RegisterRoutes mounts /bookings on the given group (e.g. /api/v1), behind the access token.
func (ctrl *BookingController) RegisterRoutes(rg *gin.RouterGroup) {
	bookings := rg.Group(bookingsPath, middleware.RequireAccessToken(ctrl.auth))
	bookings.POST("", ctrl.create)
	bookings.GET(nearbyDriversPath, ctrl.nearbyDrivers)
	bookings.POST(matchPath, ctrl.match)
}

// create handles POST /bookings (step 1, draft booking).
func (ctrl *BookingController) create(c *gin.Context) {
	var req dto.CreateBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	draft, err := ctrl.bookings.CreateDraft(c.Request.Context(), middleware.UserID(c), service.CreateBookingInput{
		Pickup: service.BookingPoint{
			PlaceID: req.Pickup.PlaceID, Label: req.Pickup.Label, Lat: *req.Pickup.Lat, Lng: *req.Pickup.Lng, Note: req.Pickup.Note,
		},
		Destination: service.BookingPoint{
			PlaceID: req.Destination.PlaceID, Label: req.Destination.Label, Lat: *req.Destination.Lat, Lng: *req.Destination.Lng,
		},
		VehicleType:    model.VehicleType(req.VehicleType),
		PassengerCount: req.PassengerCount,
	})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	b := draft.Booking
	c.JSON(http.StatusCreated, dto.CreateBookingResponse{
		BookingID:      b.ID,
		Status:         string(b.Status),
		VehicleType:    string(b.VehicleType),
		PassengerCount: b.PassengerCount,
		Route:          dto.RouteResponse{DistanceKM: b.DistanceKM, DurationMin: b.DurationMin, Polyline: draft.Route.Polyline},
		Fare: dto.FareResponse{
			Base: b.FareBase, Distance: b.FareDistance, Time: b.FareTime, BookingFee: b.BookingFee, Total: b.FareTotal,
		},
		ExpiresAt: dto.FormatTime(b.ExpiresAt),
	})
}

// nearbyDrivers handles GET /bookings/:booking_id/nearby-drivers (step 2a, manual mode).
func (ctrl *BookingController) nearbyDrivers(c *gin.Context) {
	nearby, err := ctrl.bookings.NearbyDrivers(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	cards := make([]dto.DriverCard, 0, len(nearby.Drivers))
	for _, d := range nearby.Drivers {
		cards = append(cards, driverCard(d))
	}
	c.JSON(http.StatusOK, dto.NearbyDriversResponse{RadiusKM: nearby.RadiusKM, Drivers: cards})
}

// match handles POST /bookings/:booking_id/match (step 2b).
func (ctrl *BookingController) match(c *gin.Context) {
	var req dto.MatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	mode := model.MatchMethod(req.Mode)
	placed, err := ctrl.bookings.Match(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey),
		service.MatchInput{Mode: mode, DriverID: req.DriverID})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	method := string(mode)
	resp := dto.MatchResponse{
		BookingID: placed.Booking.ID,
		Status:    string(placed.Booking.Status),
		Matching: dto.MatchingResponse{
			Method:         &method,
			OfferExpiresAt: dto.OptionalTime(&placed.Offer.ExpiresAt),
		},
	}
	if mode == model.MatchMethodManual {
		card := driverCard(placed.Driver)
		resp.OfferedDriver = &card
	}
	c.JSON(http.StatusOK, resp)
}

func driverCard(d model.NearbyDriver) dto.DriverCard {
	return dto.DriverCard{
		DriverID:        d.ID,
		FirstName:       d.FirstName(),
		Rating:          d.RatingAvg,
		ProfilePhotoURL: d.ProfilePhotoURL,
		Vehicle:         dto.VehicleResponse{Make: d.VehicleMake, Model: d.VehicleModel, Colour: d.VehicleColour},
		ETAMin:          d.ETAMin,
	}
}
