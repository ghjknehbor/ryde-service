//go:build integration

// Integration tests for internal/repository/tracking.go against PostgreSQL with migrations 0001 to
// 0004 applied (see repository_test.go for how to run them). Passenger location sharing runs through
// the real TrackingService and FieldCipher, so the stored columns are checked as they are written.
package integration_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/security"
	"ryde-service/internal/service"
)

const otherPassengerBooking = "11111111-1111-4111-8111-111111111111"

// assignedBookingWithDriver returns a booking in assigned whose driver was last seen at driverAt.
func assignedBookingWithDriver(t *testing.T, pool *pgxpool.Pool, driverAt model.LatLng, now time.Time) (model.Booking, string) {
	t.Helper()
	pickup := isolatedPickup()
	b := newDraft(t, pool, repository.NewBookingRepository(pool), pickup, 1)
	driverID := placeDriver(t, pool, driverAt, model.VehicleTypeCar, 4, now)
	assignPaid(t, pool, b, driverID, now)
	b.Status = model.BookingStatusAssigned
	return b, driverID
}

func setBookingStatus(t *testing.T, pool *pgxpool.Pool, bookingID string, status model.BookingStatus) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE bookings SET status = $2 WHERE id = $1`, bookingID, string(status)); err != nil {
		t.Fatalf("set status: %v", err)
	}
}

func newTestFieldCipher(t *testing.T) *security.FieldCipher {
	t.Helper()
	c, err := security.NewFieldCipher(make([]byte, security.AES256KeyLen))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	return c
}

type storedPoint struct {
	latEnc, lngEnc string
	accuracyM      *float64
	recordedAt     time.Time
	receivedAt     time.Time
}

func passengerPoints(t *testing.T, pool *pgxpool.Pool, bookingID string) []storedPoint {
	t.Helper()
	const query = `
		SELECT lat, lng, accuracy_m::float8, recorded_at, received_at FROM trip_locations
		WHERE booking_id = $1 AND actor_type = 'passenger' ORDER BY recorded_at`
	rows, err := pool.Query(context.Background(), query, bookingID)
	if err != nil {
		t.Fatalf("query points: %v", err)
	}
	defer rows.Close()
	var points []storedPoint
	for rows.Next() {
		var p storedPoint
		if err := rows.Scan(&p.latEnc, &p.lngEnc, &p.accuracyM, &p.recordedAt, &p.receivedAt); err != nil {
			t.Fatalf("scan point: %v", err)
		}
		points = append(points, p)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("points: %v", err)
	}
	return points
}

func TestTrackingRepository_GetTracking(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewTrackingRepository(pool)
	ctx := context.Background()
	now := time.Now()
	driverAt := model.LatLng{Lat: -6.302120, Lng: 106.641900}
	b, driverID := assignedBookingWithDriver(t, pool, driverAt, now)

	got, err := repo.GetTracking(ctx, b.ID, b.PassengerID)

	if err != nil {
		t.Fatalf("GetTracking: %v", err)
	}
	if got.Booking.Status != model.BookingStatusAssigned || got.Driver == nil || got.Driver.ID != driverID {
		t.Fatalf("tracking = %+v, want the assigned booking with its driver", got)
	}
	d := got.Driver
	if d.Position == nil || *d.Position != driverAt {
		t.Errorf("position = %v, want %v", d.Position, driverAt)
	}
	if d.PositionAt == nil || d.PositionAt.Sub(now).Abs() > time.Millisecond {
		t.Errorf("position at = %v, want %v", d.PositionAt, now)
	}
	if d.PlateNumber == nil || d.VehicleMake == "" || d.FirstName() != "Andi" {
		t.Errorf("driver = %+v, want vehicle with plate and name", d)
	}
}

func TestTrackingRepository_GetTrackingWithoutDriverOrPosition(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewTrackingRepository(pool)
	ctx := context.Background()

	draft := newDraft(t, pool, repository.NewBookingRepository(pool), isolatedPickup(), 1)
	got, err := repo.GetTracking(ctx, draft.ID, draft.PassengerID)
	if err != nil || got.Driver != nil || got.Booking.Status != model.BookingStatusDraft {
		t.Errorf("draft: tracking = %+v, err %v; want the draft without driver", got, err)
	}

	b, driverID := assignedBookingWithDriver(t, pool, isolatedPickup(), time.Now())
	if _, err := pool.Exec(ctx, `UPDATE drivers SET last_lat = NULL, last_lng = NULL, last_seen_at = NULL WHERE id = $1`, driverID); err != nil {
		t.Fatalf("clear position: %v", err)
	}
	got, err = repo.GetTracking(ctx, b.ID, b.PassengerID)
	if err != nil || got.Driver == nil || got.Driver.Position != nil || got.Driver.PositionAt != nil {
		t.Errorf("no position: driver = %+v, err %v; want the driver without position", got.Driver, err)
	}
}

func TestTrackingRepository_GetTrackingNotFound(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewTrackingRepository(pool)
	b, _ := assignedBookingWithDriver(t, pool, isolatedPickup(), time.Now())
	stranger := newPassenger(t, pool)

	for name, ids := range map[string][2]string{
		"another passenger": {b.ID, stranger.ID},
		"unknown booking":   {otherPassengerBooking, b.PassengerID},
		"not a UUID":        {"not-a-uuid", b.PassengerID},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := repo.GetTracking(context.Background(), ids[0], ids[1]); !errors.Is(err, model.ErrBookingNotFound) {
				t.Errorf("err = %v, want ErrBookingNotFound", err)
			}
		})
	}
}

func TestTrackingService_SharePassengerLocationStoresEncryptedPoints(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	cipher := newTestFieldCipher(t)
	start := time.Now().Truncate(time.Microsecond)
	now := start
	svc := service.NewTrackingService(repository.NewTrackingRepository(pool), cipher, func() time.Time { return now })
	b, _ := assignedBookingWithDriver(t, pool, isolatedPickup(), start)
	accuracy := 12.5
	first := model.PassengerLocation{Point: model.LatLng{Lat: -6.30461, Lng: 106.64389}, AccuracyM: &accuracy, RecordedAt: start.Add(-time.Second)}

	if err := svc.SharePassengerLocation(ctx, b.PassengerID, b.ID, first); err != nil {
		t.Fatalf("first point: %v", err)
	}

	// Within 5 s: refused, even with a later recorded_at.
	now = start.Add(4 * time.Second)
	second := model.PassengerLocation{Point: kmNorth(first.Point, 0.05), RecordedAt: start.Add(3 * time.Second)}
	if err := svc.SharePassengerLocation(ctx, b.PassengerID, b.ID, second); !errors.Is(err, model.ErrTooManyRequests) {
		t.Errorf("within 5 s: err = %v, want ErrTooManyRequests", err)
	}
	// After 10 s: a 1.1 km jump in 10 s is refused, a 50 m walk is stored.
	now = start.Add(10 * time.Second)
	jump := model.PassengerLocation{Point: kmNorth(first.Point, 1.1), RecordedAt: start.Add(9 * time.Second)}
	if err := svc.SharePassengerLocation(ctx, b.PassengerID, b.ID, jump); !errors.Is(err, model.ErrImplausibleLocation) {
		t.Errorf("jump: err = %v, want ErrImplausibleLocation", err)
	}
	second.RecordedAt = start.Add(9 * time.Second)
	if err := svc.SharePassengerLocation(ctx, b.PassengerID, b.ID, second); err != nil {
		t.Fatalf("second point: %v", err)
	}

	points := passengerPoints(t, pool, b.ID)
	if len(points) != 2 {
		t.Fatalf("stored %d points, want 2", len(points))
	}
	p := points[0]
	if p.latEnc == "-6.30461" || p.lngEnc == "106.64389" {
		t.Errorf("lat/lng stored in plain text")
	}
	lat, err := cipher.Decrypt(p.latEnc)
	if err != nil || lat != strconv.FormatFloat(first.Point.Lat, 'f', -1, 64) {
		t.Errorf("decrypted lat = %q, %v; want %v", lat, err, first.Point.Lat)
	}
	if p.accuracyM == nil || *p.accuracyM != accuracy || !p.recordedAt.Equal(first.RecordedAt) || !p.receivedAt.Equal(start) {
		t.Errorf("first point = %+v, want accuracy %v, recorded %v, received %v", p, accuracy, first.RecordedAt, start)
	}
	if points[1].accuracyM != nil || !points[1].receivedAt.Equal(now) {
		t.Errorf("second point = %+v, want no accuracy, received %v", points[1], now)
	}
}

func TestTrackingService_SharePassengerLocationOnlyWhileWaiting(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	now := time.Now()
	svc := service.NewTrackingService(repository.NewTrackingRepository(pool), newTestFieldCipher(t), func() time.Time { return now })
	point := model.PassengerLocation{Point: model.LatLng{Lat: -6.3, Lng: 106.6}, RecordedAt: now}

	tests := []struct {
		status model.BookingStatus
		want   error
	}{
		{model.BookingStatusArrived, nil},
		{model.BookingStatusInTrip, model.ErrLocationSharingClosed},
		{model.BookingStatusCancelled, model.ErrLocationSharingClosed},
		{model.BookingStatusDriverAccepted, model.ErrLocationSharingClosed},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			b, _ := assignedBookingWithDriver(t, pool, isolatedPickup(), now)
			setBookingStatus(t, pool, b.ID, tt.status)

			err := svc.SharePassengerLocation(ctx, b.PassengerID, b.ID, point)

			if (tt.want == nil && err != nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			wantStored := 0
			if tt.want == nil {
				wantStored = 1
			}
			if got := len(passengerPoints(t, pool, b.ID)); got != wantStored {
				t.Errorf("stored %d points, want %d", got, wantStored)
			}
		})
	}

	t.Run("another passenger's booking", func(t *testing.T) {
		b, _ := assignedBookingWithDriver(t, pool, isolatedPickup(), now)
		stranger := newPassenger(t, pool)
		if err := svc.SharePassengerLocation(ctx, stranger.ID, b.ID, point); !errors.Is(err, model.ErrBookingNotFound) {
			t.Errorf("err = %v, want ErrBookingNotFound", err)
		}
	})
}

// TestTrackingService_ParallelPassengerLocationsStoreOne sends several points of one booking at the
// same moment: the booking lock lets exactly one through, the others see it and get 429.
func TestTrackingService_ParallelPassengerLocationsStoreOne(t *testing.T) {
	const senders = 8
	pool := newPool(t)
	now := time.Now()
	svc := service.NewTrackingService(repository.NewTrackingRepository(pool), newTestFieldCipher(t), func() time.Time { return now })
	b, _ := assignedBookingWithDriver(t, pool, isolatedPickup(), now)

	var wg sync.WaitGroup
	errs := make([]error, senders)
	for i := range senders {
		wg.Go(func() {
			errs[i] = svc.SharePassengerLocation(context.Background(), b.PassengerID, b.ID,
				model.PassengerLocation{Point: model.LatLng{Lat: -6.3, Lng: 106.6}, RecordedAt: now.Add(time.Duration(i) * time.Millisecond)})
		})
	}
	wg.Wait()

	accepted := 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case !errors.Is(err, model.ErrTooManyRequests):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if accepted != 1 {
		t.Errorf("accepted %d points, want 1", accepted)
	}
	if got := len(passengerPoints(t, pool, b.ID)); got != 1 {
		t.Errorf("stored %d points, want 1", got)
	}
}
