//go:build integration

// Integration tests for internal/repository/driver_availability.go against PostgreSQL with
// migrations 0001 to 0004 applied (see repository_test.go for how to run them). Availability and
// location run through the real DriverAvailabilityService, so the rules and the row lock are
// checked together.
package integration_test

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/service"
)

const (
	unknownDriverID     = "22222222-2222-4222-8222-222222222222"
	coordinatePrecision = 1e-6 // drivers.last_lat and last_lng are NUMERIC(9, 6)
)

// driverIn creates a driver last seen at the point at seenAt and sets their availability.
func driverIn(t *testing.T, pool *pgxpool.Pool, availability model.DriverAvailability, at model.LatLng, seenAt time.Time) string {
	t.Helper()
	driverID := placeDriver(t, pool, at, model.VehicleTypeCar, 4, seenAt)
	setDriverAvailability(t, pool, driverID, availability)
	return driverID
}

func setDriverAvailability(t *testing.T, pool *pgxpool.Pool, driverID string, availability model.DriverAvailability) {
	t.Helper()
	const update = `UPDATE drivers SET availability = $2, availability_changed_at = now() WHERE id = $1`
	if _, err := pool.Exec(context.Background(), update, driverID, string(availability)); err != nil {
		t.Fatalf("set availability: %v", err)
	}
}

// insertOffer stores an offer of booking to the driver in status and returns its ID.
func insertOffer(t *testing.T, pool *pgxpool.Pool, bookingID, driverID string, status model.OfferStatus, expiresAt time.Time) string {
	t.Helper()
	const insert = `
		INSERT INTO ride_offers (booking_id, driver_id, status, expires_at)
		VALUES ($1, $2, $3, $4) RETURNING id`
	var id string
	if err := pool.QueryRow(context.Background(), insert, bookingID, driverID, string(status), expiresAt).Scan(&id); err != nil {
		t.Fatalf("insert offer: %v", err)
	}
	return id
}

type driverRow struct {
	availability model.DriverAvailability
	lat, lng     *float64
	lastSeenAt   *time.Time
}

func readDriverRow(t *testing.T, pool *pgxpool.Pool, driverID string) driverRow {
	t.Helper()
	const query = `SELECT availability, last_lat::float8, last_lng::float8, last_seen_at FROM drivers WHERE id = $1`
	var r driverRow
	if err := pool.QueryRow(context.Background(), query, driverID).Scan(&r.availability, &r.lat, &r.lng, &r.lastSeenAt); err != nil {
		t.Fatalf("read driver: %v", err)
	}
	return r
}

func newAvailabilityService(t *testing.T, pool *pgxpool.Pool) *service.DriverAvailabilityService {
	t.Helper()
	return service.NewDriverAvailabilityService(repository.NewDriverRepository(pool), newTestFieldCipher(t), nil)
}

func TestDriverRepository_GetDriverStatusPerAvailability(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	repo := repository.NewDriverRepository(pool)
	now := time.Now()

	t.Run("offered shows the pending offer", func(t *testing.T) {
		driverID := driverIn(t, pool, model.DriverAvailabilityOffered, isolatedPickup(), now)
		b := newDraft(t, pool, repository.NewBookingRepository(pool), isolatedPickup(), 1)
		expires := now.Add(service.OfferTTL)
		offerID := insertOffer(t, pool, b.ID, driverID, model.OfferStatusPending, expires)

		got, err := repo.GetDriverStatus(ctx, driverID)

		if err != nil || got.Availability != model.DriverAvailabilityOffered || got.OfferID == nil || *got.OfferID != offerID ||
			got.OfferExpiresAt == nil || !got.OfferExpiresAt.Equal(expires.Truncate(time.Microsecond)) || got.Since == nil {
			t.Errorf("GetDriverStatus() = %+v, %v; want offered with offer %s expiring %v", got, err, offerID, expires)
		}
	})

	t.Run("awaiting_payment shows the accepted offer and payment deadline", func(t *testing.T) {
		driverID := driverIn(t, pool, model.DriverAvailabilityAwaitingPayment, isolatedPickup(), now)
		b := newDraft(t, pool, repository.NewBookingRepository(pool), isolatedPickup(), 1)
		due := now.Add(3 * time.Minute)
		if _, err := pool.Exec(ctx, `UPDATE bookings SET payment_due_by = $2 WHERE id = $1`, b.ID, due); err != nil {
			t.Fatalf("set payment_due_by: %v", err)
		}
		offerID := insertOffer(t, pool, b.ID, driverID, model.OfferStatusAccepted, now)

		got, err := repo.GetDriverStatus(ctx, driverID)

		if err != nil || got.OfferID == nil || *got.OfferID != offerID || got.BookingID == nil || *got.BookingID != b.ID ||
			got.PaymentDueBy == nil || !got.PaymentDueBy.Equal(due.Truncate(time.Microsecond)) {
			t.Errorf("GetDriverStatus() = %+v, %v; want offer %s, booking %s, due %v", got, err, offerID, b.ID, due)
		}
	})

	t.Run("on_booking shows the booking", func(t *testing.T) {
		b, driverID := assignedBookingWithDriver(t, pool, isolatedPickup(), now)
		insertOffer(t, pool, b.ID, driverID, model.OfferStatusAccepted, now)

		got, err := repo.GetDriverStatus(ctx, driverID)

		if err != nil || got.Availability != model.DriverAvailabilityOnBooking || got.BookingID == nil || *got.BookingID != b.ID {
			t.Errorf("GetDriverStatus() = %+v, %v; want on_booking with booking %s", got, err, b.ID)
		}
	})

	t.Run("available ignores an expired offer", func(t *testing.T) {
		driverID := driverIn(t, pool, model.DriverAvailabilityAvailable, isolatedPickup(), now)
		b := newDraft(t, pool, repository.NewBookingRepository(pool), isolatedPickup(), 1)
		insertOffer(t, pool, b.ID, driverID, model.OfferStatusExpired, now)

		got, err := repo.GetDriverStatus(ctx, driverID)

		if err != nil || got.OfferID != nil || got.BookingID != nil {
			t.Errorf("GetDriverStatus() = %+v, %v; want no offer and no booking", got, err)
		}
	})
}

func TestDriverRepository_SinceFallsBackToCreatedAt(t *testing.T) {
	pool := newPool(t)
	driverID := placeDriver(t, pool, isolatedPickup(), model.VehicleTypeCar, 4, time.Now()) // availability_changed_at NULL
	var createdAt time.Time
	if err := pool.QueryRow(context.Background(), `SELECT created_at FROM drivers WHERE id = $1`, driverID).Scan(&createdAt); err != nil {
		t.Fatalf("read created_at: %v", err)
	}

	got, err := repository.NewDriverRepository(pool).GetDriverStatus(context.Background(), driverID)

	if err != nil || got.Since == nil || !got.Since.Equal(createdAt) {
		t.Errorf("GetDriverStatus() since = %v, %v; want created_at %v (the contract's since is never null)", got.Since, err, createdAt)
	}
}

func TestDriverRepository_UnknownDriverIsNotFound(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	repo := repository.NewDriverRepository(pool)
	allow := func(model.DriverState) (time.Time, error) { return time.Now(), nil }

	for _, id := range []string{unknownDriverID, "not-a-uuid"} {
		_, statusErr := repo.GetDriverStatus(ctx, id)
		_, availErr := newAvailabilityService(t, pool).SetAvailability(ctx, id, true)
		locErr := repo.RecordDriverLocation(ctx, id, model.DriverPoint{Point: model.LatLng{Lat: -6.3, Lng: 106.6}}, allow)

		for name, err := range map[string]error{"status": statusErr, "availability": availErr, "location": locErr} {
			if !errors.Is(err, model.ErrDriverNotFound) {
				t.Errorf("%s for %q: error = %v, want ErrDriverNotFound", name, id, err)
			}
		}
	}
}

func TestDriverAvailabilityService_SetAvailabilityStoresTheChange(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	svc := newAvailabilityService(t, pool)
	driverID := driverIn(t, pool, model.DriverAvailabilityOffline, isolatedPickup(), time.Now())

	online, err := svc.SetAvailability(ctx, driverID, true)
	if err != nil || online.Availability != model.DriverAvailabilityAvailable || online.Since == nil {
		t.Fatalf("go online = %+v, %v; want available with since", online, err)
	}
	if got := readDriverRow(t, pool, driverID).availability; got != model.DriverAvailabilityAvailable {
		t.Errorf("stored availability = %q, want available", got)
	}

	offline, err := svc.SetAvailability(ctx, driverID, false)
	if err != nil || offline.Availability != model.DriverAvailabilityOffline {
		t.Fatalf("go offline = %+v, %v; want offline", offline, err)
	}
	if got := readDriverRow(t, pool, driverID).availability; got != model.DriverAvailabilityOffline {
		t.Errorf("stored availability = %q, want offline", got)
	}
}

func TestDriverAvailabilityService_RejectedChangeStoresNothing(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	driverID := driverIn(t, pool, model.DriverAvailabilityOffered, isolatedPickup(), time.Now())

	_, err := newAvailabilityService(t, pool).SetAvailability(ctx, driverID, false)

	if !errors.Is(err, model.ErrPendingOffer) {
		t.Errorf("SetAvailability() error = %v, want ErrPendingOffer", err)
	}
	if got := readDriverRow(t, pool, driverID).availability; got != model.DriverAvailabilityOffered {
		t.Errorf("stored availability = %q, want offered unchanged", got)
	}
}

func TestDriverAvailabilityService_RecordLocationStoresThePosition(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	start := isolatedPickup()
	driverID := driverIn(t, pool, model.DriverAvailabilityAvailable, start, time.Now().Add(-time.Minute))
	point := kmNorth(start, 0.5) // 0.5 km in a minute is 30 km/h
	before := time.Now()

	err := newAvailabilityService(t, pool).RecordLocation(ctx, driverID, service.DriverLocation{Point: point, RecordedAt: time.Now()})

	if err != nil {
		t.Fatalf("RecordLocation() error = %v", err)
	}
	row := readDriverRow(t, pool, driverID)
	// last_lat and last_lng are NUMERIC(9, 6): compare to the stored precision.
	if row.lat == nil || math.Abs(*row.lat-point.Lat) > coordinatePrecision ||
		row.lng == nil || math.Abs(*row.lng-point.Lng) > coordinatePrecision ||
		row.lastSeenAt == nil || row.lastSeenAt.Before(before.Truncate(time.Microsecond)) {
		t.Errorf("stored %v,%v seen %v; want %+v seen after %v", row.lat, row.lng, row.lastSeenAt, point, before)
	}
}

func TestDriverAvailabilityService_RecordLocationWhileOfflineStoresNothing(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	seenAt := time.Now().Add(-time.Minute)
	driverID := driverIn(t, pool, model.DriverAvailabilityOffline, isolatedPickup(), seenAt)
	before := readDriverRow(t, pool, driverID)

	err := newAvailabilityService(t, pool).RecordLocation(ctx, driverID,
		service.DriverLocation{Point: isolatedPickup(), RecordedAt: time.Now()})

	if !errors.Is(err, model.ErrDriverOffline) {
		t.Errorf("RecordLocation() error = %v, want ErrDriverOffline", err)
	}
	if after := readDriverRow(t, pool, driverID); *after.lat != *before.lat || !after.lastSeenAt.Equal(*before.lastSeenAt) {
		t.Errorf("position changed from %+v to %+v while offline", before, after)
	}
}

func TestDriverAvailabilityService_ParallelLocationsStoreOne(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	svc := newAvailabilityService(t, pool)
	start := isolatedPickup()
	driverID := driverIn(t, pool, model.DriverAvailabilityAvailable, start, time.Now().Add(-time.Minute))
	const requests = 5

	var wg sync.WaitGroup
	errs := make([]error, requests)
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = svc.RecordLocation(ctx, driverID, service.DriverLocation{Point: start, RecordedAt: time.Now()})
		}()
	}
	wg.Wait()

	accepted := 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case !errors.Is(err, model.ErrTooManyRequests):
			t.Errorf("RecordLocation() error = %v, want nil or ErrTooManyRequests", err)
		}
	}
	if accepted != 1 {
		t.Errorf("accepted %d of %d parallel locations, want 1 (the row lock serializes them)", accepted, requests)
	}
}
