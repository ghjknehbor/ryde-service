// Package server builds the Gin engine: middleware, health check and API routes.
package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/handler"
)

const (
	healthPath  = "/health"
	apiV1Prefix = "/api/v1"

	// maxRequestBodyBytes is far above the largest request (driver registration, under 2 KiB).
	maxRequestBodyBytes = 64 << 10
)

// Handlers groups every HTTP handler the router mounts.
// Add a field here for each new feature.
type Handlers struct {
	Passenger     *handler.PassengerHandler
	Driver        *handler.DriverHandler
	Booking       *handler.BookingHandler // passenger bookings, behind the passenger access token
	PassengerAuth *handler.AuthHandler    // bound to the PASSENGER role
	DriverAuth    *handler.AuthHandler    // bound to the DRIVER role
}

// NewRouter returns a Gin engine with logging, panic recovery, /health and the /api/v1 routes.
func NewRouter(h Handlers) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery(), handler.LimitRequestBody(maxRequestBodyBytes))

	router.GET(healthPath, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	api := router.Group(apiV1Prefix)
	h.Passenger.RegisterRoutes(api)
	h.Driver.RegisterRoutes(api)
	h.Booking.RegisterRoutes(api)
	h.PassengerAuth.RegisterRoutes(api.Group(handler.PassengerAuthPrefix))
	h.DriverAuth.RegisterRoutes(api.Group(handler.DriverAuthPrefix))

	return router
}
