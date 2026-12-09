// Package server builds the Gin engine: middleware, health check and API routes.
package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/booking"
	"ryde-service/internal/controller/driver"
	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/controller/profile"
	"ryde-service/internal/controller/system"
	"ryde-service/internal/middleware"
)

const (
	healthPath = "/health"
	// APIV1Prefix is the group every API route is mounted on; photo links are built with it.
	APIV1Prefix = "/api/v1"

	// maxRequestBodyBytes is far above the largest request (driver registration, under 2 KiB).
	maxRequestBodyBytes = 64 << 10
)

// Controllers groups every HTTP controller the router mounts, one per contract file.
// Add a field here for each new feature.
type Controllers struct {
	PassengerAuth      *passenger.AuthController        // passenger_auth.yaml, bound to the PASSENGER role
	PassengerBooking   *passenger.BookingController     // passenger_booking.yaml, behind the passenger access token
	PassengerProfile   *passenger.ProfileController     // passenger_profile.yaml behind the passenger token, plus GET /passengers/:id (gap G-5)
	PassengerPayment   *passenger.PaymentController     // passenger_payment.yaml, behind the passenger access token
	PassengerPlaces    *passenger.PlacesController      // passenger_places.yaml, behind the passenger access token
	PassengerTracking  *passenger.TrackingController    // passenger_tracking.yaml, behind the passenger access token
	PassengerAfterTrip *passenger.AfterTripController   // passenger_after_trip.yaml, behind the passenger access token
	DriverAuth         *driver.AuthController           // driver_auth.yaml, bound to the DRIVER role
	DriverAvailability *driver.AvailabilityController   // driver_availability.yaml, behind the driver access token
	DriverOffer        *driver.OfferController          // driver_trip.yaml (offers), behind the driver access token
	DriverProfile      *driver.ProfileController        // driver_profile.yaml, behind the driver access token
	DriverTrip         *driver.TripController           // driver_trip.yaml (trip steps), behind the driver access token
	BookingCancel      *booking.CancelController        // cancel of passenger_booking.yaml and driver_trip.yaml, either role's token
	ProfilePhoto       *system.ProfilePhotoController   // public photo links of both profile contracts, no token
	PaymentWebhook     *system.PaymentWebhookController // system_payment_webhook.yaml, signed by the gateway, no token
}

// NewRouter returns a Gin engine with logging, panic recovery, /health and the /api/v1 routes.
func NewRouter(ctrl Controllers) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery(), middleware.LimitRequestBody(maxRequestBodyBytes, map[string]int64{
		APIV1Prefix + passenger.PhotoRoute: profile.PhotoBodyBytes,
		APIV1Prefix + driver.PhotoRoute:    profile.PhotoBodyBytes,
	}))

	router.GET(healthPath, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	api := router.Group(APIV1Prefix)
	ctrl.PassengerAuth.RegisterRoutes(api)
	ctrl.PassengerBooking.RegisterRoutes(api)
	ctrl.PassengerProfile.RegisterRoutes(api)
	ctrl.PassengerPayment.RegisterRoutes(api)
	ctrl.PassengerPlaces.RegisterRoutes(api)
	ctrl.PassengerTracking.RegisterRoutes(api)
	ctrl.PassengerAfterTrip.RegisterRoutes(api)
	ctrl.DriverAuth.RegisterRoutes(api)
	ctrl.DriverAvailability.RegisterRoutes(api)
	ctrl.DriverOffer.RegisterRoutes(api)
	ctrl.DriverProfile.RegisterRoutes(api)
	ctrl.DriverTrip.RegisterRoutes(api)
	ctrl.BookingCancel.RegisterRoutes(api)
	ctrl.ProfilePhoto.RegisterRoutes(api)
	ctrl.PaymentWebhook.RegisterRoutes(api)

	return router
}
