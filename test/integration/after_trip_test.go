//go:build integration

// Integration tests for internal/repository/after_trip.go against PostgreSQL with migrations 0001 to
// 0004 applied (see repository_test.go for how to run them). Ratings run through the real
// AfterTripService, so the rating rules are checked under the repository's booking lock.
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/service"
)

// completedTrip returns a paid booking of a new passenger and driver, completed at completedAt.
func completedTrip(t *testing.T, pool *pgxpool.Pool, completedAt time.Time) (model.Booking, string) {
	t.Helper()
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 4, time.Now())
	b := newDraft(t, pool, repository.NewBookingRepository(pool), pickup, 1)
	assignPaid(t, pool, b, driverID, completedAt.Add(-30*time.Minute))
	const complete = `
		UPDATE bookings SET status = 'completed', started_at = $2, completed_at = $3 WHERE id = $1`
	if _, err := pool.Exec(context.Background(), complete, b.ID, completedAt.Add(-25*time.Minute), completedAt); err != nil {
		t.Fatalf("complete booking: %v", err)
	}
	b.Status, b.CompletedAt, b.DriverID = model.BookingStatusCompleted, &completedAt, &driverID
	return b, driverID
}

func newAfterTripService(pool *pgxpool.Pool) *service.AfterTripService {
	return service.NewAfterTripService(repository.NewAfterTripRepository(pool), nil)
}

func driverRating(t *testing.T, pool *pgxpool.Pool, driverID string) (*float64, int) {
	t.Helper()
	var avg *float64
	var count int
	const query = `SELECT rating_avg::float8, rating_count FROM drivers WHERE id = $1`
	if err := pool.QueryRow(context.Background(), query, driverID).Scan(&avg, &count); err != nil {
		t.Fatalf("read driver rating: %v", err)
	}
	return avg, count
}

func ratingRows(t *testing.T, pool *pgxpool.Pool, bookingID string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM ratings WHERE booking_id = $1`, bookingID).Scan(&n); err != nil {
		t.Fatalf("count ratings: %v", err)
	}
	return n
}

func TestAfterTrip_RateStoresRatingAndUpdatesDriver(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	b, driverID := completedTrip(t, pool, time.Now().Add(-time.Hour))
	comment := " Very easy pickup. "

	got, err := svc.Rate(context.Background(), b.PassengerID, b.ID, service.RatingInput{Stars: 4, Comment: &comment})

	if err != nil {
		t.Fatalf("Rate: %v", err)
	}
	if got.ID == "" || got.BookingID != b.ID || got.Stars != 4 || got.RaterType != model.ActorTypePassenger ||
		got.Comment == nil || *got.Comment != "Very easy pickup." {
		t.Errorf("rating = %+v, want 4 stars by the passenger with the trimmed comment", got)
	}
	avg, count := driverRating(t, pool, driverID)
	if avg == nil || *avg != 4 || count != 1 {
		t.Errorf("driver rating = %v / %d, want 4.00 / 1", avg, count)
	}
}

func TestAfterTrip_DriverAverageOverSeveralTrips(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	first, driverID := completedTrip(t, pool, time.Now().Add(-time.Hour))
	second := newDraft(t, pool, repository.NewBookingRepository(pool), isolatedPickup(), 1)
	assignPaid(t, pool, second, driverID, time.Now().Add(-time.Hour))
	setBookingStatus(t, pool, second.ID, model.BookingStatusCompleted)
	if _, err := pool.Exec(context.Background(), `UPDATE bookings SET completed_at = now() WHERE id = $1`, second.ID); err != nil {
		t.Fatalf("complete second booking: %v", err)
	}

	for _, r := range []struct {
		b     model.Booking
		stars int
	}{{first, 5}, {second, 4}} {
		if _, err := svc.Rate(context.Background(), r.b.PassengerID, r.b.ID, service.RatingInput{Stars: r.stars}); err != nil {
			t.Fatalf("Rate %s: %v", r.b.ID, err)
		}
	}

	avg, count := driverRating(t, pool, driverID)
	if avg == nil || *avg != 4.5 || count != 2 {
		t.Errorf("driver rating = %v / %d, want 4.50 / 2", avg, count)
	}
}

func TestAfterTrip_RateRefusals(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	ctx := context.Background()

	t.Run("already rated", func(t *testing.T) {
		b, _ := completedTrip(t, pool, time.Now().Add(-time.Hour))
		if _, err := svc.Rate(ctx, b.PassengerID, b.ID, service.RatingInput{Stars: 5}); err != nil {
			t.Fatalf("first Rate: %v", err)
		}
		_, err := svc.Rate(ctx, b.PassengerID, b.ID, service.RatingInput{Stars: 1})
		if !errors.Is(err, model.ErrAlreadyRated) || ratingRows(t, pool, b.ID) != 1 {
			t.Errorf("second Rate: err %v, rows %d; want ErrAlreadyRated and one row", err, ratingRows(t, pool, b.ID))
		}
	})
	t.Run("window closed", func(t *testing.T) {
		b, _ := completedTrip(t, pool, time.Now().Add(-model.RatingWindow-time.Minute))
		_, err := svc.Rate(ctx, b.PassengerID, b.ID, service.RatingInput{Stars: 5})
		if !errors.Is(err, model.ErrRatingWindowClosed) || ratingRows(t, pool, b.ID) != 0 {
			t.Errorf("err %v; want ErrRatingWindowClosed and nothing stored", err)
		}
	})
	t.Run("not completed", func(t *testing.T) {
		b, _ := completedTrip(t, pool, time.Now())
		setBookingStatus(t, pool, b.ID, model.BookingStatusInTrip)
		_, err := svc.Rate(ctx, b.PassengerID, b.ID, service.RatingInput{Stars: 5})
		if !errors.Is(err, model.ErrBookingNotCompleted) {
			t.Errorf("err %v; want ErrBookingNotCompleted", err)
		}
	})
	t.Run("another passenger's booking", func(t *testing.T) {
		b, _ := completedTrip(t, pool, time.Now())
		_, err := svc.Rate(ctx, newPassenger(t, pool).ID, b.ID, service.RatingInput{Stars: 5})
		if !errors.Is(err, model.ErrBookingNotFound) {
			t.Errorf("err %v; want ErrBookingNotFound", err)
		}
	})
}

// TestAfterTrip_ParallelRatingsOfOneDriverBothCount rates two bookings of one driver at the same
// moment: the driver row lock makes the second recompute see the first rating (A3).
func TestAfterTrip_ParallelRatingsOfOneDriverBothCount(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	first, driverID := completedTrip(t, pool, time.Now().Add(-time.Hour))
	second := newDraft(t, pool, repository.NewBookingRepository(pool), isolatedPickup(), 1)
	assignPaid(t, pool, second, driverID, time.Now().Add(-time.Hour))
	const complete = `UPDATE bookings SET status = 'completed', completed_at = now() WHERE id = $1`
	if _, err := pool.Exec(context.Background(), complete, second.ID); err != nil {
		t.Fatalf("complete second booking: %v", err)
	}

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, r := range []struct {
		b     model.Booking
		stars int
	}{{first, 5}, {second, 2}} {
		wg.Go(func() {
			_, errs[i] = svc.Rate(context.Background(), r.b.PassengerID, r.b.ID, service.RatingInput{Stars: r.stars})
		})
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			t.Fatalf("Rate: %v", err)
		}
	}
	avg, count := driverRating(t, pool, driverID)
	if avg == nil || *avg != 3.5 || count != 2 {
		t.Errorf("driver rating = %v / %d, want 3.50 / 2", avg, count)
	}
}

// TestAfterTrip_ParallelRatingsStoreOne sends ratings of one booking at the same moment: the booking
// lock decides them one after the other, so exactly one is stored and the rest are ALREADY_RATED.
func TestAfterTrip_ParallelRatingsStoreOne(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	b, driverID := completedTrip(t, pool, time.Now().Add(-time.Hour))
	const parallel = 5

	errs := make([]error, parallel)
	var wg sync.WaitGroup
	for i := range parallel {
		wg.Go(func() {
			_, errs[i] = svc.Rate(context.Background(), b.PassengerID, b.ID, service.RatingInput{Stars: 3})
		})
	}
	wg.Wait()

	stored := 0
	for _, err := range errs {
		switch {
		case err == nil:
			stored++
		case !errors.Is(err, model.ErrAlreadyRated):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if stored != 1 || ratingRows(t, pool, b.ID) != 1 {
		t.Errorf("stored %d (rows %d), want exactly 1", stored, ratingRows(t, pool, b.ID))
	}
	if _, count := driverRating(t, pool, driverID); count != 1 {
		t.Errorf("driver rating_count = %d, want 1", count)
	}
}

func TestAfterTrip_ReceiptOfCompletedTrip(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	b, driverID := completedTrip(t, pool, time.Now().Add(-time.Hour))

	got, err := svc.Receipt(context.Background(), b.PassengerID, b.ID)

	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	if got.Booking.ID != b.ID || got.Driver == nil || got.Driver.ID != driverID || got.Driver.PlateNumber == nil {
		t.Errorf("receipt = %+v, want the booking with its driver and plate", got)
	}
	if got.Payment == nil || got.Payment.Amount != b.FareTotal || got.Payment.Method == nil || *got.Payment.Method != "gopay" {
		t.Errorf("payment = %+v, want the paid gopay payment of %d", got.Payment, b.FareTotal)
	}
	if len(got.Refunds) != 0 || got.TotalPaid() != b.FareTotal {
		t.Errorf("refunds %v, total paid %d; want none and %d", got.Refunds, got.TotalPaid(), b.FareTotal)
	}
}

// TestAfterTrip_ReceiptOfCancelledTripWithRefund: a paid booking cancelled after the free window has
// a partial refund; total_paid subtracts it only once it succeeded.
func TestAfterTrip_ReceiptOfCancelledTripWithRefund(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	b := cancelledPaidBooking(t, pool, 5*time.Minute)
	fee := cancelFeeOfBooking(t, pool, b)

	pending, err := svc.Receipt(context.Background(), b.PassengerID, b.ID)
	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	if len(pending.Refunds) != 1 || pending.Refunds[0].Status != model.RefundStatusPending ||
		pending.Refunds[0].Amount != b.FareTotal-fee || pending.TotalPaid() != b.FareTotal {
		t.Errorf("pending: refunds %+v, total paid %d; want one pending refund of %d and %d paid",
			pending.Refunds, pending.TotalPaid(), b.FareTotal-fee, b.FareTotal)
	}

	refundID := refundIDOf(t, pool, b.ID)
	if err := repository.NewPaymentRepository(pool).RecordRefundResult(context.Background(), refundID, true, time.Now()); err != nil {
		t.Fatalf("RecordRefundResult: %v", err)
	}
	settled, err := svc.Receipt(context.Background(), b.PassengerID, b.ID)
	if err != nil {
		t.Fatalf("Receipt after refund: %v", err)
	}
	if settled.Payment == nil || settled.TotalPaid() != fee {
		t.Errorf("settled: payment %+v, total paid %d; want the partially refunded payment and %d (the fee)",
			settled.Payment, settled.TotalPaid(), fee)
	}
}

// TestAfterTrip_ReceiptOfBookingCancelledBeforeAssignment: the driver accepted but the passenger
// cancelled before paying, so the receipt has no driver, no payment and nothing paid.
func TestAfterTrip_ReceiptOfBookingCancelledBeforeAssignment(t *testing.T) {
	pool := newPool(t)
	bookings := repository.NewBookingRepository(pool)
	now := time.Now()
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 4, now)
	b := newDraft(t, pool, bookings, pickup, 1)
	acceptByDriver(t, pool, b, driverID, now)
	if _, err := bookings.Cancel(context.Background(), cancelRequest(b, now)); err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	got, err := newAfterTripService(pool).Receipt(context.Background(), b.PassengerID, b.ID)

	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	if got.Driver != nil || got.Payment != nil || got.TotalPaid() != 0 || got.Date().IsZero() {
		t.Errorf("receipt = %+v; want no driver, no payment, 0 paid and the cancel date", got)
	}
}

// TestAfterTrip_ReceiptKeepsTheTripsVehicle: after the trip the driver changes car; the receipt still
// shows the car and plate of the trip (bookings.vehicle_id), not the driver's current one.
func TestAfterTrip_ReceiptKeepsTheTripsVehicle(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	b, driverID := completedTrip(t, pool, time.Now().Add(-time.Hour))
	var tripPlate string
	if err := pool.QueryRow(ctx, `SELECT plate_number FROM vehicles WHERE driver_id = $1`, driverID).Scan(&tripPlate); err != nil {
		t.Fatalf("read trip plate: %v", err)
	}
	// vehicles.driver_id is UNIQUE: hand the trip's car to a fresh driver (whose own car has no
	// bookings and is removed), then give the trip's driver a new car.
	other := placeDriver(t, pool, isolatedPickup(), model.VehicleTypeCar, 4, time.Now())
	newPlate := fmt.Sprintf("NEW %d", unique()%1e9)
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM vehicles WHERE driver_id = $1`, []any{other}},
		{`UPDATE vehicles SET driver_id = $2 WHERE driver_id = $1`, []any{driverID, other}},
		{`INSERT INTO vehicles (driver_id, vehicle_type, make, model, colour, year, plate_number, seats)
			VALUES ($1, 'car', 'Honda', 'Brio', 'Red', 2024, $2, 4)`, []any{driverID, newPlate}},
	} {
		if _, err := pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("change vehicle: %v", err)
		}
	}

	got, err := newAfterTripService(pool).Receipt(ctx, b.PassengerID, b.ID)

	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	if got.Driver == nil || got.Driver.PlateNumber == nil || *got.Driver.PlateNumber != tripPlate ||
		got.Driver.VehicleMake != "Toyota" {
		t.Errorf("receipt driver = %+v, want the trip's Toyota with plate %s", got.Driver, tripPlate)
	}
}

func TestAfterTrip_ReceiptRefusals(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	b, _ := completedTrip(t, pool, time.Now())

	if _, err := svc.Receipt(context.Background(), newPassenger(t, pool).ID, b.ID); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("other passenger: err %v; want ErrBookingNotFound", err)
	}
	setBookingStatus(t, pool, b.ID, model.BookingStatusInTrip)
	if _, err := svc.Receipt(context.Background(), b.PassengerID, b.ID); !errors.Is(err, model.ErrReceiptNotReady) {
		t.Errorf("in trip: err %v; want ErrReceiptNotReady", err)
	}
}

func TestAfterTrip_HistoryOrderFilterAndPaging(t *testing.T) {
	pool := newPool(t)
	svc := newAfterTripService(pool)
	bookings := repository.NewBookingRepository(pool)
	passengerID := newPassenger(t, pool).ID
	var ids []string // oldest first
	for range 3 {
		b := newDraftFor(t, bookings, passengerID, isolatedPickup(), 1)
		ids = append(ids, b.ID)
	}
	setBookingStatus(t, pool, ids[1], model.BookingStatusCancelled)
	newDraft(t, pool, bookings, isolatedPickup(), 1) // another passenger's booking stays out
	ctx := context.Background()

	all, err := svc.History(ctx, passengerID, service.HistoryInput{})
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if all.Total != 3 || len(all.Bookings) != 3 || all.Bookings[0].ID != ids[2] || all.Bookings[2].ID != ids[0] {
		t.Errorf("all: total %d, %d items, first %s; want 3, newest first", all.Total, len(all.Bookings), firstID(all))
	}

	limit, page := 1, 2
	second, err := svc.History(ctx, passengerID, service.HistoryInput{Page: &page, Limit: &limit})
	if err != nil || second.Total != 3 || len(second.Bookings) != 1 || second.Bookings[0].ID != ids[1] {
		t.Errorf("page 2 of 1: err %v, total %d, first %s; want the middle booking", err, second.Total, firstID(second))
	}

	status := string(model.BookingStatusCancelled)
	cancelled, err := svc.History(ctx, passengerID, service.HistoryInput{Status: &status})
	if err != nil || cancelled.Total != 1 || len(cancelled.Bookings) != 1 || cancelled.Bookings[0].ID != ids[1] {
		t.Errorf("cancelled: err %v, total %d, first %s; want only the cancelled booking", err, cancelled.Total, firstID(cancelled))
	}

	page = 99
	past, err := svc.History(ctx, passengerID, service.HistoryInput{Page: &page})
	if err != nil || past.Total != 3 || len(past.Bookings) != 0 {
		t.Errorf("past the end: err %v, total %d, %d items; want total 3 and no items", err, past.Total, len(past.Bookings))
	}
}

func firstID(h service.BookingHistory) string {
	if len(h.Bookings) == 0 {
		return "(none)"
	}
	return h.Bookings[0].ID
}
