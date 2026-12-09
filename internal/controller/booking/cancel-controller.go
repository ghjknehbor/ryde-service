// Package booking holds the booking endpoints passengers and drivers share. The role is read from the
// access token, as the contracts say ("The same endpoint is used by drivers").
package booking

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
	bookingIDKey = "booking_id"
	// CancelPath is POST /bookings/{booking_id}/cancel of passenger_booking.yaml and driver_trip.yaml.
	CancelPath = "/bookings/:" + bookingIDKey + "/cancel"
)

// PassengerCanceller cancels a booking for its passenger (service.BookingService).
type PassengerCanceller interface {
	Cancel(ctx context.Context, passengerID, bookingID string, reason *string) (model.CancelResult, error)
}

// DriverCanceller cancels a booking for its driver (service.DriverTripService).
type DriverCanceller interface {
	Cancel(ctx context.Context, driverID, bookingID string, reason *string) (model.DriverCancelResult, error)
}

// CancelController serves POST /bookings/{booking_id}/cancel for both roles: the passenger's cancel
// (passenger_booking.yaml: optional reason, fee and refund) and the driver's (driver_trip.yaml:
// reason required, re-matching). Each role sees only its own bookings.
type CancelController struct {
	passengers    PassengerCanceller
	drivers       DriverCanceller
	passengerAuth middleware.RoleAuthenticator
	driverAuth    middleware.RoleAuthenticator
}

// NewCancelController returns a controller whose route accepts a passenger token (checked by
// passengerAuth) or a driver token (driverAuth).
func NewCancelController(passengers PassengerCanceller, drivers DriverCanceller,
	passengerAuth, driverAuth middleware.RoleAuthenticator) *CancelController {
	return &CancelController{passengers: passengers, drivers: drivers, passengerAuth: passengerAuth, driverAuth: driverAuth}
}

// RegisterRoutes mounts POST /bookings/{booking_id}/cancel on the given group (e.g. /api/v1), behind
// either role's access token.
func (ctrl *CancelController) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST(CancelPath, middleware.RequireAnyAccessToken(ctrl.passengerAuth, ctrl.driverAuth), ctrl.cancel)
}

// cancel binds the optional body and dispatches by the token's role. An empty body means no reason:
// fine for a passenger, REASON_REQUIRED for a driver (decided by the driver service).
func (ctrl *CancelController) cancel(c *gin.Context) {
	var req dto.CancelBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		httperror.WriteBinding(c, err)
		return
	}
	if middleware.Role(c) == model.RoleDriver {
		ctrl.cancelForDriver(c, req.Reason)
		return
	}
	ctrl.cancelForPassenger(c, req.Reason)
}

func (ctrl *CancelController) cancelForPassenger(c *gin.Context, reason *string) {
	result, err := ctrl.passengers.Cancel(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey), reason)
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

func (ctrl *CancelController) cancelForDriver(c *gin.Context, reason *string) {
	result, err := ctrl.drivers.Cancel(c.Request.Context(), middleware.UserID(c), c.Param(bookingIDKey), reason)
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.DriverCancelBookingResponse{
		BookingID:    result.BookingID,
		Status:       string(result.Status),
		Rematching:   result.Rematching,
		DriverStatus: string(result.DriverAvailability),
	})
}
