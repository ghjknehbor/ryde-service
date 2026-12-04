// Package server builds the Gin engine: middleware, health check and API routes.
package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/driver"
	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/middleware"
)

const (
	healthPath  = "/health"
	apiV1Prefix = "/api/v1"

	// maxRequestBodyBytes is far above the largest request (driver registration, under 2 KiB).
	maxRequestBodyBytes = 64 << 10
)

// Controllers groups every HTTP controller the router mounts, one per contract file.
// Add a field here for each new feature.
type Controllers struct {
	PassengerAuth    *passenger.AuthController    // passenger_auth.yaml, bound to the PASSENGER role
	PassengerBooking *passenger.BookingController // passenger_booking.yaml, behind the passenger access token
	PassengerProfile *passenger.ProfileController // GET /passengers/:id, in no contract yet (gap G-5)
	DriverAuth       *driver.AuthController       // driver_auth.yaml, bound to the DRIVER role
}

// NewRouter returns a Gin engine with logging, panic recovery, /health and the /api/v1 routes.
func NewRouter(ctrl Controllers) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery(), middleware.LimitRequestBody(maxRequestBodyBytes))

	router.GET(healthPath, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	api := router.Group(apiV1Prefix)
	ctrl.PassengerAuth.RegisterRoutes(api)
	ctrl.PassengerBooking.RegisterRoutes(api)
	ctrl.PassengerProfile.RegisterRoutes(api)
	ctrl.DriverAuth.RegisterRoutes(api)

	return router
}
