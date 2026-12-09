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
	ratingPath     = "/:booking_id/rating"
	receiptPath    = "/:booking_id/receipt"
	mePath         = "/me"
	myBookingsPath = "/bookings"
)

// AfterTripUseCase is what AfterTripController needs from the service layer.
type AfterTripUseCase interface {
	Rate(ctx context.Context, passengerID, bookingID string, in service.RatingInput) (model.Rating, error)
	Receipt(ctx context.Context, passengerID, bookingID string) (model.Receipt, error)
	History(ctx context.Context, passengerID string, in service.HistoryInput) (service.BookingHistory, error)
}

// AfterTripController serves api_contract/passenger/passenger_after_trip.yaml. The rating and
// history paths are shared with the Driver App in driver_after_trip.yaml; only the passenger side
// is built, behind the passenger token (README gap G-37).
type AfterTripController struct {
	afterTrip AfterTripUseCase
	auth      middleware.AccessTokenAuthenticator
}

// NewAfterTripController returns a controller whose routes need a passenger access token checked by auth.
func NewAfterTripController(afterTrip AfterTripUseCase, auth middleware.AccessTokenAuthenticator) *AfterTripController {
	return &AfterTripController{afterTrip: afterTrip, auth: auth}
}

// RegisterRoutes mounts POST /bookings/:booking_id/rating, GET /bookings/:booking_id/receipt and
// GET /me/bookings on the given group (e.g. /api/v1), behind the access token.
func (ctrl *AfterTripController) RegisterRoutes(rg *gin.RouterGroup) {
	requireToken := middleware.RequireAccessToken(ctrl.auth)
	bookings := rg.Group(bookingsPath, requireToken)
	bookings.POST(ratingPath, ctrl.rate)
	bookings.GET(receiptPath, ctrl.receipt)
	me := rg.Group(mePath, requireToken)
	me.GET(myBookingsPath, ctrl.history)
}

// rate handles POST /bookings/:booking_id/rating; 201 with the stored rating.
func (ctrl *AfterTripController) rate(c *gin.Context) {
	var req dto.RatingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperror.WriteBinding(c, err)
		return
	}
	rating, err := ctrl.afterTrip.Rate(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey),
		service.RatingInput{Stars: *req.Stars, Comment: req.Comment})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.RatingResponse{
		RatingID:  rating.ID,
		BookingID: rating.BookingID,
		Stars:     rating.Stars,
		CreatedAt: dto.FormatTime(&rating.CreatedAt),
	})
}

// receipt handles GET /bookings/:booking_id/receipt.
func (ctrl *AfterTripController) receipt(c *gin.Context) {
	receipt, err := ctrl.afterTrip.Receipt(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, receiptResponse(receipt))
}

// history handles GET /me/bookings.
func (ctrl *AfterTripController) history(c *gin.Context) {
	var query dto.BookingHistoryQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		httperror.WriteQueryBinding(c, err)
		return
	}
	history, err := ctrl.afterTrip.History(c.Request.Context(), middleware.UserID(c),
		service.HistoryInput{Page: query.Page, Limit: query.Limit, Status: query.Status})
	if err != nil {
		httperror.Write(c, err)
		return
	}
	items := make([]dto.BookingHistoryItemResponse, 0, len(history.Bookings))
	for _, b := range history.Bookings {
		items = append(items, dto.BookingHistoryItemResponse{
			BookingID:        b.ID,
			CreatedAt:        dto.FormatTime(&b.CreatedAt),
			Status:           string(b.Status),
			PickupLabel:      b.PickupPointLabel,
			DestinationLabel: b.DestLabel,
			FareTotal:        b.FareTotal,
		})
	}
	c.JSON(http.StatusOK, dto.BookingHistoryResponse{
		Page: history.Page, Limit: history.Limit, Total: history.Total, Items: items,
	})
}

// receiptResponse maps a receipt, already filtered by the service, to the contract body.
func receiptResponse(r model.Receipt) dto.ReceiptResponse {
	b := r.Booking
	resp := dto.ReceiptResponse{
		BookingID:        b.ID,
		Date:             dto.FormatDate(r.Date()),
		PickupLabel:      b.PickupPointLabel,
		DestinationLabel: b.DestLabel,
		DistanceKM:       b.DistanceKM,
		DurationMin:      b.DurationMin,
		Fare: dto.FareResponse{
			Base: b.FareBase, Distance: b.FareDistance, Time: b.FareTime, BookingFee: b.BookingFee, Total: b.FareTotal,
		},
		Refunds:   make([]dto.RefundResponse, 0, len(r.Refunds)),
		TotalPaid: r.TotalPaid(),
	}
	if r.Driver != nil {
		firstName := r.Driver.FirstName()
		vehicle := bookingVehicleResponse(*r.Driver)
		resp.DriverFirstName, resp.Vehicle = &firstName, &vehicle
	}
	if r.Payment != nil {
		resp.Payment = &dto.ReceiptPaymentResponse{Method: r.Payment.Method, PaidAt: dto.OptionalTime(r.Payment.PaidAt)}
	}
	for _, refund := range r.Refunds {
		resp.Refunds = append(resp.Refunds, dto.RefundResponse{
			Amount:    refund.Amount,
			Status:    string(refund.Status),
			Reason:    refund.Reason,
			CreatedAt: dto.FormatTime(&refund.CreatedAt),
		})
	}
	return resp
}
