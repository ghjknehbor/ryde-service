package driver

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
)

const (
	currentOfferPath = "/drivers/me/offers/current"
	rideOffersPath   = "/ride-offers"
	offerIDKey       = "offer_id"
	acceptOfferPath  = "/:" + offerIDKey + "/accept"
	rejectOfferPath  = "/:" + offerIDKey + "/reject"
)

// OfferUseCase is what OfferController needs from the service layer.
type OfferUseCase interface {
	Current(ctx context.Context, driverID string) (*model.DriverOffer, error)
	Accept(ctx context.Context, driverID, offerID string) (model.OfferAnswer, error)
	Reject(ctx context.Context, driverID, offerID string, reason *string) (model.OfferAnswer, error)
}

// OfferController serves the Driver Offers endpoints of api_contract/driver/driver_trip.yaml. The
// driver is always the owner of the access token; an offer of another driver is not found.
type OfferController struct {
	offers OfferUseCase
	auth   middleware.AccessTokenAuthenticator
}

// NewOfferController returns a controller whose routes need an access token checked by auth, which
// must be bound to the DRIVER role.
func NewOfferController(offers OfferUseCase, auth middleware.AccessTokenAuthenticator) *OfferController {
	return &OfferController{offers: offers, auth: auth}
}

// RegisterRoutes mounts GET /drivers/me/offers/current, POST /ride-offers/{offer_id}/accept and
// POST /ride-offers/{offer_id}/reject on the given group (e.g. /api/v1), behind the access token.
func (ctrl *OfferController) RegisterRoutes(rg *gin.RouterGroup) {
	requireToken := middleware.RequireAccessToken(ctrl.auth)
	rg.GET(currentOfferPath, requireToken, ctrl.current)
	offers := rg.Group(rideOffersPath, requireToken)
	offers.POST(acceptOfferPath, ctrl.accept)
	offers.POST(rejectOfferPath, ctrl.reject)
}

// current handles GET /drivers/me/offers/current: 200 with the pending offer, 204 without one.
func (ctrl *OfferController) current(c *gin.Context) {
	offer, err := ctrl.offers.Current(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	if offer == nil {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(http.StatusOK, rideOfferResponse(*offer))
}

// accept handles POST /ride-offers/{offer_id}/accept. The contract defines no request body.
func (ctrl *OfferController) accept(c *gin.Context) {
	answer, err := ctrl.offers.Accept(c.Request.Context(), middleware.UserID(c), c.Param(offerIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.AcceptOfferResponse{
		OfferID:      answer.OfferID,
		Status:       string(answer.Status),
		BookingID:    answer.BookingID,
		DriverStatus: string(answer.DriverAvailability),
		PaymentDueBy: dto.OptionalTime(answer.PaymentDueBy),
	})
}

// reject handles POST /ride-offers/{offer_id}/reject; the body is optional.
func (ctrl *OfferController) reject(c *gin.Context) {
	var req dto.RejectOfferRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		httperror.WriteBinding(c, err)
		return
	}
	answer, err := ctrl.offers.Reject(c.Request.Context(), middleware.UserID(c), c.Param(offerIDKey), req.Reason)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.RejectOfferResponse{
		OfferID:      answer.OfferID,
		Status:       string(answer.Status),
		DriverStatus: string(answer.DriverAvailability),
	})
}

// rideOfferResponse maps a pending offer to the contract body.
func rideOfferResponse(o model.DriverOffer) dto.RideOfferResponse {
	b := o.Booking
	return dto.RideOfferResponse{
		OfferID:        o.Offer.ID,
		BookingID:      b.ID,
		Status:         string(o.Offer.Status),
		MatchMethod:    dto.OptionalString(b.MatchMethod),
		ExpiresAt:      dto.FormatTime(&o.Offer.ExpiresAt),
		ETAToPickupMin: o.Offer.ETAToPickupMin,
		Pickup: dto.DriverPickupResponse{
			Label: b.PickupPointLabel,
			Lat:   b.PickupLat,
			Lng:   b.PickupLng,
			Note:  b.PickupNote,
		},
		Destination: dto.OfferDestination{Label: b.DestLabel, Lat: b.DestLat, Lng: b.DestLng},
		Route:       dto.RouteResponse{DistanceKM: b.DistanceKM, DurationMin: b.DurationMin},
		Passenger: dto.OfferPassengerResponse{
			FirstName:      o.Passenger.FirstName(),
			Rating:         o.Passenger.RatingAvg,
			PassengerCount: b.PassengerCount,
		},
		FareTotal: b.FareTotal,
	}
}
