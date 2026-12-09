package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
)

// ProfileRepository changes the profile columns of passengers or drivers. Both tables share them,
// so one implementation serves both roles, like AccountRepository.
type ProfileRepository struct {
	pool  *pgxpool.Pool
	role  model.Role
	names roleTableNames
}

// NewProfileRepository returns the profile repository for role. It panics on an unknown role.
func NewProfileRepository(pool *pgxpool.Pool, role model.Role) *ProfileRepository {
	return &ProfileRepository{pool: pool, role: role, names: tablesFor(role)}
}

// UpdateAccount stores the set fields of changes on the active account id; nil fields keep their
// value. A new password hash also revokes every refresh token of the account at time at, in the
// same transaction: either both happen or neither.
// Errors: model.ErrAccountNotFound (also for an ID that is not a UUID), model.ErrEmailTaken,
// model.ErrPhoneTaken.
func (r *ProfileRepository) UpdateAccount(ctx context.Context, id string, changes model.AccountChanges, at time.Time) error {
	set := `full_name = COALESCE($3, full_name), email = COALESCE($4, email), phone = COALESCE($5, phone),
		password_hash = COALESCE($6, password_hash), updated_at = $2`
	args := []any{id, at, changes.FullName, changes.Email, changes.Phone, changes.PasswordHash}
	switch {
	case r.role == model.RoleDriver:
		set += `, licence_number = COALESCE($7, licence_number)`
		args = append(args, changes.LicenceNumberEnc)
	case changes.LicenceNumberEnc != nil:
		return fmt.Errorf("repository: a %s account has no licence number", r.names.accounts)
	}

	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		query := `UPDATE ` + r.names.accounts + ` SET ` + set + ` WHERE id = $1 AND deleted_at IS NULL`
		tag, err := tx.Exec(ctx, query, args...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return model.ErrAccountNotFound
		}
		if changes.PasswordHash == nil {
			return nil
		}
		return revokeAllRefreshTokens(ctx, tx, r.names.ownerColumn, id, at)
	})
	return r.translate(err)
}

// SetPhoto stores link (nil removes the photo) on the active account id and returns the link it
// replaced, so the caller can delete that file. The row is locked while the old link is read, so
// two uploads at once each get the link the other replaced and no file is left behind.
// Errors: model.ErrAccountNotFound.
func (r *ProfileRepository) SetPhoto(ctx context.Context, id string, link *string, at time.Time) (*string, error) {
	query := `
		WITH old AS (
			SELECT id, profile_photo_url FROM ` + r.names.accounts + `
			WHERE id = $1 AND deleted_at IS NULL
			FOR UPDATE
		)
		UPDATE ` + r.names.accounts + ` a SET profile_photo_url = $2, updated_at = $3
		FROM old WHERE a.id = old.id
		RETURNING old.profile_photo_url`

	var previous *string
	err := r.pool.QueryRow(ctx, query, id, link, at).Scan(&previous)
	if isNotFound(err) {
		return nil, model.ErrAccountNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("repository: set %s photo: %w", r.names.accounts, err)
	}
	return previous, nil
}

func (r *ProfileRepository) translate(err error) error {
	if err == nil {
		return nil
	}
	if isNotFound(err) {
		return model.ErrAccountNotFound
	}
	if pgErr, ok := asPgError(err); ok && pgErr.Code == uniqueViolationCode {
		switch pgErr.ConstraintName {
		case r.names.emailKey:
			return model.ErrEmailTaken
		case r.names.phoneKey:
			return model.ErrPhoneTaken
		}
	}
	return fmt.Errorf("repository: update %s profile: %w", r.names.accounts, err)
}
