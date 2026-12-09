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

// Constraint names this repository translates into domain errors (PostgreSQL default names).
const (
	checkViolationCode = "23514"

	driversEmailKey        = "drivers_email_key"
	driversPhoneKey        = "drivers_phone_key"
	vehiclesPlateNumberKey = "vehicles_plate_number_key"

	vehicleColumns = "v.id, v.driver_id, v.vehicle_type, v.make, v.model, v.colour, v.year, v.plate_number, v.seats"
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
		return model.Driver{}, model.Vehicle{}, translateDriverError(err, "create driver")
	}
	return d, v, nil
}

// GetProfile returns the active driver with this ID and their vehicle, or model.ErrAccountNotFound
// (also for an ID that is not a UUID). PasswordHash is not read.
func (r *DriverRepository) GetProfile(ctx context.Context, id string) (model.Driver, model.Vehicle, error) {
	const query = `
		SELECT d.id, d.email, d.phone, d.full_name, d.profile_photo_url, d.licence_number, d.status,
			d.payout_account_ref, d.availability, d.rating_avg::float8, d.rating_count, d.created_at, d.updated_at,
			` + vehicleColumns + `
		FROM drivers d
		JOIN vehicles v ON v.driver_id = d.id
		WHERE d.id = $1 AND d.deleted_at IS NULL`

	var d model.Driver
	var v model.Vehicle
	err := r.pool.QueryRow(ctx, query, id).Scan(&d.ID, &d.Email, &d.Phone, &d.FullName, &d.ProfilePhotoURL,
		&d.LicenceNumberEnc, &d.Status, &d.PayoutAccountRef, &d.Availability, &d.RatingAvg, &d.RatingCount,
		&d.CreatedAt, &d.UpdatedAt,
		&v.ID, &v.DriverID, &v.Type, &v.Make, &v.Model, &v.Colour, &v.Year, &v.PlateNumber, &v.Seats)
	if isNotFound(err) {
		return model.Driver{}, model.Vehicle{}, model.ErrAccountNotFound
	}
	if err != nil {
		return model.Driver{}, model.Vehicle{}, fmt.Errorf("repository: get driver profile: %w", err)
	}
	return d, v, nil
}

// ReplaceVehicle overwrites every field of the driver's one vehicle and returns it with its ID.
// The driver row is locked first, so matching cannot offer this driver a booking between the busy
// check and the update.
// Errors: model.ErrAccountNotFound, model.ErrDriverBusy while the driver is offered a booking or
// on one, model.ErrPlateTaken, model.ErrInvalidInput when a CHECK constraint fails.
func (r *DriverRepository) ReplaceVehicle(ctx context.Context, driverID string, v model.Vehicle, at time.Time) (model.Vehicle, error) {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		const lockDriver = `SELECT availability FROM drivers WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`
		var availability model.DriverAvailability
		if err := tx.QueryRow(ctx, lockDriver, driverID).Scan(&availability); err != nil {
			return err
		}
		if availability.DriverBusy() {
			return model.ErrDriverBusy
		}

		const update = `
			UPDATE vehicles SET vehicle_type = $2, make = $3, model = $4, colour = $5, year = $6,
				plate_number = $7, seats = $8, updated_at = $9
			WHERE driver_id = $1
			RETURNING id`
		v.DriverID = driverID
		return tx.QueryRow(ctx, update, driverID, string(v.Type), v.Make, v.Model, v.Colour, v.Year,
			v.PlateNumber, v.Seats, at).Scan(&v.ID)
	})
	switch {
	case err == nil:
		return v, nil
	case isNotFound(err):
		return model.Vehicle{}, model.ErrAccountNotFound
	case errors.Is(err, model.ErrDriverBusy):
		return model.Vehicle{}, err
	}
	return model.Vehicle{}, translateDriverError(err, "replace vehicle")
}

// translateDriverError maps constraint violations to domain errors; anything else is wrapped with
// action for the logs.
func translateDriverError(err error, action string) error {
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
	return fmt.Errorf("repository: %s: %w", action, err)
}
