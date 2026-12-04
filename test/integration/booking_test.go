//go:build integration

// Integration tests for internal/repository/booking.go against PostgreSQL with migrations 0001 to
// 0003 applied (see repository_test.go for how to run them). Each test places its pickup at a random
// spot and takes its drivers offline when it ends, so no driver of another test or earlier run is
// available within 5 km.
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/service"
)

const degreesLatPerKM = 1 / 111.195 // one km north, in degrees of latitude

// isolatedPickup returns a random spot on a grid of 700 x 1000 points 0.1° (about 11 km) apart,
// so tests rarely share one. Sharing is harmless anyway: placeDriver takes its drivers offline
// when the test ends, so no driver of another test or run is still available there.
func isolatedPickup() model.LatLng {
	return model.LatLng{Lat: -40 + float64(rand.IntN(700))*0.1, Lng: 20 + float64(rand.IntN(1000))*0.1}
}

// kmNorth returns the point km kilometres north of p.
func kmNorth(p model.LatLng, km float64) model.LatLng {
	return model.LatLng{Lat: p.Lat + km*degreesLatPerKM, Lng: p.Lng}
}

// placeDriver creates an available driver whose last location is at, seen at seenAt.
func placeDriver(t *testing.T, pool *pgxpool.Pool, at model.LatLng, vehicleType model.VehicleType, seats int, seenAt time.Time) string {
	t.Helper()
	n := unique()
	d, v := newDriver(n, fmt.Sprintf("it-drv-%d@example.com", n), fmt.Sprintf("IT %d", n), vehicleType, seats)
	d.FullName = "Andi Pratama"
	created, _, err := repository.NewDriverRepository(pool).CreateWithVehicle(context.Background(), d, v)
	if err != nil {
		t.Fatalf("create driver: %v", err)
	}
	const update = `UPDATE drivers SET availability = 'available', last_lat = $2, last_lng = $3, last_seen_at = $4 WHERE id = $1`
	if _, err := pool.Exec(context.Background(), update, created.ID, at.Lat, at.Lng, seenAt); err != nil {
		t.Fatalf("place driver: %v", err)
	}
	t.Cleanup(func() {
		// Offline, not deleted: offers and bookings reference the driver.
		const offline = `UPDATE drivers SET availability = 'offline' WHERE id = $1`
		if _, err := pool.Exec(context.Background(), offline, created.ID); err != nil {
			t.Errorf("take driver offline: %v", err)
		}
	})
	return created.ID
}

// newDraft stores a draft car booking for a new passenger at pickup.
func newDraft(t *testing.T, pool *pgxpool.Pool, repo *repository.BookingRepository, pickup model.LatLng, passengers int) model.Booking {
	t.Helper()
	return newDraftFor(t, repo, newPassenger(t, pool).ID, pickup, passengers)
}

// newDraftFor stores a draft car booking for the given passenger at pickup.
func newDraftFor(t *testing.T, repo *repository.BookingRepository, passengerID string, pickup model.LatLng, passengers int) model.Booking {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	setting, err := repo.CurrentFareSetting(ctx, model.VehicleTypeCar, now)
	if err != nil {
		t.Fatalf("CurrentFareSetting: %v (is migration 0002 applied?)", err)
	}
	fare := service.CalculateFare(setting, model.Route{DistanceKM: 12.4, DurationMin: 28})
	expires := now.Add(service.BookingTTL)
	b, err := repo.CreateDraft(ctx, model.Booking{
		PassengerID: passengerID, VehicleType: model.VehicleTypeCar, PassengerCount: passengers,
		PickupLat: pickup.Lat, PickupLng: pickup.Lng, DestLat: pickup.Lat + 0.1, DestLng: pickup.Lng,
		DistanceKM: 12.4, DurationMin: 28, FareSettingID: setting.ID, FareBase: fare.Base, FareDistance: fare.Distance,
		FareTime: fare.Time, BookingFee: fare.BookingFee, FareTotal: fare.Total, ExpiresAt: &expires, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	return b
}

func driverAvailability(t *testing.T, pool *pgxpool.Pool, driverID string) model.DriverAvailability {
	t.Helper()
	var a model.DriverAvailability
	if err := pool.QueryRow(context.Background(), `SELECT availability FROM drivers WHERE id = $1`, driverID).Scan(&a); err != nil {
		t.Fatalf("read driver: %v", err)
	}
	return a
}

func eventCount(t *testing.T, pool *pgxpool.Pool, bookingID string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM booking_events WHERE booking_id = $1`, bookingID).Scan(&n); err != nil {
		t.Fatalf("count events: %v", err)
	}
	return n
}

func reload(t *testing.T, repo *repository.BookingRepository, b model.Booking) model.Booking {
	t.Helper()
	got, err := repo.GetForPassenger(context.Background(), b.ID, b.PassengerID)
	if err != nil {
		t.Fatalf("GetForPassenger: %v", err)
	}
	return got
}

func matchStart(b model.Booking, method model.MatchMethod, driverID *string, now time.Time) model.MatchStart {
	search := service.DriverSearchFor(b, now)
	search.DriverID = driverID
	return model.MatchStart{PassengerID: b.PassengerID, Method: method, Search: search, Now: now, OfferExpiresAt: now.Add(service.OfferTTL)}
}

func TestBookingRepository_FareSeedAndDraft(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()

	car, carErr := repo.CurrentFareSetting(ctx, model.VehicleTypeCar, time.Now())
	_, bikeErr := repo.CurrentFareSetting(ctx, model.VehicleTypeMotorbike, time.Now())
	if carErr != nil || bikeErr != nil || car.BaseFare != 8000 || car.PerKM != 3000 || car.PerMin != 300 || car.BookingFee != 2000 {
		t.Fatalf("CurrentFareSetting = %+v, %v, %v; want the 0002 seed for car and motorbike", car, carErr, bikeErr)
	}

	draft := newDraft(t, pool, repo, isolatedPickup(), 2)

	got := reload(t, repo, draft)
	if got.Status != model.BookingStatusDraft || got.FareTotal != 55600 || got.DistanceKM != 12.4 || got.MatchMethod != nil {
		t.Errorf("stored draft = %+v, want draft, 55600, 12.4 km, no match method", got)
	}
	if _, err := repo.GetForPassenger(ctx, draft.ID, newPassenger(t, pool).ID); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("another passenger's GetForPassenger error = %v, want ErrBookingNotFound", err)
	}
	if _, err := repo.GetForPassenger(ctx, "not-a-uuid", draft.PassengerID); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("GetForPassenger(not a uuid) error = %v, want ErrBookingNotFound", err)
	}
	if n := eventCount(t, pool, draft.ID); n != 1 {
		t.Errorf("booking_events = %d, want 1 (created as draft)", n)
	}
}

func TestBookingRepository_NearbyDriversFilters(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	pickup := isolatedPickup()
	now := time.Now()
	near := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	farther := placeDriver(t, pool, kmNorth(pickup, 2.5), model.VehicleTypeCar, 4, now)
	placeDriver(t, pool, kmNorth(pickup, 0.3), model.VehicleTypeMotorbike, 1, now)               // wrong vehicle type
	placeDriver(t, pool, kmNorth(pickup, 0.4), model.VehicleTypeCar, 1, now)                     // too few seats
	placeDriver(t, pool, kmNorth(pickup, 0.2), model.VehicleTypeCar, 6, now.Add(-3*time.Minute)) // stale location
	placeDriver(t, pool, kmNorth(pickup, 5.5), model.VehicleTypeCar, 6, now)                     // beyond 5 km
	draft := newDraft(t, pool, repo, pickup, 2)
	search := service.DriverSearchFor(draft, now)
	search.Limit = service.NearbyDriversLimit

	got, err := repo.NearbyDrivers(context.Background(), search)

	if err != nil || len(got) != 2 || got[0].ID != near || got[1].ID != farther {
		t.Fatalf("NearbyDrivers = %+v, %v; want [near, farther]", got, err)
	}
	if got[0].DistanceKM < 0.49 || got[0].DistanceKM > 0.51 || got[0].ETAMin != 2 || got[0].VehicleMake != "Toyota" {
		t.Errorf("near driver = %+v, want 0.5 km, ETA 2 min at 20 km/h, vehicle filled", got[0])
	}
	if got[1].ETAMin != 8 || got[0].FirstName() != "Andi" {
		t.Errorf("farther ETA = %d, first name %q; want 8 min (2.5 km at 20 km/h), Andi", got[1].ETAMin, got[0].FirstName())
	}
}

func TestBookingRepository_ManualMatchThenNoResponse(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	pickup := isolatedPickup()
	now := time.Now()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	draft := newDraft(t, pool, repo, pickup, 2)

	placed, err := repo.StartMatch(ctx, matchStart(draft, model.MatchMethodManual, &driverID, now))

	if err != nil || placed.Booking.Status != model.BookingStatusOffering || placed.Driver.ID != driverID ||
		placed.Offer.Status != model.OfferStatusPending || *placed.Booking.MatchMethod != model.MatchMethodManual {
		t.Fatalf("StartMatch = %+v, %v; want offering to the picked driver", placed, err)
	}
	if a := driverAvailability(t, pool, driverID); a != model.DriverAvailabilityOffered {
		t.Errorf("driver availability = %s, want offered", a)
	}
	if _, err := repo.StartMatch(ctx, matchStart(draft, model.MatchMethodManual, &driverID, now)); !errors.Is(err, model.ErrInvalidStatus) {
		t.Errorf("second StartMatch error = %v, want ErrInvalidStatus (no longer a draft)", err)
	}
	other := newDraft(t, pool, repo, pickup, 2)
	if _, err := repo.StartMatch(ctx, matchStart(other, model.MatchMethodManual, &driverID, now)); !errors.Is(err, model.ErrDriverUnavailable) {
		t.Errorf("StartMatch on an offered driver error = %v, want ErrDriverUnavailable", err)
	}

	later := now.Add(service.OfferTTL + time.Second)
	if _, err := repo.ExpireDueOffers(ctx, later, 100); err != nil {
		t.Fatalf("ExpireDueOffers: %v", err)
	}

	got := reload(t, repo, draft)
	if got.Status != model.BookingStatusDraft || got.MatchLastResult == nil || *got.MatchLastResult != model.MatchResultDriverNoResponse {
		t.Errorf("after expiry booking = %s / %v, want draft / driver_no_response", got.Status, got.MatchLastResult)
	}
	if a := driverAvailability(t, pool, driverID); a != model.DriverAvailabilityAvailable {
		t.Errorf("driver availability = %s, want available", a)
	}
	if n := eventCount(t, pool, draft.ID); n != 3 {
		t.Errorf("booking_events = %d, want 3 (draft, offering, back to draft)", n)
	}
	nearby, err := repo.NearbyDrivers(ctx, service.DriverSearchFor(got, later))
	if err != nil || len(nearby) != 0 {
		t.Errorf("NearbyDrivers after no response = %+v, %v; want the driver left out", nearby, err)
	}
}

func TestBookingRepository_AutomaticMatchMovesThroughDrivers(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	pickup := isolatedPickup()
	now := time.Now()
	first := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	second := placeDriver(t, pool, kmNorth(pickup, 1.5), model.VehicleTypeCar, 6, now)
	draft := newDraft(t, pool, repo, pickup, 2)

	placed, err := repo.StartMatch(ctx, matchStart(draft, model.MatchMethodAutomatic, nil, now))
	if err != nil || placed.Driver.ID != first {
		t.Fatalf("StartMatch = %+v, %v; want the nearest driver", placed.Driver, err)
	}

	// The first driver does not answer: the booking stays offering and is stalled.
	now = now.Add(service.OfferTTL + time.Second)
	if _, err := repo.ExpireDueOffers(ctx, now, 100); err != nil {
		t.Fatalf("ExpireDueOffers: %v", err)
	}
	if got := reload(t, repo, draft); got.Status != model.BookingStatusOffering {
		t.Fatalf("after first expiry status = %s, want offering", got.Status)
	}
	if !containsBooking(t, repo, draft.ID) {
		t.Fatal("StalledAutomaticBookings does not list the booking")
	}
	next, err := repo.OfferNextDriver(ctx, service.DriverSearchFor(draft, now), now, now.Add(service.OfferTTL))
	if err != nil || next.Driver.ID != second {
		t.Fatalf("OfferNextDriver = %+v, %v; want the second driver", next.Driver, err)
	}
	if _, err := repo.OfferNextDriver(ctx, service.DriverSearchFor(draft, now), now, now.Add(service.OfferTTL)); !errors.Is(err, model.ErrInvalidStatus) {
		t.Errorf("OfferNextDriver with a pending offer error = %v, want ErrInvalidStatus", err)
	}

	// The second driver does not answer either: nobody is left.
	now = now.Add(service.OfferTTL + time.Second)
	if _, err := repo.ExpireDueOffers(ctx, now, 100); err != nil {
		t.Fatalf("ExpireDueOffers: %v", err)
	}
	if _, err := repo.OfferNextDriver(ctx, service.DriverSearchFor(draft, now), now, now.Add(service.OfferTTL)); !errors.Is(err, model.ErrNoDriverAvailable) {
		t.Fatalf("OfferNextDriver error = %v, want ErrNoDriverAvailable", err)
	}
	if got := reload(t, repo, draft); got.Status != model.BookingStatusNoDriver {
		t.Errorf("final status = %s, want no_driver", got.Status)
	}
	if a, b := driverAvailability(t, pool, first), driverAvailability(t, pool, second); a != model.DriverAvailabilityAvailable || b != model.DriverAvailabilityAvailable {
		t.Errorf("driver availability = %s, %s; want both available", a, b)
	}
}

func containsBooking(t *testing.T, repo *repository.BookingRepository, id string) bool {
	t.Helper()
	stalled, err := repo.StalledAutomaticBookings(context.Background(), 1000)
	if err != nil {
		t.Fatalf("StalledAutomaticBookings: %v", err)
	}
	for _, b := range stalled {
		if b.ID == id {
			return true
		}
	}
	return false
}

func TestBookingRepository_ExpiredDraftCannotBeMatched(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	pickup := isolatedPickup()
	placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, time.Now())
	draft := newDraft(t, pool, repo, pickup, 2)
	afterExpiry := draft.ExpiresAt.Add(time.Second)

	_, err := repo.StartMatch(context.Background(), matchStart(draft, model.MatchMethodAutomatic, nil, afterExpiry))

	if !errors.Is(err, model.ErrInvalidStatus) {
		t.Errorf("StartMatch after expiry error = %v, want ErrInvalidStatus", err)
	}
	if got := reload(t, repo, draft); got.Status != model.BookingStatusDraft {
		t.Errorf("status = %s, want draft unchanged", got.Status)
	}
}

func TestBookingRepository_OneActiveBookingPerPassenger(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	pickup := isolatedPickup()
	now := time.Now()
	placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	placeDriver(t, pool, kmNorth(pickup, 0.8), model.VehicleTypeCar, 6, now)
	passengerID := newPassenger(t, pool).ID
	first := newDraftFor(t, repo, passengerID, pickup, 2)
	second := newDraftFor(t, repo, passengerID, pickup, 2)

	if _, err := repo.StartMatch(ctx, matchStart(first, model.MatchMethodAutomatic, nil, now)); err != nil {
		t.Fatalf("first StartMatch: %v", err)
	}
	_, err := repo.StartMatch(ctx, matchStart(second, model.MatchMethodAutomatic, nil, now))

	if !errors.Is(err, model.ErrActiveBookingExists) {
		t.Errorf("second StartMatch error = %v, want ErrActiveBookingExists", err)
	}
	if got := reload(t, repo, second); got.Status != model.BookingStatusDraft {
		t.Errorf("second booking status = %s, want draft unchanged", got.Status)
	}
}

func TestBookingRepository_ParallelMatchesOfOnePassenger(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	pickup := isolatedPickup()
	now := time.Now()
	const parallel = 4
	for i := range parallel {
		placeDriver(t, pool, kmNorth(pickup, 0.2+float64(i)*0.2), model.VehicleTypeCar, 6, now)
	}
	passengerID := newPassenger(t, pool).ID
	drafts := make([]model.Booking, parallel)
	for i := range drafts {
		drafts[i] = newDraftFor(t, repo, passengerID, pickup, 2)
	}

	errs := make([]error, parallel)
	var wg sync.WaitGroup
	for i, d := range drafts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = repo.StartMatch(context.Background(), matchStart(d, model.MatchMethodAutomatic, nil, now))
		}()
	}
	wg.Wait()

	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, model.ErrActiveBookingExists):
			t.Errorf("StartMatch error = %v, want nil or ErrActiveBookingExists", err)
		}
	}
	if won != 1 {
		t.Errorf("%d bookings of one passenger started matching, want exactly 1", won)
	}
}

func TestBookingRepository_AutomaticWithNobodyEndsAsNoDriver(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	draft := newDraft(t, pool, repo, isolatedPickup(), 2)

	_, err := repo.StartMatch(context.Background(), matchStart(draft, model.MatchMethodAutomatic, nil, time.Now()))

	if !errors.Is(err, model.ErrNoDriverAvailable) {
		t.Fatalf("StartMatch error = %v, want ErrNoDriverAvailable", err)
	}
	got := reload(t, repo, draft)
	if got.Status != model.BookingStatusNoDriver || got.MatchMethod == nil || *got.MatchMethod != model.MatchMethodAutomatic {
		t.Errorf("booking = %s / %v, want no_driver / automatic (committed despite the error)", got.Status, got.MatchMethod)
	}
}

func TestBookingRepository_ParallelManualMatchesOnOneDriver(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	pickup := isolatedPickup()
	now := time.Now()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 6, now)
	const parallel = 5
	drafts := make([]model.Booking, parallel)
	for i := range drafts {
		drafts[i] = newDraft(t, pool, repo, pickup, 2)
	}

	errs := make([]error, parallel)
	var wg sync.WaitGroup
	for i, d := range drafts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = repo.StartMatch(context.Background(), matchStart(d, model.MatchMethodManual, &driverID, now))
		}()
	}
	wg.Wait()

	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, model.ErrDriverUnavailable):
			t.Errorf("StartMatch error = %v, want nil or ErrDriverUnavailable", err)
		}
	}
	if won != 1 {
		t.Errorf("%d bookings got the driver, want exactly 1", won)
	}
}
