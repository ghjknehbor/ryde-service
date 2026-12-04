//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/service"
)

const flowAccessToken = "flow-token"

// fixedAuth accepts one token for one passenger, standing in for the JWT check.
type fixedAuth struct{ passengerID string }

func (a fixedAuth) Authenticate(token string) (string, error) {
	if token != flowAccessToken {
		return "", model.ErrUnauthorized
	}
	return a.passengerID, nil
}

// stubRoutes stands in for Google: the contract example route.
type stubRoutes struct{}

func (stubRoutes) ComputeRoute(context.Context, model.LatLng, model.LatLng, model.VehicleType) (model.Route, error) {
	return model.Route{DistanceKM: 12.4, DurationMin: 28, Polyline: "rfme@cwpjS"}, nil
}

// TestBookingFlow_CreateListMatchExpire drives the three endpoints over HTTP against the real
// repository, then lets the worker expire the unanswered manual offer.
func TestBookingFlow_CreateListMatchExpire(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	rider := newPassenger(t, pool)
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 1.4), model.VehicleTypeCar, 6, time.Now())

	clock := time.Now()
	now := func() time.Time { return clock }
	gin.SetMode(gin.TestMode)
	router := gin.New()
	passenger.NewBookingController(service.NewBookingService(repo, stubRoutes{}, now), fixedAuth{rider.ID}).
		RegisterRoutes(router.Group("/api/v1"))
	worker := service.NewOfferExpiryWorker(repo, now)

	createBody := fmt.Sprintf(`{"pickup":{"label":"Main Lobby","lat":%f,"lng":%f},"destination":{"lat":%f,"lng":%f},`+
		`"vehicle_type":"car","passenger_count":2}`, pickup.Lat, pickup.Lng, pickup.Lat+0.1, pickup.Lng)
	var created struct {
		BookingID string `json:"booking_id"`
		Status    string `json:"status"`
		Fare      struct {
			Total int64 `json:"total"`
		} `json:"fare"`
	}
	call(t, router, http.MethodPost, "/api/v1/bookings", createBody, http.StatusCreated, &created)
	if created.Status != "draft" || created.Fare.Total != 55600 {
		t.Fatalf("created = %+v, want draft with total 55600", created)
	}
	base := "/api/v1/bookings/" + created.BookingID

	var nearby struct {
		RadiusKM int `json:"radius_km"`
		Drivers  []struct {
			DriverID string `json:"driver_id"`
			ETAMin   int    `json:"eta_min"`
		} `json:"drivers"`
	}
	call(t, router, http.MethodGet, base+"/nearby-drivers", "", http.StatusOK, &nearby)
	if nearby.RadiusKM != 2 || len(nearby.Drivers) != 1 || nearby.Drivers[0].DriverID != driverID || nearby.Drivers[0].ETAMin != 5 {
		t.Fatalf("nearby = %+v, want the driver within 2 km, ETA 5 min", nearby)
	}

	var matched struct {
		Status        string `json:"status"`
		OfferedDriver *struct {
			DriverID string `json:"driver_id"`
		} `json:"offered_driver"`
	}
	call(t, router, http.MethodPost, base+"/match", `{"mode":"manual","driver_id":"`+driverID+`"}`, http.StatusOK, &matched)
	if matched.Status != "offering" || matched.OfferedDriver == nil || matched.OfferedDriver.DriverID != driverID {
		t.Fatalf("matched = %+v, want offering to the picked driver", matched)
	}
	call(t, router, http.MethodGet, base+"/nearby-drivers", "", http.StatusConflict, nil)

	clock = clock.Add(service.OfferTTL + time.Second)
	worker.Sweep(context.Background())

	got, err := repo.GetForPassenger(context.Background(), created.BookingID, rider.ID)
	if err != nil || got.Status != model.BookingStatusDraft || *got.MatchLastResult != model.MatchResultDriverNoResponse {
		t.Fatalf("after sweep = %+v, %v; want draft with driver_no_response", got, err)
	}
	if a := driverAvailability(t, pool, driverID); a != model.DriverAvailabilityAvailable {
		t.Errorf("driver availability = %s, want available", a)
	}
	call(t, router, http.MethodPost, base+"/match", `{"mode":"automatic"}`, http.StatusConflict, nil) // only driver already asked
}

func call(t *testing.T, router http.Handler, method, path, body string, wantStatus int, out any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+flowAccessToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, wantStatus)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("decode %s: %v", rec.Body, err)
		}
	}
}
