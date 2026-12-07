package passenger

import (
	"context"
	"errors"
	"io"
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
	bookingDetailPath = "/:booking_id"
	cancelPath        = "/:booking_id/cancel"
	bookingIDKey      = "booking_id"
)

// BookingUseCase is what BookingController needs from the service layer.
type BookingUseCase interface {
	CreateDraft(ctx context.Context, passengerID string, in service.CreateBookingInput) (service.DraftBooking, error)
	NearbyDrivers(ctx context.Context, passengerID, bookingID string) (service.NearbyDrivers, error)
	Match(ctx context.Context, passengerID, bookingID string, in service.MatchInput) (model.OfferPlaced, error)
	BookingDetail(ctx context.Context, passengerID, bookingID string) (model.BookingDetail, error)
	Cancel(ctx context.Context, passengerID, bookingID string, reason *string) (model.CancelResult, error)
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
	bookings.GET(bookingDetailPath, ctrl.getDetail)
	bookings.POST(cancelPath, ctrl.cancel)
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

// getDetail handles GET /bookings/:booking_id: the passenger's booking with its driver as far as the
// passenger may see them.
func (ctrl *BookingController) getDetail(c *gin.Context) {
	detail, err := ctrl.bookings.BookingDetail(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, bookingDetailResponse(detail))
}

// cancel handles POST /bookings/:booking_id/cancel. The body is optional: an empty body means no reason.
func (ctrl *BookingController) cancel(c *gin.Context) {
	var req dto.CancelBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		httperror.WriteBinding(c, err)
		return
	}
	result, err := ctrl.bookings.Cancel(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey), req.Reason)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.CancelBookingResponse{
		BookingID: result.BookingID,
		Status:    string(result.Status),
		Fee:       result.Fee,
		Refund:    result.Refund,
	})
}

// bookingDetailResponse maps a booking detail, already filtered by the service, to the contract body.
func bookingDetailResponse(d model.BookingDetail) dto.BookingDetailResponse {
	b := d.Booking
	matching := dto.MatchingResponse{
		Method:     optionalString(b.MatchMethod),
		LastResult: optionalString(b.MatchLastResult),
	}
	if d.PendingOffer != nil {
		matching.OfferExpiresAt = dto.OptionalTime(&d.PendingOffer.ExpiresAt)
	}
	return dto.BookingDetailResponse{
		BookingID:      b.ID,
		Status:         string(b.Status),
		Matching:       matching,
		VehicleType:    string(b.VehicleType),
		PassengerCount: b.PassengerCount,
		Pickup: dto.PickupResponse{
			PlaceID: b.PickupPlaceID, Label: b.PickupPointLabel, Lat: b.PickupLat, Lng: b.PickupLng, Note: b.PickupNote,
		},
		Destination: dto.DestinationResponse{PlaceID: b.DestPlaceID, Label: b.DestLabel, Lat: b.DestLat, Lng: b.DestLng},
		Route:       dto.RouteResponse{DistanceKM: b.DistanceKM, DurationMin: b.DurationMin},
		Fare: dto.FareResponse{
			Base: b.FareBase, Distance: b.FareDistance, Time: b.FareTime, BookingFee: b.BookingFee, Total: b.FareTotal,
		},
		Driver:       bookingDriverResponse(d.Driver),
		PaymentDueBy: dto.OptionalTime(b.PaymentDueBy),
		Timestamps: dto.BookingTimestampsResponse{
			CreatedAt:        dto.FormatTime(&b.CreatedAt),
			DriverAcceptedAt: dto.OptionalTime(b.DriverAcceptedAt),
			PaidAt:           dto.OptionalTime(b.PaidAt),
			AssignedAt:       dto.OptionalTime(b.AssignedAt),
			ArrivedAt:        dto.OptionalTime(b.ArrivedAt),
			StartedAt:        dto.OptionalTime(b.StartedAt),
			CompletedAt:      dto.OptionalTime(b.CompletedAt),
			CancelledAt:      dto.OptionalTime(b.CancelledAt),
		},
	}
}

// bookingDriverResponse maps the driver; nil (not visible to the passenger) stays nil, i.e. JSON null.
func bookingDriverResponse(d *model.BookingDriver) *dto.BookingDriverResponse {
	if d == nil {
		return nil
	}
	return &dto.BookingDriverResponse{
		DriverID:        d.ID,
		FirstName:       d.FirstName(),
		Rating:          d.RatingAvg,
		ProfilePhotoURL: d.ProfilePhotoURL,
		ETAMin:          d.ETAMin,
		Vehicle:         bookingVehicleResponse(*d),
	}
}

// bookingVehicleResponse maps the driver's vehicle with the plate number (nil stays JSON null).
func bookingVehicleResponse(d model.BookingDriver) dto.BookingVehicleResponse {
	return dto.BookingVehicleResponse{
		VehicleResponse: dto.VehicleResponse{Make: d.VehicleMake, Model: d.VehicleModel, Colour: d.VehicleColour},
		PlateNumber:     d.PlateNumber,
	}
}

// optionalString turns a nullable string enum (*model.MatchMethod, *model.MatchResult) into a
// nullable JSON string.
func optionalString[T ~string](v *T) *string {
	if v == nil {
		return nil
	}
	s := string(*v)
	return &s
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
