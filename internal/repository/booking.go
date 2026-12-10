package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
)

const (
	// Partial unique indexes: at most one pending offer per driver and per booking.
	rideOffersPendingDriverIdx  = "ride_offers_pending_driver_idx"
	rideOffersPendingBookingIdx = "ride_offers_pending_booking_idx"
	// Partial unique index of migration 0003: one active booking per passenger.
	bookingsOneActivePerPassengerIdx = "bookings_one_active_per_passenger_idx"

	bookingColumns = `id, passenger_id, driver_id, vehicle_id, vehicle_type, passenger_count, match_method,
		match_last_result, status, pickup_place_id, pickup_point_label, pickup_lat, pickup_lng, pickup_note,
		dest_place_id, dest_label, dest_lat, dest_lng, distance_km, duration_min, route_polyline, fare_setting_id,
		fare_base, fare_distance, fare_time, booking_fee, fare_total, driver_accepted_at, payment_due_by,
		expires_at, paid_at, assigned_at, arrived_at, started_at, completed_at, cancelled_at,
		created_at, updated_at`

	numericOutOfRangeCode = "22003" // e.g. a route too long for bookings.distance_km

	// ride_offers.withdraw_reason values.
	withdrawPassengerCancelled = "passenger_cancelled"
	withdrawBookingExpired     = "booking_expired"

	// eligibleDriversQuery finds the drivers a booking may be offered to, nearest first.
	// Distance and ETA follow model.DistanceKM and model.ETAMinutes; there is no spatial index, the
	// filter on drivers_matchable_idx (status, availability) keeps the scan small.
	// Parameters: $1 booking, $2 vehicle type, $3 passenger count, $4 pickup lat, $5 pickup lng,
	// $6 max radius km, $7 seen since, $8 average speed km/h, $9 one driver or NULL, $10 limit,
	// $11 earth radius km, $12 minutes per hour.
	eligibleDriversQuery = `
		SELECT d.id, d.full_name, d.rating_avg::float8, d.profile_photo_url,
			v.id, v.make, v.model, v.colour, dist.km,
			GREATEST(1, CEIL(dist.km / $8::float8 * $12::float8))::int
		FROM drivers d
		JOIN vehicles v ON v.driver_id = d.id
		CROSS JOIN LATERAL (
			SELECT 2 * $11::float8 * ASIN(SQRT(
				POWER(SIN(RADIANS(d.last_lat::float8 - $4::float8) / 2), 2) +
				COS(RADIANS($4::float8)) * COS(RADIANS(d.last_lat::float8)) *
				POWER(SIN(RADIANS(d.last_lng::float8 - $5::float8) / 2), 2))) AS km
		) dist
		WHERE d.status = 'active'
			AND d.availability = 'available'
			AND d.deleted_at IS NULL
			AND d.last_lat IS NOT NULL AND d.last_lng IS NOT NULL
			AND d.last_seen_at >= $7
			AND v.vehicle_type = $2
			AND v.seats >= $3
			AND ($9::uuid IS NULL OR d.id = $9::uuid)
			AND NOT EXISTS (SELECT 1 FROM ride_offers o WHERE o.booking_id = $1 AND o.driver_id = d.id)
			AND dist.km <= $6::float8
		ORDER BY dist.km, d.id
		LIMIT $10`

	// lockDriversClause makes a match claim its driver: drivers another transaction is offering
	// right now are skipped instead of waited for.
	lockDriversClause        = ` FOR UPDATE OF d SKIP LOCKED`
	bookingForPassengerQuery = `SELECT ` + bookingColumns + ` FROM bookings WHERE id = $1 AND passenger_id = $2`
	bookingByIDQuery         = `SELECT ` + bookingColumns + ` FROM bookings WHERE id = $1`
	offerColumns             = `id, booking_id, driver_id, status, eta_to_pickup_min::int, sent_at, expires_at, answered_at, reject_reason, withdraw_reason`
)

var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// BookingRepository stores bookings, ride offers and their status history in PostgreSQL.
// Lock order in every transaction: booking, then offer, then driver, then payment.
type BookingRepository struct {
	pool *pgxpool.Pool
}

// NewBookingRepository returns a repository that uses the given pool.
func NewBookingRepository(pool *pgxpool.Pool) *BookingRepository {
	return &BookingRepository{pool: pool}
}

// CurrentFareSetting returns the fare setting in force for the vehicle type at now
// (valid_to IS NULL, the latest valid_from not after now).
func (r *BookingRepository) CurrentFareSetting(ctx context.Context, vehicleType model.VehicleType, now time.Time) (model.FareSetting, error) {
	const query = `
		SELECT id, vehicle_type, base_fare, per_km, per_min, min_fare, booking_fee, cancel_fee,
			commission_pct::float8, valid_from, valid_to
		FROM fare_settings
		WHERE vehicle_type = $1 AND valid_from <= $2 AND valid_to IS NULL
		ORDER BY valid_from DESC
		LIMIT 1`
	var f model.FareSetting
	err := r.pool.QueryRow(ctx, query, string(vehicleType), now).Scan(&f.ID, &f.VehicleType, &f.BaseFare,
		&f.PerKM, &f.PerMin, &f.MinFare, &f.BookingFee, &f.CancelFee, &f.CommissionPct, &f.ValidFrom, &f.ValidTo)
	if err != nil {
		// No row is a setup error (migration 0002 not applied), not a client error.
		return model.FareSetting{}, fmt.Errorf("repository: current fare setting for %s: %w", vehicleType, err)
	}
	return f, nil
}

// CreateDraft inserts a draft booking and its first status event in one transaction and
// returns it with the ID and timestamps set by the database.
func (r *BookingRepository) CreateDraft(ctx context.Context, b model.Booking) (model.Booking, error) {
	const insert = `
		INSERT INTO bookings (passenger_id, vehicle_type, passenger_count, status, pickup_place_id,
			pickup_point_label, pickup_lat, pickup_lng, pickup_note, dest_place_id, dest_label, dest_lat,
			dest_lng, distance_km, duration_min, fare_setting_id, fare_base, fare_distance, fare_time,
			booking_fee, fare_total, expires_at, created_at, updated_at, route_polyline)
		VALUES ($1, $2, $3, 'draft', $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18,
			$19, $20, $21, $22, $22, $23)
		RETURNING ` + bookingColumns
	var created model.Booking
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		created, err = scanBooking(tx.QueryRow(ctx, insert, b.PassengerID, string(b.VehicleType), b.PassengerCount,
			b.PickupPlaceID, b.PickupPointLabel, b.PickupLat, b.PickupLng, b.PickupNote, b.DestPlaceID, b.DestLabel,
			b.DestLat, b.DestLng, b.DistanceKM, b.DurationMin, b.FareSettingID, b.FareBase, b.FareDistance,
			b.FareTime, b.BookingFee, b.FareTotal, b.ExpiresAt, b.CreatedAt, b.RoutePolyline))
		if err != nil {
			return err
		}
		return insertEvent(ctx, tx, created.ID, nil, model.BookingStatusDraft, model.ActorTypePassenger, &created.PassengerID, b.CreatedAt)
	})
	if pgErr, ok := asPgError(err); ok && (pgErr.Code == checkViolationCode || pgErr.Code == numericOutOfRangeCode) {
		return model.Booking{}, fmt.Errorf("%w: booking data breaks a database rule", model.ErrInvalidInput)
	}
	if err != nil {
		return model.Booking{}, fmt.Errorf("repository: create booking: %w", err)
	}
	return created, nil
}

// GetForPassenger returns the booking if it belongs to the passenger, otherwise
// model.ErrBookingNotFound (also for an ID that is not a UUID).
func (r *BookingRepository) GetForPassenger(ctx context.Context, bookingID, passengerID string) (model.Booking, error) {
	b, err := scanBooking(r.pool.QueryRow(ctx, bookingForPassengerQuery, bookingID, passengerID))
	if isNotFound(err) {
		return model.Booking{}, model.ErrBookingNotFound
	}
	if err != nil {
		return model.Booking{}, fmt.Errorf("repository: get booking %s: %w", bookingID, err)
	}
	return b, nil
}

// NearbyDrivers returns up to s.Limit eligible drivers, nearest first, without locking them.
func (r *BookingRepository) NearbyDrivers(ctx context.Context, s model.DriverSearch) ([]model.NearbyDriver, error) {
	drivers, err := queryEligibleDrivers(ctx, r.pool, s, false)
	if err != nil {
		return nil, fmt.Errorf("repository: nearby drivers for %s: %w", s.BookingID, err)
	}
	return drivers, nil
}

// StartMatch moves a draft booking of the passenger to offering and offers it to the nearest
// eligible driver (or to m.Search.DriverID only, in manual mode), all in one transaction.
// It returns model.ErrBookingNotFound, model.ErrInvalidStatus when the booking is no longer a
// draft, model.ErrDriverUnavailable when the manual pick is no longer eligible, and
// model.ErrNoDriverAvailable in automatic mode when nobody is eligible: the booking is then
// committed as no_driver.
func (r *BookingRepository) StartMatch(ctx context.Context, m model.MatchStart) (model.OfferPlaced, error) {
	var placed model.OfferPlaced
	noDriver := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := lockBooking(ctx, tx, m.Search.BookingID, m.PassengerID)
		if err != nil {
			return err
		}
		if locked.Status != model.BookingStatusDraft || locked.Expired(m.Now) {
			return model.ErrInvalidStatus
		}
		if err := ensureNoOtherActiveBooking(ctx, tx, m.PassengerID, m.Search.BookingID); err != nil {
			return err
		}
		driver, found, err := claimDriver(ctx, tx, m.Search)
		if err != nil {
			return err
		}
		if !found && m.Method == model.MatchMethodManual {
			return model.ErrDriverUnavailable
		}
		if !found {
			noDriver = true
			return markNoDriver(ctx, tx, m.Search.BookingID, model.BookingStatusDraft, &m.Method,
				model.ActorTypePassenger, &m.PassengerID, m.Now)
		}
		placed, err = placeOffer(ctx, tx, m.Search.BookingID, driver, m.Now, m.OfferExpiresAt)
		if err != nil {
			return err
		}
		const update = `
			UPDATE bookings SET status = 'offering', match_method = $2, match_last_result = NULL, updated_at = $3
			WHERE id = $1
			RETURNING ` + bookingColumns
		placed.Booking, err = scanBooking(tx.QueryRow(ctx, update, m.Search.BookingID, string(m.Method), m.Now))
		if err != nil {
			return err
		}
		from := model.BookingStatusDraft
		return insertEvent(ctx, tx, m.Search.BookingID, &from, model.BookingStatusOffering,
			model.ActorTypePassenger, &m.PassengerID, m.Now)
	})
	if err != nil {
		return model.OfferPlaced{}, translateMatchError(err, "start match")
	}
	if noDriver {
		return model.OfferPlaced{}, model.ErrNoDriverAvailable
	}
	return placed, nil
}

// GetBookingDetail returns the passenger's booking with its pending offer and its driver: the
// accepted driver, or else the driver of the pending offer. It returns model.ErrBookingNotFound
// when the booking does not exist or belongs to another passenger (also for an ID that is not a UUID).
// It loads facts only; what the passenger may see is decided by the service.
func (r *BookingRepository) GetBookingDetail(ctx context.Context, bookingID, passengerID string) (model.BookingDetail, error) {
	var detail model.BookingDetail
	err := pgx.BeginTxFunc(ctx, r.pool, readSnapshot, func(tx pgx.Tx) error {
		booking, err := scanBooking(tx.QueryRow(ctx, bookingForPassengerQuery, bookingID, passengerID))
		if isNotFound(err) {
			return model.ErrBookingNotFound
		}
		if err != nil {
			return err
		}
		detail.Booking = booking

		if detail.PendingOffer, err = pendingOffer(ctx, tx, bookingID); err != nil {
			return err
		}

		driverID := booking.DriverID
		if driverID == nil && detail.PendingOffer != nil {
			driverID = &detail.PendingOffer.DriverID
		}
		if driverID == nil {
			return nil
		}
		detail.Driver, err = bookingDriver(ctx, tx, bookingID, *driverID)
		return err
	})
	if errors.Is(err, model.ErrBookingNotFound) {
		return model.BookingDetail{}, err
	}
	if err != nil {
		return model.BookingDetail{}, fmt.Errorf("repository: get booking detail %s: %w", bookingID, err)
	}
	return detail, nil
}

// Cancel cancels the passenger's booking in one transaction: it withdraws a pending offer, releases
// the driver, records the cancellation with its fee and, when money was paid, a pending refund for
// the refund worker. It returns model.ErrBookingNotFound, model.ErrCannotCancelInTrip once the trip
// has started, and model.ErrInvalidStatus for a booking that already ended.
func (r *BookingRepository) Cancel(ctx context.Context, req model.CancelRequest) (model.CancelResult, error) {
	var result model.CancelResult
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		booking, err := lockBooking(ctx, tx, req.BookingID, req.PassengerID)
		if err != nil {
			return err
		}
		if err := model.CheckCancellable(booking.Status); err != nil {
			return err
		}
		if err := withdrawPendingOffer(ctx, tx, booking.ID, withdrawPassengerCancelled, req.Now); err != nil {
			return err
		}
		if booking.DriverID != nil {
			if err := releaseDriver(ctx, tx, *booking.DriverID, req.Now,
				model.DriverAvailabilityAwaitingPayment, model.DriverAvailabilityOnBooking); err != nil {
				return err
			}
		}

		fee, refund, err := recordCancelCharge(ctx, tx, booking, req)
		if err != nil {
			return err
		}

		const cancel = `UPDATE bookings SET status = 'cancelled', cancelled_at = $2, updated_at = $2 WHERE id = $1`
		if _, err := tx.Exec(ctx, cancel, booking.ID, req.Now); err != nil {
			return err
		}
		if err := insertEvent(ctx, tx, booking.ID, &booking.Status, model.BookingStatusCancelled,
			model.ActorTypePassenger, &req.PassengerID, req.Now); err != nil {
			return err
		}
		result = model.CancelResult{BookingID: booking.ID, Status: model.BookingStatusCancelled, Fee: fee, Refund: refund}
		return nil
	})
	switch {
	case errors.Is(err, model.ErrBookingNotFound), errors.Is(err, model.ErrInvalidStatus),
		errors.Is(err, model.ErrCannotCancelInTrip):
		return model.CancelResult{}, err
	case err != nil:
		return model.CancelResult{}, fmt.Errorf("repository: cancel booking %s: %w", req.BookingID, err)
	}
	return result, nil
}

// recordCancelCharge splits what was paid for the booking into fee and refund (model.CancelCharge),
// records the cancellation with its fee and, when something goes back, a pending refund.
func recordCancelCharge(ctx context.Context, tx pgx.Tx, booking model.Booking, req model.CancelRequest) (fee, refund int64, err error) {
	payment, err := paidPayment(ctx, tx, booking.ID)
	if err != nil {
		return 0, 0, err
	}
	cancelFee, err := cancelFeeOf(ctx, tx, booking.FareSettingID)
	if err != nil {
		return 0, 0, err
	}
	fee, refund = model.CancelCharge(booking, payment.Amount, cancelFee, req.Now)

	const insertCancellation = `
		INSERT INTO cancellations (booking_id, cancelled_by, actor_id, reason, fee_amount, created_at)
		VALUES ($1, 'passenger', $2, $3, $4, $5)`
	if _, err := tx.Exec(ctx, insertCancellation, booking.ID, req.PassengerID, string(req.Reason), fee, req.Now); err != nil {
		return 0, 0, err
	}
	if refund > 0 {
		if err := insertRefund(ctx, tx, payment.ID, refund, model.RefundReasonPassengerCancel, req.Now); err != nil {
			return 0, 0, err
		}
	}
	return fee, refund, nil
}

// withdrawPendingOffer withdraws the booking's pending offer, if any, and releases its driver.
func withdrawPendingOffer(ctx context.Context, tx pgx.Tx, bookingID, reason string, now time.Time) error {
	const query = `
		UPDATE ride_offers SET status = 'withdrawn', withdraw_reason = $2
		WHERE booking_id = $1 AND status = 'pending'
		RETURNING driver_id`
	var driverID string
	err := tx.QueryRow(ctx, query, bookingID, reason).Scan(&driverID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return releaseDriver(ctx, tx, driverID, now, model.DriverAvailabilityOffered)
}

// cancelFeeOf returns the cancellation fee of the fare setting a booking was priced with.
func cancelFeeOf(ctx context.Context, tx pgx.Tx, fareSettingID string) (int64, error) {
	var fee int64
	err := tx.QueryRow(ctx, `SELECT cancel_fee FROM fare_settings WHERE id = $1`, fareSettingID).Scan(&fee)
	return fee, err
}

// pendingOffer returns the booking's pending offer, or nil when none is pending.
// ride_offers_pending_booking_idx guarantees at most one.
func pendingOffer(ctx context.Context, tx pgx.Tx, bookingID string) (*model.RideOffer, error) {
	const query = `SELECT ` + offerColumns + ` FROM ride_offers WHERE booking_id = $1 AND status = 'pending'`
	o, err := scanOffer(tx.QueryRow(ctx, query, bookingID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// scanOffer scans a row of offerColumns.
func scanOffer(row pgx.Row) (model.RideOffer, error) {
	var o model.RideOffer
	err := row.Scan(&o.ID, &o.BookingID, &o.DriverID, &o.Status, &o.ETAToPickupMin, &o.SentAt, &o.ExpiresAt,
		&o.AnsweredAt, &o.RejectReason, &o.WithdrawReason)
	return o, err
}

// Driver of a booking as the passenger sees them (model.BookingDriver). Queries select
// bookingDriverColumns, may add columns of their own, then use bookingDriverFrom and scan with
// scanBookingDriver. For live bookings the vehicle is joined by driver, not by bookings.vehicle_id:
// paid assignment (assignPaidBooking) sets vehicle_id from the same join, so both name the same row
// while vehicles.driver_id is UNIQUE (one vehicle per driver). Switch to vehicle_id here if that
// changes. The receipt of a finished booking already joins by vehicle_id (receiptDriver in
// after_trip.go): it must keep showing the vehicle of that trip.
const (
	bookingDriverColumns = `d.id, d.full_name, d.rating_avg::float8, d.profile_photo_url,
		v.make, v.model, v.colour, v.plate_number`
	bookingDriverFrom = ` FROM drivers d JOIN vehicles v ON v.driver_id = d.id`
)

// scanBookingDriver scans bookingDriverColumns into d, then the query's own columns into extra.
// No row means the booking points at a driver without a vehicle row: broken data, not a client error.
func scanBookingDriver(row pgx.Row, bookingID, driverID string, d *model.BookingDriver, extra ...any) error {
	targets := append([]any{&d.ID, &d.FullName, &d.RatingAvg, &d.ProfilePhotoURL,
		&d.VehicleMake, &d.VehicleModel, &d.VehicleColour, &d.PlateNumber}, extra...)
	err := row.Scan(targets...)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("driver %s of booking %s has no vehicle", driverID, bookingID)
	}
	return err
}

// bookingDriver loads a driver with their vehicle and the ETA of their offer for this booking
// (one offer per driver and booking, ride_offers_once_per_driver_idx).
func bookingDriver(ctx context.Context, tx pgx.Tx, bookingID, driverID string) (*model.BookingDriver, error) {
	const query = `SELECT ` + bookingDriverColumns + `, o.eta_to_pickup_min::int` + bookingDriverFrom + `
		LEFT JOIN ride_offers o ON o.booking_id = $1 AND o.driver_id = d.id
		WHERE d.id = $2`
	var d model.BookingDriver
	if err := scanBookingDriver(tx.QueryRow(ctx, query, bookingID, driverID), bookingID, driverID, &d, &d.ETAMin); err != nil {
		return nil, err
	}
	return &d, nil
}

// ExpireDueOffers expires up to limit pending offers whose 60 s ran out, one transaction each,
// and returns how many it expired. The driver goes back to available. A manual booking still
// offering goes back to draft with match_last_result driver_no_response; an automatic booking
// stays offering without a pending offer, for StalledAutomaticBookings to pick up.
// Offers locked by another worker are skipped, so several instances can run side by side.
func (r *BookingRepository) ExpireDueOffers(ctx context.Context, now time.Time, limit int) (int, error) {
	expired := 0
	for expired < limit {
		found, err := r.expireOneOffer(ctx, now)
		if err != nil {
			return expired, fmt.Errorf("repository: expire offers: %w", err)
		}
		if !found {
			break
		}
		expired++
	}
	return expired, nil
}

func (r *BookingRepository) expireOneOffer(ctx context.Context, now time.Time) (bool, error) {
	found := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		const claim = `
			SELECT o.id, o.booking_id, o.driver_id, b.status, b.match_method
			FROM ride_offers o
			JOIN bookings b ON b.id = o.booking_id
			WHERE o.status = 'pending' AND o.expires_at <= $1
			ORDER BY o.expires_at
			LIMIT 1
			FOR UPDATE OF b, o SKIP LOCKED`
		var offerID, bookingID, driverID string
		var status model.BookingStatus
		var method *model.MatchMethod
		err := tx.QueryRow(ctx, claim, now).Scan(&offerID, &bookingID, &driverID, &status, &method)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return expireOffer(ctx, tx, offerID, driverID, bookingID, status, method, now)
	})
	return found, err
}

// expireOffer ends a pending offer nobody answered in time, with the booking and offer already
// locked: the offer becomes expired and its driver available again. A manual booking still
// offering goes back to draft with match_last_result driver_no_response; an automatic booking stays
// offering without a pending offer, for StalledAutomaticBookings to pick up. Shared by the offer
// worker and by a driver answering too late (RideOfferRepository).
func expireOffer(ctx context.Context, tx pgx.Tx, offerID, driverID, bookingID string, status model.BookingStatus,
	method *model.MatchMethod, now time.Time) error {
	if _, err := tx.Exec(ctx, `UPDATE ride_offers SET status = 'expired' WHERE id = $1`, offerID); err != nil {
		return err
	}
	if err := releaseDriver(ctx, tx, driverID, now, model.DriverAvailabilityOffered); err != nil {
		return err
	}
	if status != model.BookingStatusOffering || method == nil || *method != model.MatchMethodManual {
		return nil
	}
	return backToDraft(ctx, tx, bookingID, status, model.MatchResultDriverNoResponse, model.ActorTypeSystem, nil, now)
}

// backToDraft returns an offering manual booking to draft with the reason in match_last_result, so
// the passenger picks another driver.
func backToDraft(ctx context.Context, tx pgx.Tx, bookingID string, from model.BookingStatus, result model.MatchResult,
	actor model.ActorType, actorID *string, now time.Time) error {
	const query = `UPDATE bookings SET status = 'draft', match_last_result = $2, updated_at = $3 WHERE id = $1`
	if _, err := tx.Exec(ctx, query, bookingID, string(result), now); err != nil {
		return err
	}
	return insertEvent(ctx, tx, bookingID, &from, model.BookingStatusDraft, actor, actorID, now)
}

// StalledAutomaticBookings returns up to limit automatic bookings in offering with no pending
// offer: their last driver rejected or did not answer, and the next one has not been asked yet.
func (r *BookingRepository) StalledAutomaticBookings(ctx context.Context, limit int) ([]model.Booking, error) {
	const query = `
		SELECT ` + bookingColumns + `
		FROM bookings b
		WHERE b.status = 'offering' AND b.match_method = 'automatic'
			AND NOT EXISTS (SELECT 1 FROM ride_offers o WHERE o.booking_id = b.id AND o.status = 'pending')
		ORDER BY b.updated_at
		LIMIT $1`
	rows, err := r.pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("repository: stalled bookings: %w", err)
	}
	bookings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Booking, error) { return scanBooking(row) })
	if err != nil {
		return nil, fmt.Errorf("repository: stalled bookings: %w", err)
	}
	return bookings, nil
}

// OfferNextDriver offers a stalled automatic booking to the next eligible driver, or ends it as
// no_driver (returning model.ErrNoDriverAvailable) when nobody is left within the radius.
// It returns model.ErrInvalidStatus when the booking is locked by someone else or no longer
// stalled, so the caller can simply move on.
func (r *BookingRepository) OfferNextDriver(ctx context.Context, s model.DriverSearch, now, offerExpiresAt time.Time) (model.OfferPlaced, error) {
	var placed model.OfferPlaced
	noDriver := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		const lock = `
			SELECT b.status FROM bookings b
			WHERE b.id = $1 AND b.status = 'offering' AND b.match_method = 'automatic'
				AND NOT EXISTS (SELECT 1 FROM ride_offers o WHERE o.booking_id = b.id AND o.status = 'pending')
			FOR UPDATE SKIP LOCKED`
		var status model.BookingStatus
		if err := tx.QueryRow(ctx, lock, s.BookingID).Scan(&status); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return model.ErrInvalidStatus
			}
			return err
		}
		driver, found, err := claimDriver(ctx, tx, s)
		if err != nil {
			return err
		}
		if !found {
			noDriver = true
			if err := markNoDriver(ctx, tx, s.BookingID, status, nil, model.ActorTypeSystem, nil, now); err != nil {
				return err
			}
			return refundPaidInFull(ctx, tx, s.BookingID, model.RefundReasonNoDriver, now)
		}
		placed, err = placeOffer(ctx, tx, s.BookingID, driver, now, offerExpiresAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE bookings SET updated_at = $2 WHERE id = $1`, s.BookingID, now)
		return err
	})
	if err != nil {
		return model.OfferPlaced{}, translateMatchError(err, "offer next driver")
	}
	if noDriver {
		return model.OfferPlaced{}, model.ErrNoDriverAvailable
	}
	return placed, nil
}

// lockBooking locks the passenger's booking row and returns it.
// A booking of another passenger is reported as model.ErrBookingNotFound.
func lockBooking(ctx context.Context, tx pgx.Tx, bookingID, passengerID string) (model.Booking, error) {
	b, err := scanBooking(tx.QueryRow(ctx, bookingForPassengerQuery+` FOR UPDATE`, bookingID, passengerID))
	if isNotFound(err) {
		return model.Booking{}, model.ErrBookingNotFound
	}
	return b, err
}

// lockBookingByID locks a booking row of any passenger, for system actions such as payment
// notifications. A missing booking is pgx.ErrNoRows.
func lockBookingByID(ctx context.Context, tx pgx.Tx, bookingID string) (model.Booking, error) {
	return scanBooking(tx.QueryRow(ctx, bookingByIDQuery+` FOR UPDATE`, bookingID))
}

// ensureNoOtherActiveBooking returns model.ErrActiveBookingExists when the passenger has another
// booking between matching and the end of the trip. Two bookings of one passenger matched at the
// same moment both pass this check; bookings_one_active_per_passenger_idx stops the second.
func ensureNoOtherActiveBooking(ctx context.Context, tx pgx.Tx, passengerID, bookingID string) error {
	const query = `
		SELECT EXISTS (
			SELECT 1 FROM bookings
			WHERE passenger_id = $1 AND id <> $2
				AND status IN ('offering', 'driver_accepted', 'assigned', 'arrived', 'in_trip'))`
	var active bool
	if err := tx.QueryRow(ctx, query, passengerID, bookingID).Scan(&active); err != nil {
		return err
	}
	if active {
		return model.ErrActiveBookingExists
	}
	return nil
}

// claimDriver locks the nearest eligible driver of the search, skipping drivers locked by others.
func claimDriver(ctx context.Context, tx pgx.Tx, s model.DriverSearch) (model.NearbyDriver, bool, error) {
	s.Limit = 1
	drivers, err := queryEligibleDrivers(ctx, tx, s, true)
	if err != nil || len(drivers) == 0 {
		return model.NearbyDriver{}, false, err
	}
	return drivers[0], true, nil
}

// placeOffer inserts the pending offer and sets the driver to offered.
func placeOffer(ctx context.Context, tx pgx.Tx, bookingID string, driver model.NearbyDriver, now, expiresAt time.Time) (model.OfferPlaced, error) {
	const insertOffer = `
		INSERT INTO ride_offers (booking_id, driver_id, eta_to_pickup_min, sent_at, expires_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, status`
	eta := driver.ETAMin
	offer := model.RideOffer{BookingID: bookingID, DriverID: driver.ID, ETAToPickupMin: &eta, SentAt: now, ExpiresAt: expiresAt}
	if err := tx.QueryRow(ctx, insertOffer, bookingID, driver.ID, eta, now, expiresAt).Scan(&offer.ID, &offer.Status); err != nil {
		return model.OfferPlaced{}, err
	}
	const offerDriver = `UPDATE drivers SET availability = 'offered', availability_changed_at = $2, updated_at = $2 WHERE id = $1`
	if _, err := tx.Exec(ctx, offerDriver, driver.ID, now); err != nil {
		return model.OfferPlaced{}, err
	}
	return model.OfferPlaced{Offer: offer, Driver: driver}, nil
}

// releaseDriver sets a driver back to available, but only from one of the states in from: a
// driver who has moved on in the meantime (went offline, took another booking) is left alone.
func releaseDriver(ctx context.Context, tx pgx.Tx, driverID string, now time.Time, from ...model.DriverAvailability) error {
	const query = `
		UPDATE drivers SET availability = 'available', availability_changed_at = $2, updated_at = $2
		WHERE id = $1 AND availability::text = ANY($3::text[])`
	states := make([]string, len(from))
	for i, s := range from {
		states[i] = string(s)
	}
	_, err := tx.Exec(ctx, query, driverID, now, states)
	return err
}

// markNoDriver ends a booking as no_driver. method is set when matching starts in the same step.
func markNoDriver(ctx context.Context, tx pgx.Tx, bookingID string, from model.BookingStatus, method *model.MatchMethod,
	actor model.ActorType, actorID *string, now time.Time) error {
	const query = `
		UPDATE bookings SET status = 'no_driver', match_method = COALESCE($2, match_method), updated_at = $3
		WHERE id = $1`
	var methodArg *string
	if method != nil {
		m := string(*method)
		methodArg = &m
	}
	if _, err := tx.Exec(ctx, query, bookingID, methodArg, now); err != nil {
		return err
	}
	return insertEvent(ctx, tx, bookingID, &from, model.BookingStatusNoDriver, actor, actorID, now)
}

// insertEvent appends one row to the booking's status history.
func insertEvent(ctx context.Context, tx pgx.Tx, bookingID string, from *model.BookingStatus, to model.BookingStatus,
	actor model.ActorType, actorID *string, at time.Time) error {
	const query = `
		INSERT INTO booking_events (booking_id, from_status, to_status, actor_type, actor_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`
	var fromArg *string
	if from != nil {
		f := string(*from)
		fromArg = &f
	}
	_, err := tx.Exec(ctx, query, bookingID, fromArg, string(to), string(actor), actorID, at)
	return err
}

// queryer is what both the pool and a transaction offer.
type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func queryEligibleDrivers(ctx context.Context, q queryer, s model.DriverSearch, lock bool) ([]model.NearbyDriver, error) {
	query := eligibleDriversQuery
	if lock {
		query += lockDriversClause
	}
	rows, err := q.Query(ctx, query, s.BookingID, string(s.VehicleType), s.PassengerCount, s.Pickup.Lat, s.Pickup.Lng,
		s.MaxRadiusKM, s.SeenSince, s.SpeedKMH, s.DriverID, s.Limit, model.EarthRadiusKM, model.MinutesPerHour)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.NearbyDriver, error) {
		var d model.NearbyDriver
		err := row.Scan(&d.ID, &d.FullName, &d.RatingAvg, &d.ProfilePhotoURL, &d.VehicleID, &d.VehicleMake,
			&d.VehicleModel, &d.VehicleColour, &d.DistanceKM, &d.ETAMin)
		return d, err
	})
}

func translateMatchError(err error, action string) error {
	switch {
	case errors.Is(err, model.ErrBookingNotFound), errors.Is(err, model.ErrInvalidStatus),
		errors.Is(err, model.ErrDriverUnavailable), errors.Is(err, model.ErrActiveBookingExists):
		return err
	case isUniqueViolationOn(err, bookingsOneActivePerPassengerIdx):
		return model.ErrActiveBookingExists
	case isPendingOfferConflict(err):
		// Another transaction gave this driver or this booking a pending offer first.
		return model.ErrDriverUnavailable
	case isNotFound(err):
		return model.ErrBookingNotFound
	}
	return fmt.Errorf("repository: %s: %w", action, err)
}

func isPendingOfferConflict(err error) bool {
	return isUniqueViolationOn(err, rideOffersPendingDriverIdx) || isUniqueViolationOn(err, rideOffersPendingBookingIdx)
}

func isUniqueViolationOn(err error, constraint string) bool {
	pgErr, ok := asPgError(err)
	return ok && pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == constraint
}

func scanBooking(row pgx.Row) (model.Booking, error) {
	var b model.Booking
	err := row.Scan(&b.ID, &b.PassengerID, &b.DriverID, &b.VehicleID, &b.VehicleType, &b.PassengerCount,
		&b.MatchMethod, &b.MatchLastResult, &b.Status, &b.PickupPlaceID, &b.PickupPointLabel, &b.PickupLat,
		&b.PickupLng, &b.PickupNote, &b.DestPlaceID, &b.DestLabel, &b.DestLat, &b.DestLng, &b.DistanceKM,
		&b.DurationMin, &b.RoutePolyline, &b.FareSettingID, &b.FareBase, &b.FareDistance, &b.FareTime, &b.BookingFee, &b.FareTotal,
		&b.DriverAcceptedAt, &b.PaymentDueBy, &b.ExpiresAt, &b.PaidAt, &b.AssignedAt, &b.ArrivedAt, &b.StartedAt,
		&b.CompletedAt, &b.CancelledAt, &b.CreatedAt, &b.UpdatedAt)
	return b, err
}
