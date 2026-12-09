// Package repository is the data access layer: plain SQL through pgx, no business rules.
package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
)

// PostgreSQL SQLSTATE codes and constraint names this repository translates into domain errors.
const (
	uniqueViolationCode       = "23505"
	invalidTextRepresentation = "22P02" // e.g. an ID that is not a valid UUID

	passengersEmailKey = "passengers_email_key" // default name of UNIQUE (email)
	passengersPhoneKey = "passengers_phone_key" // default name of UNIQUE (phone)

	passengerColumns = "id, email, phone, full_name, profile_photo_url, password_hash, rating_avg::float8, rating_count, " +
		"consent_version, consent_at, created_at, updated_at"
)

// PassengerRepository stores passengers in PostgreSQL.
type PassengerRepository struct {
	pool *pgxpool.Pool
}

// NewPassengerRepository returns a repository that uses the given pool.
func NewPassengerRepository(pool *pgxpool.Pool) *PassengerRepository {
	return &PassengerRepository{pool: pool}
}

// Create inserts a passenger and returns it with the ID and timestamps set by the database.
// It returns model.ErrEmailTaken or model.ErrPhoneTaken when either is already registered.
func (r *PassengerRepository) Create(ctx context.Context, p model.Passenger) (model.Passenger, error) {
	const query = `
		INSERT INTO passengers (email, phone, full_name, password_hash, consent_version, consent_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING ` + passengerColumns

	row := r.pool.QueryRow(ctx, query, p.Email, p.Phone, p.FullName, p.PasswordHash, p.ConsentVersion, p.ConsentAt)
	created, err := scanPassenger(row)
	if pgErr, ok := asPgError(err); ok && pgErr.Code == uniqueViolationCode {
		switch pgErr.ConstraintName {
		case passengersEmailKey:
			return model.Passenger{}, model.ErrEmailTaken
		case passengersPhoneKey:
			return model.Passenger{}, model.ErrPhoneTaken
		}
	}
	if err != nil {
		return model.Passenger{}, fmt.Errorf("repository: create passenger: %w", err)
	}
	return created, nil
}

// GetByID returns the active (not soft-deleted) passenger with the given ID,
// or model.ErrPassengerNotFound. An ID that is not a valid UUID is also reported as not found.
func (r *PassengerRepository) GetByID(ctx context.Context, id string) (model.Passenger, error) {
	const query = `
		SELECT ` + passengerColumns + `
		FROM passengers
		WHERE id = $1 AND deleted_at IS NULL`

	p, err := scanPassenger(r.pool.QueryRow(ctx, query, id))
	if isNotFound(err) {
		return model.Passenger{}, model.ErrPassengerNotFound
	}
	if err != nil {
		return model.Passenger{}, fmt.Errorf("repository: get passenger %s: %w", id, err)
	}
	return p, nil
}

func scanPassenger(row pgx.Row) (model.Passenger, error) {
	var p model.Passenger
	err := row.Scan(&p.ID, &p.Email, &p.Phone, &p.FullName, &p.ProfilePhotoURL, &p.PasswordHash,
		&p.RatingAvg, &p.RatingCount, &p.ConsentVersion, &p.ConsentAt, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func asPgError(err error) (*pgconn.PgError, bool) {
	var pgErr *pgconn.PgError
	ok := errors.As(err, &pgErr)
	return pgErr, ok
}
