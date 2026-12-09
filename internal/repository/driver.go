package repository

import (
	"context"
	"fmt"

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
