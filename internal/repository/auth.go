package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
)

// roleTables names the account table and the owner column of the shared auth tables
// (backup_codes, refresh_tokens) for each role. Table and column names cannot be SQL parameters,
// so they come only from this fixed map, never from input.
var roleTables = map[model.Role]roleTableNames{
	model.RolePassenger: {accounts: "passengers", ownerColumn: "passenger_id", emailKey: passengersEmailKey, phoneKey: passengersPhoneKey},
	model.RoleDriver:    {accounts: "drivers", ownerColumn: "driver_id", emailKey: driversEmailKey, phoneKey: driversPhoneKey},
}

// roleTableNames are the SQL names of one role: its account table, its owner column in the shared
// auth tables, and the UNIQUE constraints on email and phone of its account table.
type roleTableNames struct{ accounts, ownerColumn, emailKey, phoneKey string }

// tablesFor returns the table names of role. It panics on an unknown role, which is a wiring
// mistake caught at startup.
func tablesFor(role model.Role) roleTableNames {
	names, ok := roleTables[role]
	if !ok {
		panic(fmt.Sprintf("repository: unknown role %q", role))
	}
	return names
}

const authAccountColumns = "id, email, phone, full_name, profile_photo_url, password_hash, totp_secret, " +
	"totp_enabled_at, failed_login_count, locked_until, totp_failed_attempts, totp_last_used_step"

// AccountRepository runs the auth queries on the passengers or drivers table.
// Both tables share the auth columns, so one implementation serves both roles.
type AccountRepository struct {
	pool        *pgxpool.Pool
	role        model.Role
	table       string
	ownerColumn string
}

// NewAccountRepository returns the auth repository for role. It panics on an unknown role.
func NewAccountRepository(pool *pgxpool.Pool, role model.Role) *AccountRepository {
	names := tablesFor(role)
	return &AccountRepository{pool: pool, role: role, table: names.accounts, ownerColumn: names.ownerColumn}
}

// FindByEmail returns the active account with this (lower-case) email, or model.ErrAccountNotFound.
func (r *AccountRepository) FindByEmail(ctx context.Context, email string) (model.AuthAccount, error) {
	return r.findOne(ctx, "email = $1", email)
}

// FindByPhone returns the active account with this normalized phone, or model.ErrAccountNotFound.
func (r *AccountRepository) FindByPhone(ctx context.Context, phone string) (model.AuthAccount, error) {
	return r.findOne(ctx, "phone = $1", phone)
}

// GetByID returns the active account with this ID, or model.ErrAccountNotFound.
func (r *AccountRepository) GetByID(ctx context.Context, id string) (model.AuthAccount, error) {
	return r.findOne(ctx, "id = $1", id)
}

func (r *AccountRepository) findOne(ctx context.Context, where string, arg any) (model.AuthAccount, error) {
	query := `SELECT ` + authAccountColumns + ` FROM ` + r.table + ` WHERE ` + where + ` AND deleted_at IS NULL`

	var a model.AuthAccount
	var failedLogins, totpFailures int16
	err := r.pool.QueryRow(ctx, query, arg).Scan(&a.ID, &a.Email, &a.Phone, &a.FullName, &a.ProfilePhotoURL,
		&a.PasswordHash, &a.TOTPSecretEnc, &a.TOTPEnabledAt, &failedLogins, &a.LockedUntil,
		&totpFailures, &a.TOTPLastUsedStep)
	if isNotFound(err) {
		return model.AuthAccount{}, model.ErrAccountNotFound
	}
	if err != nil {
		return model.AuthAccount{}, fmt.Errorf("repository: find %s account: %w", r.table, err)
	}
	a.Role = r.role
	a.FailedLoginCount = int(failedLogins)
	a.TOTPFailedAttempts = int(totpFailures)
	return a, nil
}

// ReserveLoginAttempt counts one login attempt (password or 2FA code) before it is checked, in a
// single UPDATE. Counting first closes the race where many parallel guesses all read "not locked"
// before any failure is written: once maxAttempts are counted, the account is locked until lockUntil
// and further attempts are refused without being checked.
//
// It returns reserved=false when the account is locked at time now (the attempt must not be checked),
// and locksAccount=true when this attempt was the last one allowed and locked the account; the caller
// releases the lock again with ReleaseLoginAttempt if the attempt turns out to be right.
func (r *AccountRepository) ReserveLoginAttempt(ctx context.Context, id string, maxAttempts int, lockUntil, now time.Time) (reserved, locksAccount bool, err error) {
	query := `
		UPDATE ` + r.table + ` SET
			locked_until = CASE WHEN failed_login_count + 1 >= $2 THEN $3 ELSE locked_until END,
			failed_login_count = CASE WHEN failed_login_count + 1 >= $2 THEN 0 ELSE failed_login_count + 1 END,
			updated_at = now()
		WHERE id = $1 AND (locked_until IS NULL OR locked_until <= $4)
		RETURNING locked_until IS NOT DISTINCT FROM $3` // not "=": locked_until is NULL below the limit, and NULL = x is NULL

	err = r.pool.QueryRow(ctx, query, id, maxAttempts, lockUntil, now).Scan(&locksAccount)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("repository: reserve login attempt: %w", err)
	}
	return true, locksAccount, nil
}

// ReleaseLoginAttempt gives back an attempt that turned out right (a correct password in login step 1).
// When that attempt had locked the account (locksAccount from ReserveLoginAttempt), the lock is lifted
// and the count set back to the earlier failures.
func (r *AccountRepository) ReleaseLoginAttempt(ctx context.Context, id string, maxAttempts int, lockedByAttempt bool) error {
	query := `UPDATE ` + r.table + ` SET failed_login_count = GREATEST(failed_login_count - 1, 0), updated_at = now() WHERE id = $1`
	args := []any{id}
	if lockedByAttempt {
		query = `UPDATE ` + r.table + ` SET locked_until = NULL, failed_login_count = $2, updated_at = now() WHERE id = $1`
		args = append(args, maxAttempts-1)
	}
	if _, err := r.pool.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("repository: release login attempt: %w", err)
	}
	return nil
}

// RecordLoginSuccess clears the failure count and lock and sets last_login_at.
func (r *AccountRepository) RecordLoginSuccess(ctx context.Context, id string, at time.Time) error {
	query := `UPDATE ` + r.table + `
		SET failed_login_count = 0, locked_until = NULL, last_login_at = $2, updated_at = now()
		WHERE id = $1`
	if _, err := r.pool.Exec(ctx, query, id, at); err != nil {
		return fmt.Errorf("repository: record login success: %w", err)
	}
	return nil
}

// StartTOTPSetup stores a new (encrypted) authenticator secret and resets the setup attempt count.
// It returns model.ErrTOTPAlreadyEnabled when setup was already completed.
func (r *AccountRepository) StartTOTPSetup(ctx context.Context, id, secretEnc string) error {
	query := `UPDATE ` + r.table + `
		SET totp_secret = $2, totp_failed_attempts = 0, updated_at = now()
		WHERE id = $1 AND totp_enabled_at IS NULL AND deleted_at IS NULL`
	tag, err := r.pool.Exec(ctx, query, id, secretEnc)
	if err != nil {
		return fmt.Errorf("repository: start totp setup: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrTOTPAlreadyEnabled
	}
	return nil
}

// ReserveTOTPSetupAttempt counts one setup-verification attempt before the code is checked
// (same race reasoning as ReserveLoginAttempt). It returns reserved=false once maxAttempts were
// used; StartTOTPSetup resets the count.
func (r *AccountRepository) ReserveTOTPSetupAttempt(ctx context.Context, id string, maxAttempts int) (reserved bool, attempt int, err error) {
	query := `UPDATE ` + r.table + `
		SET totp_failed_attempts = totp_failed_attempts + 1, updated_at = now()
		WHERE id = $1 AND totp_failed_attempts < $2
		RETURNING totp_failed_attempts`
	var count int16
	err = r.pool.QueryRow(ctx, query, id, maxAttempts).Scan(&count)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, fmt.Errorf("repository: reserve totp setup attempt: %w", err)
	}
	return true, int(count), nil
}

// EnableTOTP finishes the setup in one transaction: marks TOTP enabled, remembers the step of the
// confirming code (so it cannot be replayed at login) and replaces the backup codes.
// It returns model.ErrTOTPAlreadyEnabled when a concurrent request finished the setup first.
func (r *AccountRepository) EnableTOTP(ctx context.Context, id string, step int64, backupCodeHashes []string, at time.Time) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		enable := `UPDATE ` + r.table + `
			SET totp_enabled_at = $2, totp_last_used_step = $3, totp_failed_attempts = 0, updated_at = now()
			WHERE id = $1 AND totp_enabled_at IS NULL`
		tag, err := tx.Exec(ctx, enable, id, at, step)
		if err != nil {
			return fmt.Errorf("repository: enable totp: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return model.ErrTOTPAlreadyEnabled
		}

		if _, err := tx.Exec(ctx, `DELETE FROM backup_codes WHERE `+r.ownerColumn+` = $1`, id); err != nil {
			return fmt.Errorf("repository: delete old backup codes: %w", err)
		}
		insert := `INSERT INTO backup_codes (` + r.ownerColumn + `, code_hash) VALUES ($1, $2)`
		batch := &pgx.Batch{}
		for _, hash := range backupCodeHashes {
			batch.Queue(insert, id, hash)
		}
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return fmt.Errorf("repository: insert backup codes: %w", err)
		}
		return nil
	})
}

// ClaimTOTPStep records step as used if it is newer than the last used step.
// It returns false when the step (or a newer one) was already used: the code is a replay.
func (r *AccountRepository) ClaimTOTPStep(ctx context.Context, id string, step int64) (bool, error) {
	query := `UPDATE ` + r.table + `
		SET totp_last_used_step = $2, updated_at = now()
		WHERE id = $1 AND (totp_last_used_step IS NULL OR totp_last_used_step < $2)`
	tag, err := r.pool.Exec(ctx, query, id, step)
	if err != nil {
		return false, fmt.Errorf("repository: claim totp step: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ListUnusedBackupCodes returns the hashes of the account's unused backup codes.
func (r *AccountRepository) ListUnusedBackupCodes(ctx context.Context, id string) ([]model.BackupCode, error) {
	query := `SELECT id, code_hash FROM backup_codes WHERE ` + r.ownerColumn + ` = $1 AND used_at IS NULL`
	rows, err := r.pool.Query(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("repository: list backup codes: %w", err)
	}
	codes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.BackupCode, error) {
		var c model.BackupCode
		err := row.Scan(&c.ID, &c.CodeHash)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("repository: scan backup codes: %w", err)
	}
	return codes, nil
}

// UseBackupCode marks a backup code used. It returns false when a concurrent request used it first.
func (r *AccountRepository) UseBackupCode(ctx context.Context, codeID string, at time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE backup_codes SET used_at = $2 WHERE id = $1 AND used_at IS NULL`, codeID, at)
	if err != nil {
		return false, fmt.Errorf("repository: use backup code: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RefreshTokenRepository stores refresh token hashes for one role.
type RefreshTokenRepository struct {
	pool        *pgxpool.Pool
	ownerColumn string
}

// NewRefreshTokenRepository returns the refresh token repository for role. It panics on an unknown role.
func NewRefreshTokenRepository(pool *pgxpool.Pool, role model.Role) *RefreshTokenRepository {
	names := tablesFor(role)
	return &RefreshTokenRepository{pool: pool, ownerColumn: names.ownerColumn}
}

// Create stores the hash of a new refresh token for userID.
func (r *RefreshTokenRepository) Create(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error {
	query := `INSERT INTO refresh_tokens (` + r.ownerColumn + `, token_hash, expires_at) VALUES ($1, $2, $3)`
	if _, err := r.pool.Exec(ctx, query, userID, tokenHash, expiresAt); err != nil {
		return fmt.Errorf("repository: create refresh token: %w", err)
	}
	return nil
}

// FindByHash returns the token with this hash owned by an account of this role,
// or model.ErrTokenRevoked when there is none.
func (r *RefreshTokenRepository) FindByHash(ctx context.Context, tokenHash string) (model.RefreshToken, error) {
	query := `SELECT id, ` + r.ownerColumn + `, expires_at, revoked_at FROM refresh_tokens
		WHERE token_hash = $1 AND ` + r.ownerColumn + ` IS NOT NULL`
	var t model.RefreshToken
	err := r.pool.QueryRow(ctx, query, tokenHash).Scan(&t.ID, &t.UserID, &t.ExpiresAt, &t.RevokedAt)
	if isNotFound(err) {
		return model.RefreshToken{}, model.ErrTokenRevoked
	}
	if err != nil {
		return model.RefreshToken{}, fmt.Errorf("repository: find refresh token: %w", err)
	}
	return t, nil
}

// Rotate revokes the old token and stores the new one in one transaction, linking them through
// replaced_by. It returns model.ErrTokenRevoked when the old token was revoked concurrently.
func (r *RefreshTokenRepository) Rotate(ctx context.Context, oldID, userID, newHash string, expiresAt, at time.Time) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		insert := `INSERT INTO refresh_tokens (` + r.ownerColumn + `, token_hash, expires_at) VALUES ($1, $2, $3) RETURNING id`
		var newID string
		if err := tx.QueryRow(ctx, insert, userID, newHash, expiresAt).Scan(&newID); err != nil {
			return fmt.Errorf("repository: insert rotated refresh token: %w", err)
		}
		revoke := `UPDATE refresh_tokens SET revoked_at = $2, replaced_by = $3 WHERE id = $1 AND revoked_at IS NULL`
		tag, err := tx.Exec(ctx, revoke, oldID, at, newID)
		if err != nil {
			return fmt.Errorf("repository: revoke rotated refresh token: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return model.ErrTokenRevoked
		}
		return nil
	})
}

// RevokeAll revokes every active refresh token of userID (used when a revoked token is reused).
func (r *RefreshTokenRepository) RevokeAll(ctx context.Context, userID string, at time.Time) error {
	return revokeAllRefreshTokens(ctx, r.pool, r.ownerColumn, userID, at)
}

// execer is what both the pool and a transaction offer for statements without rows.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// revokeAllRefreshTokens revokes every active refresh token of userID, the owner of ownerColumn
// (passenger_id or driver_id, from roleTables). It runs on the pool or inside a transaction, so a
// password change can revoke in the same transaction that stores the new hash.
func revokeAllRefreshTokens(ctx context.Context, db execer, ownerColumn, userID string, at time.Time) error {
	query := `UPDATE refresh_tokens SET revoked_at = $2 WHERE ` + ownerColumn + ` = $1 AND revoked_at IS NULL`
	if _, err := db.Exec(ctx, query, userID, at); err != nil {
		return fmt.Errorf("repository: revoke all refresh tokens: %w", err)
	}
	return nil
}

// Revoke revokes the token with this hash if userID owns it. Unknown tokens are ignored (logout is idempotent).
func (r *RefreshTokenRepository) Revoke(ctx context.Context, userID, tokenHash string, at time.Time) error {
	query := `UPDATE refresh_tokens SET revoked_at = $3
		WHERE token_hash = $2 AND ` + r.ownerColumn + ` = $1 AND revoked_at IS NULL`
	if _, err := r.pool.Exec(ctx, query, userID, tokenHash, at); err != nil {
		return fmt.Errorf("repository: revoke refresh token: %w", err)
	}
	return nil
}

// isNotFound reports a missing row, or an ID that is not a valid UUID (which cannot exist either).
func isNotFound(err error) bool {
	pgErr, ok := asPgError(err)
	return errors.Is(err, pgx.ErrNoRows) || (ok && pgErr.Code == invalidTextRepresentation)
}
