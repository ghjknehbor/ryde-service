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
)

// Handlers groups every HTTP handler the router mounts.
// Add a field here for each new feature (DriverHandler, BookingHandler, ...).
type Handlers struct {
	Passenger *handler.PassengerHandler
}

// NewRouter returns a Gin engine with logging, panic recovery, /health and the /api/v1 routes.
func NewRouter(h Handlers) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	router.GET(healthPath, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	api := router.Group(apiV1Prefix)
	h.Passenger.RegisterRoutes(api)

	return router
}
