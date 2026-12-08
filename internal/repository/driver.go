package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/dto"
	"ryde-service/internal/model"
)

// Constraint names this repository translates into domain errors (PostgreSQL default names).
const (
	checkViolationCode = "23514"

	driversEmailKey        = "drivers_email_key"
	driversPhoneKey        = "drivers_phone_key"
	vehiclesPlateNumberKey = "vehicles_plate_number_key"
)

// DriverRepository stores drivers and their vehicle in PostgreSQL.
type DriverRepository struct {
	pool *pgxpool.Pool
}

// NewDriverRepository returns a repository that uses the given pool.
func NewDriverRepository(pool *pgxpool.Pool) *DriverRepository {
	return &DriverRepository{pool: pool}
}

// CreateWithVehicle inserts the driver and the one vehicle in a single transaction and returns
// both with the IDs set by the database. It returns model.ErrEmailTaken, model.ErrPhoneTaken or
// model.ErrPlateTaken on a duplicate, and model.ErrInvalidInput when a CHECK constraint fails.
func (r *DriverRepository) CreateWithVehicle(ctx context.Context, d model.Driver, v model.Vehicle) (model.Driver, model.Vehicle, error) {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		const insertDriver = `
			INSERT INTO drivers (email, phone, full_name, password_hash, licence_number,
				payout_account_ref, consent_version, consent_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id, created_at, updated_at`
		if err := tx.QueryRow(ctx, insertDriver, d.Email, d.Phone, d.FullName, d.PasswordHash, d.LicenceNumberEnc,
			d.PayoutAccountRef, d.ConsentVersion, d.ConsentAt).Scan(&d.ID, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return err
		}

		const insertVehicle = `
			INSERT INTO vehicles (driver_id, vehicle_type, make, model, colour, year, plate_number, seats)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id`
		v.DriverID = d.ID
		return tx.QueryRow(ctx, insertVehicle, v.DriverID, string(v.Type), v.Make, v.Model, v.Colour,
			v.Year, v.PlateNumber, v.Seats).Scan(&v.ID)
	})
	if err != nil {
		return model.Driver{}, model.Vehicle{}, translateDriverError(err)
	}
	return d, v, nil
}

func (r *DriverRepository) GetStatus(ctx context.Context, id string) (*dto.DriverStatusResponseDto, error) {
	tx, err := r.pool.Begin(ctx)
	defer tx.Rollback(ctx)

	if err != nil {
		return nil, err
	}

	var response dto.DriverStatusResponseDto

	err = tx.QueryRow(ctx, `
		SELECT
			d.availability AS driver_status,
			d.availability_changed_at AS since,
			ro.id AS offer_id,
			ro.expires_at AS offer_expires_at,
			b.id AS booking_id,
			b.payment_due_by
		FROM drivers d
		LEFT JOIN LATERAL (
			SELECT
				id,
				booking_id,
				expires_at,
				status
			FROM ride_offers
			WHERE driver_id = d.id
			AND (
				(d.availability = 'offered' AND status = 'pending')
				OR
				(d.availability IN ('awaiting_payment', 'on_booking')
					AND status = 'accepted')
			)
			ORDER BY sent_at DESC
			LIMIT 1
		) ro ON TRUE
		LEFT JOIN bookings b
			ON b.id = ro.booking_id
		WHERE d.id = $1
		AND d.deleted_at IS NULL;
	`).Scan(
		&response.DriverAvailability,
		&response.Since,
		&response.OfferID,
		&response.OfferExpiry,
		&response.BookingID,
		&response.PaymentDueBy,
	)

	if err != nil {
		return nil, err
	}

	return &response, nil
}

func (r *DriverRepository) PostLocation(ctx context.Context, req dto.LocationUpdateRequestDto) error {
	var speedLimit float64 = 200

	if *req.Speed >= speedLimit {
		return model.ErrImplausibleLocation
	}

	if time.Since(req.RecordedOn) > 2*time.Second {
		return model.ErrTooManyRequests
	}

	tx, err := r.pool.Begin(ctx)
	defer tx.Rollback(ctx)

	if err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
		UPDATE drivers
		SET last_lat = $2
		SET last_lng = $3
		WHERE id = $1
	`, req.DriverID, req.Lat, req.Long)

	return nil
}

func (r *DriverRepository) ToggleAvail(ctx context.Context, id string) (*dto.AvailabilityResponseDto, error) {
	tx, err := r.pool.Begin(ctx)
	defer tx.Rollback(ctx)

	if err != nil {
		return nil, err
	}

	var status model.DriverStatus
	var avail model.DriverAvailability

	err = tx.QueryRow(ctx, `
		SELECT status, availability
		FROM drivers
		WHERE id = $1
		FOR UPDATE
	`, id).Scan(&status, &avail)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrDriverNotFound
	}

	if err != nil {
		return nil, err
	}

	if status == model.DriverStatusSuspended {
		return nil, model.ErrDriverSuspended
	}

	switch avail {
	case model.DriverAvailabilityAwaitingPayment:
		return nil, model.ErrActiveBooking

	case model.DriverAvailabilityOnBooking:
		return nil, model.ErrActiveBooking

	case model.DriverAvailabilityOffered:
		return nil, model.ErrPendingOffer

	case model.DriverAvailabilityOffline,
		model.DriverAvailabilityAvailable:

	default:
		return nil, model.ErrInvalidStatus
	}

	var response dto.AvailabilityResponseDto

	err = tx.QueryRow(ctx, `
			UPDATE drivers
			SET availability = CASE
				WHEN availability = 'available' THEN 'offline'
				WHEN availability = 'offline' THEN 'available'
			END,
			availability_changed_at = NOW()
			WHERE id = $1
				AND availability IN ('available', 'offline')
			RETURNING
				availability,
				availability_changed_at;
		`, id).Scan(&response.DriverAvailability, &response.Since)

	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &response, nil
}

func translateDriverError(err error) error {
	if pgErr, ok := asPgError(err); ok {
		switch {
		case pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == driversEmailKey:
			return model.ErrEmailTaken
		case pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == driversPhoneKey:
			return model.ErrPhoneTaken
		case pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == vehiclesPlateNumberKey:
			return model.ErrPlateTaken
		case pgErr.Code == checkViolationCode:
			// The constraint name stays in the wrapped error for logs; clients get only the domain message.
			return fmt.Errorf("%w: vehicle data breaks a database rule", model.ErrInvalidInput)
		}
	}
	return fmt.Errorf("repository: create driver: %w", err)
}
