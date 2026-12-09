package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/booking"
	"ryde-service/internal/controller/driver"
	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/controller/system"
	"ryde-service/internal/server"
)

// TestNewRouter_RejectsOversizedBody sends a body over the 64 KiB cap. The controller is never
// reached with the full body; reading stops at the cap and the request is answered as a validation
// error.
func TestNewRouter_RejectsOversizedBody(t *testing.T) {
	router := newRouter()
	body := `{"identifier":"` + strings.Repeat("a", 70<<10) + `","password":"x"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/passenger/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"VALIDATION_ERROR"`) {
		t.Errorf("status = %d, body %s; want 400 VALIDATION_ERROR", rec.Code, rec.Body)
	}
}

func TestNewRouter_MountsFeatureRoutes(t *testing.T) {
	mounted := map[string]bool{}
	for _, r := range newRouter().Routes() {
		mounted[r.Method+" "+r.Path] = true
	}

	for _, want := range []string{
		"POST /api/v1/bookings/:booking_id/cancel",
		"POST /api/v1/bookings/:booking_id/payment",
		"POST /api/v1/webhooks/payments/:gateway",
		"GET /api/v1/places/search",
		"GET /api/v1/places/:place_id/entrances",
		"GET /api/v1/bookings/:booking_id",
		"GET /api/v1/bookings/:booking_id/tracking",
		"POST /api/v1/bookings/:booking_id/passenger-location",
		"POST /api/v1/bookings/:booking_id/rating",
		"GET /api/v1/bookings/:booking_id/receipt",
		"GET /api/v1/me/bookings",
		"PUT /api/v1/drivers/me/availability",
		"GET /api/v1/drivers/me/status",
		"POST /api/v1/drivers/me/location",
		"GET /api/v1/drivers/me/offers/current",
		"POST /api/v1/ride-offers/:offer_id/accept",
		"POST /api/v1/ride-offers/:offer_id/reject",
		"GET /api/v1/drivers/me/current-booking",
		"GET /api/v1/bookings/:booking_id/passenger-location",
		"POST /api/v1/bookings/:booking_id/arrived",
		"POST /api/v1/bookings/:booking_id/start",
		"POST /api/v1/bookings/:booking_id/complete",
	} {
		if !mounted[want] {
			t.Errorf("route %s not mounted", want)
		}
	}
}

func TestNewRouter_WebhookIsBodyCapped(t *testing.T) {
	body := `{"order_id":"` + strings.Repeat("a", 70<<10) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/payments/midtrans", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	newRouter().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 (body over the 64 KiB cap never reaches the service)", rec.Code)
	}
}

// newRouter mounts every controller without dependencies: enough to inspect routes and middleware.
func newRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	return server.NewRouter(server.Controllers{
		PassengerAuth:      passenger.NewAuthController(nil, nil),
		PassengerBooking:   passenger.NewBookingController(nil, nil),
		PassengerProfile:   passenger.NewProfileController(nil, nil, nil),
		PassengerPayment:   passenger.NewPaymentController(nil, nil),
		PassengerPlaces:    passenger.NewPlacesController(nil, nil),
		PassengerTracking:  passenger.NewTrackingController(nil, nil),
		PassengerAfterTrip: passenger.NewAfterTripController(nil, nil),
		DriverAuth:         driver.NewAuthController(nil, nil),
		DriverAvailability: driver.NewAvailabilityController(nil, nil),
		DriverOffer:        driver.NewOfferController(nil, nil),
		DriverProfile:      driver.NewProfileController(nil, nil, nil),
		DriverTrip:         driver.NewTripController(nil, nil),
		BookingCancel:      booking.NewCancelController(nil, nil, nil, nil),
		ProfilePhoto:       system.NewProfilePhotoController(nil),
		PaymentWebhook:     system.NewPaymentWebhookController(nil),
	})
}
