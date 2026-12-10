//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/controller/booking"
	"ryde-service/internal/controller/driver"
	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/controller/system"
	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/service"
)

// The full trip flow of passenger_booking.yaml, passenger_payment.yaml, passenger_tracking.yaml,
// passenger_after_trip.yaml and driver_trip.yaml, driven over HTTP through the real controllers,
// services and repositories on PostgreSQL. Only Google (routes) and Midtrans (gateway) are stubs.

const (
	passengerTokenPrefix = "passenger:"
	driverTokenPrefix    = "driver:"
	flowReturnURL        = "ryde://payment-finished"
)

// prefixAuth accepts "<prefix><account id>" as the access token of that account, standing in for
// the JWT check of one role.
type prefixAuth struct {
	prefix string
	role   model.Role
}

func (a prefixAuth) Authenticate(token string) (string, error) {
	id, ok := strings.CutPrefix(token, a.prefix)
	if !ok || id == "" {
		return "", model.ErrUnauthorized
	}
	return id, nil
}

func (a prefixAuth) Role() model.Role { return a.role }

// flowClock is the one clock of every service and the worker in a flow; tests move it forward.
type flowClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *flowClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *flowClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// stubGateway stands in for Midtrans: every checkout is reported paid in full once notified.
type stubGateway struct {
	mu     sync.Mutex
	orders map[string]int64 // order ID → amount
}

func (g *stubGateway) CreateCheckout(_ context.Context, in model.CheckoutRequest) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.orders[in.OrderID] = in.Amount
	return "https://checkout.example/" + in.OrderID, nil
}

func (g *stubGateway) VerifySignature(string, string, string, string) bool { return true }

func (g *stubGateway) TransactionStatus(_ context.Context, orderID string) (model.GatewayStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	amount, ok := g.orders[orderID]
	return model.GatewayStatus{Found: ok, TransactionID: "tx-" + orderID, TransactionStatus: "settlement",
		GrossAmount: fmt.Sprintf("%d.00", amount), PaymentType: "gopay"}, nil
}

// lastOrderFor returns the order ID of the booking's latest checkout ("<booking id>-<attempt>").
func (g *stubGateway) lastOrderFor(bookingID string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	last := ""
	for id := range g.orders {
		if strings.HasPrefix(id, bookingID) && id > last {
			last = id
		}
	}
	return last
}

// tripFlow is one passenger, the real router of every endpoint involved, and the offer worker.
type tripFlow struct {
	t         *testing.T
	pool      *pgxpool.Pool
	clock     *flowClock
	router    *gin.Engine
	gateway   *stubGateway
	worker    *service.OfferExpiryWorker
	passenger model.Passenger
	pickup    model.LatLng
	dest      model.LatLng
}

func newTripFlow(t *testing.T) *tripFlow {
	t.Helper()
	pool := newPool(t)
	clock := &flowClock{now: time.Now()}
	now := clock.Now
	cipher := newTestFieldCipher(t)
	gateway := &stubGateway{orders: map[string]int64{}}
	pAuth := prefixAuth{prefix: passengerTokenPrefix, role: model.RolePassenger}
	dAuth := prefixAuth{prefix: driverTokenPrefix, role: model.RoleDriver}

	bookingRepo := repository.NewBookingRepository(pool)
	bookings := service.NewBookingService(bookingRepo, stubRoutes{}, now)
	payments := service.NewPaymentService(repository.NewPaymentRepository(pool), gateway, now)
	trips := service.NewDriverTripService(repository.NewDriverTripRepository(pool), cipher, now)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := router.Group("/api/v1")
	passenger.NewBookingController(bookings, pAuth).RegisterRoutes(api)
	passenger.NewPaymentController(payments, pAuth).RegisterRoutes(api)
	passenger.NewTrackingController(service.NewTrackingService(repository.NewTrackingRepository(pool), cipher, now), pAuth).RegisterRoutes(api)
	passenger.NewAfterTripController(service.NewAfterTripService(repository.NewAfterTripRepository(pool), now), pAuth).RegisterRoutes(api)
	system.NewPaymentWebhookController(payments).RegisterRoutes(api)
	driver.NewAvailabilityController(service.NewDriverAvailabilityService(repository.NewDriverRepository(pool), cipher, now), dAuth).RegisterRoutes(api)
	driver.NewOfferController(service.NewRideOfferService(repository.NewRideOfferRepository(pool), now), dAuth).RegisterRoutes(api)
	driver.NewTripController(trips, dAuth).RegisterRoutes(api)
	booking.NewCancelController(bookings, trips, pAuth, dAuth).RegisterRoutes(api)

	pickup := isolatedPickup()
	return &tripFlow{t: t, pool: pool, clock: clock, router: router, gateway: gateway,
		worker: service.NewOfferExpiryWorker(bookingRepo, now), passenger: newPassenger(t, pool),
		pickup: pickup, dest: model.LatLng{Lat: pickup.Lat + 0.1, Lng: pickup.Lng}}
}

func (f *tripFlow) passengerToken() string { return passengerTokenPrefix + f.passenger.ID }

func driverToken(driverID string) string { return driverTokenPrefix + driverID }

// placeDriverKMNorth places an available car driver km north of the pickup, seen now.
func (f *tripFlow) placeDriverKMNorth(km float64) string {
	f.t.Helper()
	return placeDriver(f.t, f.pool, kmNorth(f.pickup, km), model.VehicleTypeCar, 6, f.clock.Now())
}

// do sends one request with the token and checks the status; out (optional) receives the body.
func (f *tripFlow) do(token, method, path, body string, wantStatus int, out any) string {
	f.t.Helper()
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		f.t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, wantStatus)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			f.t.Fatalf("decode %s: %v", rec.Body, err)
		}
	}
	return rec.Body.String()
}

func pointBody(p model.LatLng) string {
	return fmt.Sprintf(`{"lat":%f,"lng":%f}`, p.Lat, p.Lng)
}

func (f *tripFlow) liveBody(p model.LatLng, extra string) string {
	return fmt.Sprintf(`{"lat":%f,"lng":%f,%s"recorded_at":"%s"}`, p.Lat, p.Lng, extra, f.clock.Now().Format(time.RFC3339Nano))
}

// createBooking creates a draft for the flow's passenger and returns its ID and fare total.
func (f *tripFlow) createBooking() (string, int64) {
	f.t.Helper()
	body := fmt.Sprintf(`{"pickup":{"label":"Main Lobby","lat":%f,"lng":%f},"destination":{"label":"ICE BSD Hall 5","lat":%f,"lng":%f},`+
		`"vehicle_type":"car","passenger_count":2}`, f.pickup.Lat, f.pickup.Lng, f.dest.Lat, f.dest.Lng)
	var created struct {
		BookingID string `json:"booking_id"`
		Fare      struct {
			Total int64 `json:"total"`
		} `json:"fare"`
	}
	f.do(f.passengerToken(), http.MethodPost, "/bookings", body, http.StatusCreated, &created)
	return created.BookingID, created.Fare.Total
}

// acceptOffer lets the driver read and accept their pending offer of the booking.
func (f *tripFlow) acceptOffer(driverID, bookingID string) string {
	f.t.Helper()
	var offer struct {
		OfferID   string `json:"offer_id"`
		BookingID string `json:"booking_id"`
	}
	f.do(driverToken(driverID), http.MethodGet, "/drivers/me/offers/current", "", http.StatusOK, &offer)
	if offer.BookingID != bookingID {
		f.t.Fatalf("driver %s is offered booking %s, want %s", driverID, offer.BookingID, bookingID)
	}
	var answer struct {
		DriverStatus string `json:"driver_status"`
	}
	f.do(driverToken(driverID), http.MethodPost, "/ride-offers/"+offer.OfferID+"/accept", "", http.StatusOK, &answer)
	return answer.DriverStatus
}

// pay opens a checkout and delivers the gateway's paid notification through the webhook.
func (f *tripFlow) pay(bookingID string) {
	f.t.Helper()
	f.do(f.passengerToken(), http.MethodPost, "/bookings/"+bookingID+"/payment", `{"return_url":"`+flowReturnURL+`"}`, http.StatusCreated, nil)
	order := f.gateway.lastOrderFor(bookingID)
	notification := fmt.Sprintf(`{"transaction_id":"tx-%s","order_id":"%s","status_code":"200","gross_amount":"%d.00",`+
		`"signature_key":"signed","transaction_status":"settlement","payment_type":"gopay"}`, order, order, f.gateway.orders[order])
	f.do("", http.MethodPost, "/webhooks/payments/midtrans", notification, http.StatusOK, nil)
}

// assignedBooking runs create → automatic match → accept → pay with one driver placed 0.5 km north.
func (f *tripFlow) assignedBooking() (bookingID, driverID string, fare int64) {
	f.t.Helper()
	driverID = f.placeDriverKMNorth(0.5)
	bookingID, fare = f.createBooking()
	f.do(f.passengerToken(), http.MethodPost, "/bookings/"+bookingID+"/match", `{"mode":"automatic"}`, http.StatusOK, nil)
	if got := f.acceptOffer(driverID, bookingID); got != "awaiting_payment" {
		f.t.Fatalf("driver status after accept = %s, want awaiting_payment", got)
	}
	f.pay(bookingID)
	return bookingID, driverID, fare
}

type flowBooking struct {
	Status   string `json:"status"`
	Matching struct {
		Method     *string `json:"method"`
		LastResult *string `json:"last_result"`
	} `json:"matching"`
	Driver *struct {
		DriverID string `json:"driver_id"`
	} `json:"driver"`
	Timestamps map[string]*string `json:"timestamps"`
}

func (f *tripFlow) passengerBooking(bookingID string) flowBooking {
	f.t.Helper()
	var b flowBooking
	f.do(f.passengerToken(), http.MethodGet, "/bookings/"+bookingID, "", http.StatusOK, &b)
	return b
}

func (f *tripFlow) driverStatus(driverID string) (status string, bookingID *string) {
	f.t.Helper()
	var s struct {
		DriverStatus string  `json:"driver_status"`
		BookingID    *string `json:"booking_id"`
	}
	f.do(driverToken(driverID), http.MethodGet, "/drivers/me/status", "", http.StatusOK, &s)
	return s.DriverStatus, s.BookingID
}

func (f *tripFlow) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		f.t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func (f *tripFlow) commissionPct(bookingID string) float64 {
	f.t.Helper()
	var pct float64
	const query = `SELECT f.commission_pct::float8 FROM bookings b JOIN fare_settings f ON f.id = b.fare_setting_id WHERE b.id = $1`
	if err := f.pool.QueryRow(context.Background(), query, bookingID).Scan(&pct); err != nil {
		f.t.Fatalf("read commission: %v", err)
	}
	return pct
}

// TestTripFlow_HappyPath goes from booking to rating: assignment, passenger location seen by the
// driver, driver trace, arrival, start, completion with payout, then the passenger's receipt and rating.
func TestTripFlow_HappyPath(t *testing.T) {
	f := newTripFlow(t)
	bookingID, driverID, fare := f.assignedBooking()
	dTok, pTok := driverToken(driverID), f.passengerToken()
	base := "/bookings/" + bookingID

	// Assigned: the driver sees the booking.
	if status, current := f.driverStatus(driverID); status != "on_booking" || current == nil || *current != bookingID {
		t.Fatalf("driver status = %s, booking %v; want on_booking with the booking", status, current)
	}
	var current struct {
		BookingID string `json:"booking_id"`
		Status    string `json:"status"`
		FareTotal int64  `json:"fare_total"`
		Passenger struct {
			FirstName      string `json:"first_name"`
			PassengerCount int    `json:"passenger_count"`
		} `json:"passenger"`
		AssignedAt *string `json:"assigned_at"`
		Route      struct {
			DistanceKM  float64 `json:"distance_km"`
			DurationMin int     `json:"duration_min"`
			Polyline    *string `json:"polyline"`
		} `json:"route"`
	}
	f.do(dTok, http.MethodGet, "/drivers/me/current-booking", "", http.StatusOK, &current)
	if current.BookingID != bookingID || current.Status != "assigned" || current.FareTotal != fare ||
		current.Passenger.FirstName != "IT" || current.Passenger.PassengerCount != 2 || current.AssignedAt == nil {
		t.Fatalf("current booking = %+v", current)
	}
	// The route stored with the draft: the same polyline POST /bookings gave the passenger (stubRoutes).
	if r := current.Route; r.DistanceKM != 12.4 || r.DurationMin != 28 || r.Polyline == nil || *r.Polyline != "rfme@cwpjS" {
		t.Fatalf("current booking route = %+v, want 12.4 km, 28 min and the draft's polyline", r)
	}

	// Passenger location: nothing shared yet, then a point 20 m from the pickup.
	type position struct {
		Sharing           bool     `json:"sharing"`
		Lat               *float64 `json:"lat"`
		DistanceToPickupM *int     `json:"distance_to_pickup_m"`
	}
	var pos position
	f.do(dTok, http.MethodGet, base+"/passenger-location", "", http.StatusOK, &pos)
	if pos.Sharing || pos.Lat != nil {
		t.Fatalf("before sharing = %+v, want sharing false", pos)
	}
	waiting := kmNorth(f.pickup, 0.02)
	f.do(pTok, http.MethodPost, base+"/passenger-location", f.liveBody(waiting, `"accuracy_m":12,`), http.StatusNoContent, nil)
	f.do(dTok, http.MethodGet, base+"/passenger-location", "", http.StatusOK, &pos)
	if !pos.Sharing || pos.DistanceToPickupM == nil || *pos.DistanceToPickupM != 20 {
		t.Fatalf("after sharing = %+v, want sharing at 20 m", pos)
	}

	// The driver's position goes to the trace while on the booking.
	f.clock.Advance(5 * time.Second)
	f.do(dTok, http.MethodPost, "/drivers/me/location", f.liveBody(kmNorth(f.pickup, 0.3), ""), http.StatusNoContent, nil)
	const traceQuery = `SELECT count(*) FROM trip_locations WHERE booking_id = $1 AND actor_type = 'driver'`
	if n := f.count(traceQuery, bookingID); n != 1 {
		t.Errorf("driver trace points = %d, want 1", n)
	}

	// Arrival: refused 300 m away (with the distance), accepted at the pickup.
	body := f.do(dTok, http.MethodPost, base+"/arrived", pointBody(kmNorth(f.pickup, 0.3)), http.StatusUnprocessableEntity, nil)
	if !strings.Contains(body, `"code":"TOO_FAR_FROM_PICKUP"`) || !strings.Contains(body, `"distance_m":300`) {
		t.Errorf("far arrival = %s", body)
	}
	var arrived struct {
		Status            string `json:"status"`
		ArrivedAt         string `json:"arrived_at"`
		NoShowAllowedFrom string `json:"no_show_allowed_from"`
	}
	f.do(dTok, http.MethodPost, base+"/arrived", pointBody(kmNorth(f.pickup, 0.05)), http.StatusOK, &arrived)
	if arrived.Status != "arrived" || arrived.NoShowAllowedFrom == "" {
		t.Fatalf("arrived = %+v", arrived)
	}
	f.do(dTok, http.MethodPost, base+"/arrived", pointBody(f.pickup), http.StatusConflict, nil) // only once

	// The passenger's tracking follows; a no-show is not yet allowed.
	var tracking struct {
		Status string `json:"status"`
		ETAMin *int   `json:"eta_min"`
	}
	f.do(pTok, http.MethodGet, base+"/tracking", "", http.StatusOK, &tracking)
	if tracking.Status != "arrived" || tracking.ETAMin == nil || *tracking.ETAMin != 0 {
		t.Errorf("tracking = %+v, want arrived with eta 0", tracking)
	}
	body = f.do(dTok, http.MethodPost, base+"/cancel", `{"reason":"passenger_no_show"}`, http.StatusUnprocessableEntity, nil)
	if !strings.Contains(body, `"code":"NO_SHOW_TOO_EARLY"`) || !strings.Contains(body, `"no_show_allowed_from":"`+arrived.NoShowAllowedFrom+`"`) {
		t.Errorf("early no-show = %s", body)
	}

	// Start: sharing closes, nobody can cancel.
	f.clock.Advance(time.Minute)
	var started struct {
		Status string `json:"status"`
	}
	f.do(dTok, http.MethodPost, base+"/start", "", http.StatusOK, &started)
	if started.Status != "in_trip" {
		t.Fatalf("start = %+v", started)
	}
	f.do(pTok, http.MethodPost, base+"/passenger-location", f.liveBody(waiting, ""), http.StatusConflict, nil)
	f.do(dTok, http.MethodGet, base+"/passenger-location", "", http.StatusConflict, nil)
	f.do(pTok, http.MethodPost, base+"/cancel", "", http.StatusConflict, nil)
	f.do(dTok, http.MethodPost, base+"/cancel", `{"reason":"vehicle_problem"}`, http.StatusConflict, nil)
	f.do(dTok, http.MethodPost, "/drivers/me/location", f.liveBody(kmNorth(f.pickup, 0.5), ""), http.StatusNoContent, nil)

	// Completion: refused far from the destination, then the payout at the destination.
	f.clock.Advance(20 * time.Minute)
	body = f.do(dTok, http.MethodPost, base+"/complete", pointBody(f.pickup), http.StatusUnprocessableEntity, nil)
	if !strings.Contains(body, `"code":"TOO_FAR_FROM_DESTINATION"`) {
		t.Errorf("far completion = %s", body)
	}
	var done struct {
		Status string `json:"status"`
		Payout struct {
			Gross      int64  `json:"gross_amount"`
			BookingFee int64  `json:"booking_fee"`
			Commission int64  `json:"commission_amount"`
			Net        int64  `json:"net_amount"`
			Status     string `json:"status"`
		} `json:"payout"`
	}
	f.do(dTok, http.MethodPost, base+"/complete", `{"lat":`+fmt.Sprint(f.dest.Lat)+`,"lng":`+fmt.Sprint(f.dest.Lng)+`,"reason":null}`, http.StatusOK, &done)
	want := model.CalculatePayout(fare, done.Payout.BookingFee, f.commissionPct(bookingID))
	if done.Status != "completed" || done.Payout.Gross != fare || done.Payout.Commission != want.Commission ||
		done.Payout.Net != want.Net || done.Payout.Status != "pending" {
		t.Fatalf("complete = %+v, want payout %+v", done, want)
	}

	// After: the driver is free, the trace has both points, the passenger rates and gets the receipt.
	if status, _ := f.driverStatus(driverID); status != "available" {
		t.Errorf("driver status after the trip = %s, want available", status)
	}
	f.do(dTok, http.MethodGet, "/drivers/me/current-booking", "", http.StatusNoContent, nil)
	if n := f.count(traceQuery, bookingID); n != 2 {
		t.Errorf("driver trace points = %d, want 2", n)
	}
	if n := f.count(`SELECT count(*) FROM payouts WHERE booking_id = $1 AND driver_id = $2 AND status = 'pending'`, bookingID, driverID); n != 1 {
		t.Errorf("payouts = %d, want 1", n)
	}
	b := f.passengerBooking(bookingID)
	for _, step := range []string{"assigned_at", "arrived_at", "started_at", "completed_at"} {
		if b.Timestamps[step] == nil {
			t.Errorf("timestamp %s is null", step)
		}
	}
	var receipt struct {
		TotalPaid int64 `json:"total_paid"`
	}
	f.do(pTok, http.MethodGet, base+"/receipt", "", http.StatusOK, &receipt)
	if receipt.TotalPaid != fare {
		t.Errorf("receipt total_paid = %d, want %d", receipt.TotalPaid, fare)
	}
	f.do(pTok, http.MethodPost, base+"/rating", `{"stars":5}`, http.StatusCreated, nil)
	f.do(dTok, http.MethodPost, base+"/start", "", http.StatusConflict, nil) // completed for good
}

// TestTripFlow_DriverCancelAfterPaymentRematches: the paid booking goes back to automatic offering,
// the offer worker offers it to the next driver (never the one who cancelled), who is assigned at
// once without a second payment and finishes with the passenger getting off early.
func TestTripFlow_DriverCancelAfterPaymentRematches(t *testing.T) {
	f := newTripFlow(t)
	bookingID, first, fare := f.assignedBooking()
	second := f.placeDriverKMNorth(1.5)
	base := "/bookings/" + bookingID

	f.do(driverToken(first), http.MethodPost, base+"/arrived", pointBody(f.pickup), http.StatusOK, nil)
	f.do(driverToken(first), http.MethodPost, base+"/cancel", "", http.StatusBadRequest, nil) // reason required
	var cancelled struct {
		Status       string `json:"status"`
		Rematching   bool   `json:"rematching"`
		DriverStatus string `json:"driver_status"`
	}
	f.do(driverToken(first), http.MethodPost, base+"/cancel", `{"reason":"vehicle_problem"}`, http.StatusOK, &cancelled)
	if cancelled.Status != "offering" || !cancelled.Rematching || cancelled.DriverStatus != "available" {
		t.Fatalf("driver cancel = %+v, want offering, rematching, available", cancelled)
	}

	// The passenger is back to "finding a driver"; the first driver lost the booking.
	b := f.passengerBooking(bookingID)
	if b.Status != "offering" || b.Driver != nil || b.Timestamps["assigned_at"] != nil || b.Timestamps["arrived_at"] != nil {
		t.Errorf("passenger booking after driver cancel = %+v", b)
	}
	f.do(driverToken(first), http.MethodGet, base+"/passenger-location", "", http.StatusNotFound, nil)
	f.do(driverToken(first), http.MethodGet, "/drivers/me/current-booking", "", http.StatusNoContent, nil)
	if n := f.count(`SELECT count(*) FROM cancellations WHERE booking_id = $1 AND cancelled_by = 'driver' AND fee_amount = 0`, bookingID); n != 1 {
		t.Errorf("driver cancellations = %d, want 1", n)
	}

	// The worker offers the next driver; accepting a paid booking assigns it at once.
	f.worker.Sweep(context.Background())
	f.do(driverToken(first), http.MethodGet, "/drivers/me/offers/current", "", http.StatusNoContent, nil)
	if got := f.acceptOffer(second, bookingID); got != "on_booking" {
		t.Fatalf("second driver after accept = %s, want on_booking", got)
	}
	if b := f.passengerBooking(bookingID); b.Status != "assigned" || b.Driver == nil || b.Driver.DriverID != second {
		t.Fatalf("passenger booking after re-match = %+v, want assigned to the second driver", b)
	}

	f.do(driverToken(second), http.MethodPost, base+"/arrived", pointBody(f.pickup), http.StatusOK, nil)
	f.do(driverToken(second), http.MethodPost, base+"/start", "", http.StatusOK, nil)
	var done struct {
		Payout struct {
			Gross int64 `json:"gross_amount"`
		} `json:"payout"`
	}
	f.do(driverToken(second), http.MethodPost, base+"/complete",
		fmt.Sprintf(`{"lat":%f,"lng":%f,"reason":"passenger_got_off_early"}`, f.pickup.Lat, f.pickup.Lng), http.StatusOK, &done)
	if done.Payout.Gross != fare {
		t.Errorf("payout gross = %d, want the full fare %d (D3)", done.Payout.Gross, fare)
	}
	if n := f.count(`SELECT count(*) FROM payments WHERE booking_id = $1 AND status = 'paid'`, bookingID); n != 1 {
		t.Errorf("paid payments = %d, want the one first payment", n)
	}
	if n := f.count(`SELECT count(*) FROM refunds r JOIN payments p ON p.id = r.payment_id WHERE p.booking_id = $1`, bookingID); n != 0 {
		t.Errorf("refunds = %d, want 0", n)
	}
}

// TestTripFlow_RematchWithNobodyLeftRefunds: a paid booking cancelled by its driver with no other
// driver nearby ends as no_driver with a full refund.
func TestTripFlow_RematchWithNobodyLeftRefunds(t *testing.T) {
	f := newTripFlow(t)
	bookingID, driverID, fare := f.assignedBooking()

	f.do(driverToken(driverID), http.MethodPost, "/bookings/"+bookingID+"/cancel", `{"reason":"driver_emergency"}`, http.StatusOK, nil)
	f.worker.Sweep(context.Background())

	if b := f.passengerBooking(bookingID); b.Status != "no_driver" {
		t.Fatalf("booking = %s, want no_driver", b.Status)
	}
	const refunds = `SELECT count(*) FROM refunds r JOIN payments p ON p.id = r.payment_id
		WHERE p.booking_id = $1 AND r.amount = $2 AND r.reason = 'no_driver'`
	if n := f.count(refunds, bookingID, fare); n != 1 {
		t.Errorf("full no_driver refunds = %d, want 1", n)
	}
}

// TestTripFlow_DriverCancelBeforePayment: manual goes back to draft with driver_cancelled, automatic
// is offered to the next driver; the driver is available again either way.
func TestTripFlow_DriverCancelBeforePayment(t *testing.T) {
	t.Run("manual", func(t *testing.T) {
		f := newTripFlow(t)
		driverID := f.placeDriverKMNorth(0.5)
		bookingID, _ := f.createBooking()
		f.do(f.passengerToken(), http.MethodPost, "/bookings/"+bookingID+"/match", `{"mode":"manual","driver_id":"`+driverID+`"}`, http.StatusOK, nil)
		f.acceptOffer(driverID, bookingID)

		var cancelled struct {
			Status     string `json:"status"`
			Rematching bool   `json:"rematching"`
		}
		f.do(driverToken(driverID), http.MethodPost, "/bookings/"+bookingID+"/cancel", `{"reason":"vehicle_problem"}`, http.StatusOK, &cancelled)

		b := f.passengerBooking(bookingID)
		if cancelled.Status != "draft" || cancelled.Rematching || b.Status != "draft" || b.Driver != nil ||
			b.Matching.LastResult == nil || *b.Matching.LastResult != "driver_cancelled" {
			t.Errorf("cancel = %+v, booking %+v; want draft with driver_cancelled", cancelled, b)
		}
		if status, _ := f.driverStatus(driverID); status != "available" {
			t.Errorf("driver status = %s, want available", status)
		}
		// The passenger can no longer pay for the released driver.
		f.do(f.passengerToken(), http.MethodPost, "/bookings/"+bookingID+"/payment", `{"return_url":"`+flowReturnURL+`"}`, http.StatusConflict, nil)
	})
	t.Run("automatic", func(t *testing.T) {
		f := newTripFlow(t)
		first, second := f.placeDriverKMNorth(0.5), f.placeDriverKMNorth(1.5)
		bookingID, _ := f.createBooking()
		f.do(f.passengerToken(), http.MethodPost, "/bookings/"+bookingID+"/match", `{"mode":"automatic"}`, http.StatusOK, nil)
		f.acceptOffer(first, bookingID)

		var cancelled struct {
			Status     string `json:"status"`
			Rematching bool   `json:"rematching"`
		}
		f.do(driverToken(first), http.MethodPost, "/bookings/"+bookingID+"/cancel", `{"reason":"driver_emergency"}`, http.StatusOK, &cancelled)
		if cancelled.Status != "offering" || cancelled.Rematching {
			t.Fatalf("cancel = %+v, want offering without rematching (nothing paid)", cancelled)
		}
		f.worker.Sweep(context.Background())
		if got := f.acceptOffer(second, bookingID); got != "awaiting_payment" {
			t.Errorf("second driver = %s, want awaiting_payment", got)
		}
		f.pay(bookingID)
		if b := f.passengerBooking(bookingID); b.Status != "assigned" || b.Driver == nil || b.Driver.DriverID != second {
			t.Errorf("booking = %+v, want assigned to the second driver", b)
		}
	})
}

// TestTripFlow_PassengerNoShow: five minutes after arriving the driver may cancel with
// passenger_no_show; the booking is cancelled and the passenger gets everything back (D1).
func TestTripFlow_PassengerNoShow(t *testing.T) {
	f := newTripFlow(t)
	bookingID, driverID, fare := f.assignedBooking()
	base := "/bookings/" + bookingID
	dTok := driverToken(driverID)

	f.do(dTok, http.MethodPost, base+"/cancel", `{"reason":"passenger_no_show"}`, http.StatusConflict, nil) // not arrived
	f.do(dTok, http.MethodPost, base+"/arrived", pointBody(f.pickup), http.StatusOK, nil)
	f.clock.Advance(model.NoShowWait)
	var cancelled struct {
		Status       string `json:"status"`
		Rematching   bool   `json:"rematching"`
		DriverStatus string `json:"driver_status"`
	}
	f.do(dTok, http.MethodPost, base+"/cancel", `{"reason":"passenger_no_show"}`, http.StatusOK, &cancelled)

	if cancelled.Status != "cancelled" || cancelled.Rematching || cancelled.DriverStatus != "available" {
		t.Fatalf("no-show cancel = %+v", cancelled)
	}
	var receipt struct {
		Refunds []struct {
			Amount int64  `json:"amount"`
			Reason string `json:"reason"`
		} `json:"refunds"`
		DriverFirstName *string `json:"driver_first_name"`
	}
	f.do(f.passengerToken(), http.MethodGet, base+"/receipt", "", http.StatusOK, &receipt)
	if len(receipt.Refunds) != 1 || receipt.Refunds[0].Amount != fare || receipt.Refunds[0].Reason != model.RefundReasonDriverCancel {
		t.Errorf("receipt refunds = %+v, want one full driver_cancel refund of %d", receipt.Refunds, fare)
	}
	if n := f.count(`SELECT count(*) FROM cancellations WHERE booking_id = $1 AND reason = 'passenger_no_show' AND fee_amount = 0`, bookingID); n != 1 {
		t.Errorf("no-show cancellations = %d, want 1 without fee", n)
	}
	f.do(dTok, http.MethodPost, base+"/cancel", `{"reason":"passenger_no_show"}`, http.StatusConflict, nil) // already cancelled
}

// TestTripFlow_OnlyTheBookingsDriver: another driver, a passenger token on a driver route and a
// driver token on a passenger route are all refused.
func TestTripFlow_OnlyTheBookingsDriver(t *testing.T) {
	f := newTripFlow(t)
	bookingID, _, _ := f.assignedBooking()
	other := f.placeDriverKMNorth(3)
	base := "/bookings/" + bookingID

	for _, r := range []struct{ method, path, body string }{
		{http.MethodGet, base + "/passenger-location", ""},
		{http.MethodPost, base + "/arrived", pointBody(f.pickup)},
		{http.MethodPost, base + "/start", ""},
		{http.MethodPost, base + "/complete", pointBody(f.dest)},
		{http.MethodPost, base + "/cancel", `{"reason":"vehicle_problem"}`},
	} {
		f.do(driverToken(other), r.method, r.path, r.body, http.StatusNotFound, nil)
	}
	f.do(f.passengerToken(), http.MethodPost, base+"/arrived", pointBody(f.pickup), http.StatusUnauthorized, nil)
	f.do(f.passengerToken(), http.MethodGet, "/drivers/me/current-booking", "", http.StatusUnauthorized, nil)
	f.do(driverToken(other), http.MethodGet, base+"/tracking", "", http.StatusUnauthorized, nil)
}

// TestTripFlow_ParallelStartAndPassengerCancel: the booking lock lets exactly one of a start and a
// passenger cancel of an arrived booking win.
func TestTripFlow_ParallelStartAndPassengerCancel(t *testing.T) {
	f := newTripFlow(t)
	bookingID, driverID, _ := f.assignedBooking()
	base := "/bookings/" + bookingID
	f.do(driverToken(driverID), http.MethodPost, base+"/arrived", pointBody(f.pickup), http.StatusOK, nil)

	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i, r := range []struct{ token, path string }{
		{driverToken(driverID), base + "/start"},
		{f.passengerToken(), base + "/cancel"},
	} {
		wg.Go(func() {
			req := httptest.NewRequest(http.MethodPost, "/api/v1"+r.path, strings.NewReader(""))
			req.Header.Set("Authorization", "Bearer "+r.token)
			rec := httptest.NewRecorder()
			f.router.ServeHTTP(rec, req)
			codes[i] = rec.Code
		})
	}
	wg.Wait()

	status := f.passengerBooking(bookingID).Status
	switch {
	case codes[0] == http.StatusOK && codes[1] == http.StatusConflict && status == "in_trip":
	case codes[0] == http.StatusConflict && codes[1] == http.StatusOK && status == "cancelled":
	default:
		t.Errorf("start %d, cancel %d, booking %s: want exactly one winner", codes[0], codes[1], status)
	}
}
