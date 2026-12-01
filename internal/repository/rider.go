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

// PostgreSQL SQLSTATE codes this repository translates into domain errors.
const (
	uniqueViolationCode       = "23505"
	invalidTextRepresentation = "22P02" // e.g. an ID that is not a valid UUID
)

// RiderRepository stores riders in PostgreSQL.
type RiderRepository struct {
	pool *pgxpool.Pool
}

// NewRiderRepository returns a repository that uses the given pool.
func NewRiderRepository(pool *pgxpool.Pool) *RiderRepository {
	return &RiderRepository{pool: pool}
}

// Create inserts a rider and returns it with the ID and timestamp set by the database.
// It returns model.ErrPhoneTaken when the phone number is already registered.
func (r *RiderRepository) Create(ctx context.Context, rider model.Rider) (model.Rider, error) {
	const query = `
		INSERT INTO riders (name, phone)
		VALUES ($1, $2)
		RETURNING id, name, phone, created_at`

	created, err := scanRider(r.pool.QueryRow(ctx, query, rider.Name, rider.Phone))
	if hasSQLState(err, uniqueViolationCode) {
		return model.Rider{}, model.ErrPhoneTaken
	}
	if err != nil {
		return model.Rider{}, fmt.Errorf("repository: create rider: %w", err)
	}
	return created, nil
}

// GetByID returns the rider with the given ID, or model.ErrRiderNotFound.
// An ID that is not a valid UUID cannot exist, so it is also reported as not found.
func (r *RiderRepository) GetByID(ctx context.Context, id string) (model.Rider, error) {
	const query = `
		SELECT id, name, phone, created_at
		FROM riders
		WHERE id = $1`

	rider, err := scanRider(r.pool.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) || hasSQLState(err, invalidTextRepresentation) {
		return model.Rider{}, model.ErrRiderNotFound
	}
	if err != nil {
		return model.Rider{}, fmt.Errorf("repository: get rider %s: %w", id, err)
	}
	return rider, nil
}

func scanRider(row pgx.Row) (model.Rider, error) {
	var rider model.Rider
	err := row.Scan(&rider.ID, &rider.Name, &rider.Phone, &rider.CreatedAt)
	return rider, err
}

func hasSQLState(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}
