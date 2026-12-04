package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/security"
)

// Token lifetimes and limits from the auth contracts. refreshTokenTTL is not in the contracts:
// 30 days is an assumption the user can change.
const (
	SetupTokenTTL   = 15 * time.Minute
	MFATokenTTL     = 5 * time.Minute
	AccessTokenTTL  = 15 * time.Minute
	refreshTokenTTL = 30 * 24 * time.Hour

	maxLoginAttempts     = 5 // wrong passwords or wrong 2FA codes before the account is locked
	loginLockDuration    = 15 * time.Minute
	maxTOTPSetupAttempts = 5 // wrong codes while confirming setup before it must start again
	backupCodeCount      = 8

	// timingDummyPassword is hashed once at startup. Login verifies against that hash when the
	// identifier is unknown, so the response time does not reveal which accounts exist.
	timingDummyPassword = "ryde-timing-dummy-password"
)

// AccountStore is what AuthService needs from the passengers or drivers table.
// repository.AccountRepository satisfies it.
type AccountStore interface {
	FindByEmail(ctx context.Context, email string) (model.AuthAccount, error)
	FindByPhone(ctx context.Context, phone string) (model.AuthAccount, error)
	GetByID(ctx context.Context, id string) (model.AuthAccount, error)
	ReserveLoginAttempt(ctx context.Context, id string, maxAttempts int, lockUntil, now time.Time) (reserved, locksAccount bool, err error)
	ReleaseLoginAttempt(ctx context.Context, id string, maxAttempts int, lockedByAttempt bool) error
	RecordLoginSuccess(ctx context.Context, id string, at time.Time) error
	StartTOTPSetup(ctx context.Context, id, secretEnc string) error
	ReserveTOTPSetupAttempt(ctx context.Context, id string, maxAttempts int) (reserved bool, attempt int, err error)
	EnableTOTP(ctx context.Context, id string, step int64, backupCodeHashes []string, at time.Time) error
	ClaimTOTPStep(ctx context.Context, id string, step int64) (bool, error)
	ListUnusedBackupCodes(ctx context.Context, id string) ([]model.BackupCode, error)
	UseBackupCode(ctx context.Context, codeID string, at time.Time) (bool, error)
}

// RefreshTokenStore keeps refresh token hashes. repository.RefreshTokenRepository satisfies it.
type RefreshTokenStore interface {
	Create(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error
	FindByHash(ctx context.Context, tokenHash string) (model.RefreshToken, error)
	Rotate(ctx context.Context, oldID, userID, newHash string, expiresAt, at time.Time) error
	RevokeAll(ctx context.Context, userID string, at time.Time) error
	Revoke(ctx context.Context, userID, tokenHash string, at time.Time) error
}

// TokenIssuer signs and checks JWTs. security.TokenIssuer satisfies it.
type TokenIssuer interface {
	Issue(userID, role string, typ security.TokenType, ttl time.Duration) (string, error)
	Parse(token string, typ security.TokenType, role string) (security.Claims, error)
}

// PasswordHashVerifier hashes and verifies secrets. security.Argon2idHasher satisfies it.
type PasswordHashVerifier interface {
	PasswordHasher
	Verify(password, encoded string) (bool, error)
}

// TOTPProvider creates and checks authenticator codes. security.TOTP satisfies it.
type TOTPProvider interface {
	Generate(accountName string) (security.TOTPEnrollment, error)
	Validate(secret, code string, now time.Time) (step int64, ok bool)
}

// FieldEncrypter encrypts single column values. security.FieldCipher satisfies it.
type FieldEncrypter interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(encoded string) (string, error)
}

// AuthDeps groups AuthService's collaborators. Now is the clock; nil means time.Now.
type AuthDeps struct {
	Accounts      AccountStore
	RefreshTokens RefreshTokenStore
	Tokens        TokenIssuer
	Hasher        PasswordHashVerifier
	TOTP          TOTPProvider
	Cipher        FieldEncrypter
	Now           Clock
}

// IssuedToken is a signed token and how long it stays valid.
type IssuedToken struct {
	Token     string
	ExpiresIn time.Duration
}

// TOTPSetup is what the app needs to add the account to Google Authenticator.
type TOTPSetup struct {
	OTPAuthURI string
	Secret     string
}

// Session is the result of a complete login or a refresh.
type Session struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    time.Duration
	Account      model.AuthAccount
}

// AuthService runs registration step 2-3, login, refresh and logout for one role.
// main builds one instance for passengers and one for drivers; their stores only see their own table.
type AuthService struct {
	role      model.Role
	deps      AuthDeps
	dummyHash string
}

// NewAuthService returns the auth service for role.
func NewAuthService(role model.Role, deps AuthDeps) (*AuthService, error) {
	deps.Now = clockOrDefault(deps.Now)
	dummyHash, err := deps.Hasher.Hash(timingDummyPassword)
	if err != nil {
		return nil, fmt.Errorf("service: hash timing dummy: %w", err)
	}
	return &AuthService{role: role, deps: deps, dummyHash: dummyHash}, nil
}

// Role returns the role this service serves.
func (s *AuthService) Role() model.Role {
	return s.role
}

// IssueSetupToken returns a setup token for userID, used after registration and when login
// finds an unfinished authenticator setup.
func (s *AuthService) IssueSetupToken(userID string) (IssuedToken, error) {
	return s.issue(userID, security.TokenTypeSetup, SetupTokenTTL)
}

// StartTOTPSetup creates a new authenticator secret for the account of setupToken.
// Calling it again replaces the secret and resets the wrong-code count ("start setup again").
// Errors: model.ErrInvalidSetupToken, model.ErrTOTPAlreadyEnabled.
func (s *AuthService) StartTOTPSetup(ctx context.Context, setupToken string) (TOTPSetup, error) {
	account, err := s.accountFromSetupToken(ctx, setupToken)
	if err != nil {
		return TOTPSetup{}, err
	}
	enrollment, err := s.deps.TOTP.Generate(account.Email)
	if err != nil {
		return TOTPSetup{}, err
	}
	secretEnc, err := s.deps.Cipher.Encrypt(enrollment.Secret)
	if err != nil {
		return TOTPSetup{}, fmt.Errorf("service: encrypt totp secret: %w", err)
	}
	if err := s.deps.Accounts.StartTOTPSetup(ctx, account.ID, secretEnc); err != nil {
		return TOTPSetup{}, err
	}
	return TOTPSetup{OTPAuthURI: enrollment.URI, Secret: enrollment.Secret}, nil
}

// VerifyTOTPSetup checks the first authenticator code. On success the account becomes active and
// the 8 backup codes are returned in plain text, the only time they are ever shown.
// No session is created: the user logs in afterwards with password and authenticator code.
// Errors: model.ErrInvalidSetupToken, model.ErrTOTPAlreadyEnabled, model.ErrInvalidCode,
// model.ErrTooManyAttempts.
func (s *AuthService) VerifyTOTPSetup(ctx context.Context, setupToken, code string) ([]string, error) {
	account, err := s.accountFromSetupToken(ctx, setupToken)
	if err != nil {
		return nil, err
	}
	if account.TOTPSecretEnc == nil {
		return nil, fmt.Errorf("%w: start authenticator setup first", model.ErrInvalidCode)
	}
	// The attempt is counted before the code is checked, so parallel requests cannot exceed the limit.
	// The limit protects little on its own (whoever holds the setup token got the secret), but it keeps
	// a stolen setup token from being used to probe codes without end.
	reserved, attempt, err := s.deps.Accounts.ReserveTOTPSetupAttempt(ctx, account.ID, maxTOTPSetupAttempts)
	if err != nil {
		return nil, err
	}
	if !reserved {
		return nil, model.ErrTooManyAttempts
	}

	now := s.deps.Now()
	step, ok, err := s.validateTOTP(account, code, now)
	if err != nil {
		return nil, err
	}
	if !ok {
		if attempt >= maxTOTPSetupAttempts {
			return nil, model.ErrTooManyAttempts
		}
		return nil, model.ErrInvalidCode
	}

	codes, hashes, err := s.newBackupCodes()
	if err != nil {
		return nil, err
	}
	if err := s.deps.Accounts.EnableTOTP(ctx, account.ID, step, hashes, now); err != nil {
		return nil, err
	}
	return codes, nil
}

// Login is step 1: it checks the email or phone and the password and returns a short-lived
// MFA token for LoginTwoFactor.
// Errors: model.ErrInvalidCredentials (same for unknown identifier and wrong password),
// *model.AccountLockedError, *model.SetupRequiredError (carries a new setup token).
func (s *AuthService) Login(ctx context.Context, identifier, password string) (IssuedToken, error) {
	account, err := s.findByIdentifier(ctx, identifier)
	if errors.Is(err, model.ErrAccountNotFound) {
		_, _ = s.deps.Hasher.Verify(password, s.dummyHash) // equalize timing; result ignored
		return IssuedToken{}, model.ErrInvalidCredentials
	}
	if err != nil {
		return IssuedToken{}, err
	}

	now := s.deps.Now()
	attempt, err := s.reserveLoginAttempt(ctx, account, now)
	if err != nil {
		return IssuedToken{}, err
	}
	ok, err := s.deps.Hasher.Verify(password, account.PasswordHash)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("service: verify password: %w", err)
	}
	if !ok {
		return IssuedToken{}, attempt.failed(ctx, s.role, account.ID, model.ErrInvalidCredentials)
	}
	// A right password gives its attempt back but does not reset the earlier failures: those are reset
	// only after the second step succeeds. Otherwise someone who knows the password could guess
	// authenticator codes without ever being locked.
	if err := s.deps.Accounts.ReleaseLoginAttempt(ctx, account.ID, maxLoginAttempts, attempt.locksAccount); err != nil {
		return IssuedToken{}, err
	}

	if !account.TOTPEnabled() {
		setup, err := s.IssueSetupToken(account.ID)
		if err != nil {
			return IssuedToken{}, err
		}
		return IssuedToken{}, &model.SetupRequiredError{SetupToken: setup.Token}
	}
	return s.issue(account.ID, security.TokenTypeMFA, MFATokenTTL)
}

// LoginTwoFactor is step 2: it checks the authenticator code or one backup code (exactly one of
// them must be given) and returns the session. Wrong codes count toward the same lock as passwords.
// Errors: model.ErrInvalidInput, model.ErrMFATokenExpired, model.ErrInvalidCode,
// *model.AccountLockedError.
func (s *AuthService) LoginTwoFactor(ctx context.Context, mfaToken, code, backupCode string) (Session, error) {
	code, backupCode = strings.TrimSpace(code), strings.TrimSpace(backupCode)
	if (code == "") == (backupCode == "") {
		return Session{}, fmt.Errorf("%w: send either code or backup_code", model.ErrInvalidInput)
	}
	claims, err := s.deps.Tokens.Parse(mfaToken, security.TokenTypeMFA, string(s.role))
	if err != nil {
		return Session{}, model.ErrMFATokenExpired
	}
	account, err := s.deps.Accounts.GetByID(ctx, claims.Subject)
	if errors.Is(err, model.ErrAccountNotFound) {
		return Session{}, model.ErrMFATokenExpired
	}
	if err != nil {
		return Session{}, err
	}

	now := s.deps.Now()
	attempt, err := s.reserveLoginAttempt(ctx, account, now)
	if err != nil {
		return Session{}, err
	}
	var ok bool
	if code != "" {
		ok, err = s.useTOTPCode(ctx, account, code, now)
	} else {
		ok, err = s.useBackupCode(ctx, account.ID, backupCode, now)
	}
	if err != nil {
		return Session{}, err
	}
	if !ok {
		return Session{}, attempt.failed(ctx, s.role, account.ID, model.ErrInvalidCode)
	}

	if err := s.deps.Accounts.RecordLoginSuccess(ctx, account.ID, now); err != nil {
		return Session{}, err
	}
	return s.newSession(ctx, account, now)
}

// Refresh exchanges a refresh token for a new access and refresh token. The old refresh token
// stops working. Presenting a token that was already revoked means it leaked or was stolen,
// so every session of that user is revoked.
// Errors: model.ErrTokenRevoked.
func (s *AuthService) Refresh(ctx context.Context, refreshToken string) (Session, error) {
	stored, err := s.deps.RefreshTokens.FindByHash(ctx, security.SHA256Hex(refreshToken))
	if err != nil {
		return Session{}, err
	}
	now := s.deps.Now()
	if stored.RevokedAt != nil {
		return Session{}, s.revokeAllAfterReuse(ctx, stored.UserID, now)
	}
	if !stored.ExpiresAt.After(now) {
		return Session{}, model.ErrTokenRevoked
	}
	account, err := s.deps.Accounts.GetByID(ctx, stored.UserID)
	if errors.Is(err, model.ErrAccountNotFound) {
		return Session{}, model.ErrTokenRevoked
	}
	if err != nil {
		return Session{}, err
	}

	access, err := s.issue(account.ID, security.TokenTypeAccess, AccessTokenTTL)
	if err != nil {
		return Session{}, err
	}
	newRefresh, err := security.NewRefreshToken()
	if err != nil {
		return Session{}, err
	}
	err = s.deps.RefreshTokens.Rotate(ctx, stored.ID, account.ID, security.SHA256Hex(newRefresh), now.Add(refreshTokenTTL), now)
	if errors.Is(err, model.ErrTokenRevoked) {
		// Two requests raced with the same token: one of them is a reuse.
		return Session{}, s.revokeAllAfterReuse(ctx, account.ID, now)
	}
	if err != nil {
		return Session{}, err
	}
	return Session{AccessToken: access.Token, RefreshToken: newRefresh, ExpiresIn: access.ExpiresIn, Account: account}, nil
}

// Logout revokes refreshToken if it belongs to userID. Unknown tokens are ignored.
func (s *AuthService) Logout(ctx context.Context, userID, refreshToken string) error {
	return s.deps.RefreshTokens.Revoke(ctx, userID, security.SHA256Hex(refreshToken), s.deps.Now())
}

// Authenticate checks an access token of this role and returns the account ID.
// Errors: model.ErrUnauthorized.
func (s *AuthService) Authenticate(accessToken string) (string, error) {
	claims, err := s.deps.Tokens.Parse(accessToken, security.TokenTypeAccess, string(s.role))
	if err != nil {
		return "", model.ErrUnauthorized
	}
	return claims.Subject, nil
}

func (s *AuthService) issue(userID string, typ security.TokenType, ttl time.Duration) (IssuedToken, error) {
	token, err := s.deps.Tokens.Issue(userID, string(s.role), typ, ttl)
	if err != nil {
		return IssuedToken{}, err
	}
	return IssuedToken{Token: token, ExpiresIn: ttl}, nil
}

// accountFromSetupToken resolves a setup token to an account whose setup is not finished.
func (s *AuthService) accountFromSetupToken(ctx context.Context, setupToken string) (model.AuthAccount, error) {
	claims, err := s.deps.Tokens.Parse(setupToken, security.TokenTypeSetup, string(s.role))
	if err != nil {
		return model.AuthAccount{}, model.ErrInvalidSetupToken
	}
	account, err := s.deps.Accounts.GetByID(ctx, claims.Subject)
	if errors.Is(err, model.ErrAccountNotFound) {
		return model.AuthAccount{}, model.ErrInvalidSetupToken
	}
	if err != nil {
		return model.AuthAccount{}, err
	}
	if account.TOTPEnabled() {
		return model.AuthAccount{}, model.ErrTOTPAlreadyEnabled
	}
	return account, nil
}

// findByIdentifier looks up by email when the identifier contains "@", otherwise by phone.
// An identifier that is neither is reported as model.ErrAccountNotFound.
func (s *AuthService) findByIdentifier(ctx context.Context, identifier string) (model.AuthAccount, error) {
	if strings.Contains(identifier, emailMarker) {
		return s.deps.Accounts.FindByEmail(ctx, normalizeEmail(identifier))
	}
	phone, err := NormalizePhone(identifier)
	if err != nil {
		return model.AuthAccount{}, model.ErrAccountNotFound
	}
	return s.deps.Accounts.FindByPhone(ctx, phone)
}

// loginAttempt is a counted login attempt (see AccountStore.ReserveLoginAttempt).
type loginAttempt struct {
	locksAccount bool      // this attempt was the last one allowed
	lockUntil    time.Time // lock end if locksAccount
}

// reserveLoginAttempt counts the attempt before it is checked. It returns *model.AccountLockedError
// when the account is locked, so the attempt must not be checked at all.
func (s *AuthService) reserveLoginAttempt(ctx context.Context, account model.AuthAccount, now time.Time) (loginAttempt, error) {
	if account.LockedAt(now) {
		return loginAttempt{}, &model.AccountLockedError{Until: *account.LockedUntil}
	}
	lockUntil := now.Add(loginLockDuration)
	reserved, locksAccount, err := s.deps.Accounts.ReserveLoginAttempt(ctx, account.ID, maxLoginAttempts, lockUntil, now)
	if err != nil {
		return loginAttempt{}, err
	}
	if !reserved {
		// A parallel attempt locked the account after it was read; report the stored lock end.
		current, err := s.deps.Accounts.GetByID(ctx, account.ID)
		if err != nil {
			// The estimated lock end is still a correct answer; only the exact time is lost.
			slog.WarnContext(ctx, "read lock end failed", "role", s.role, "account_id", account.ID, "error", err)
		} else if current.LockedAt(now) {
			lockUntil = *current.LockedUntil
		}
		return loginAttempt{}, &model.AccountLockedError{Until: lockUntil}
	}
	return loginAttempt{locksAccount: locksAccount, lockUntil: lockUntil}, nil
}

// failed returns failure, or *model.AccountLockedError when this attempt was the last one allowed.
func (a loginAttempt) failed(ctx context.Context, role model.Role, accountID string, failure error) error {
	if !a.locksAccount {
		return failure
	}
	slog.WarnContext(ctx, "account locked after failed logins", "role", role, "account_id", accountID)
	return &model.AccountLockedError{Until: a.lockUntil}
}

func (s *AuthService) validateTOTP(account model.AuthAccount, code string, now time.Time) (int64, bool, error) {
	if account.TOTPSecretEnc == nil {
		return 0, false, nil
	}
	secret, err := s.deps.Cipher.Decrypt(*account.TOTPSecretEnc)
	if err != nil {
		return 0, false, fmt.Errorf("service: decrypt totp secret: %w", err)
	}
	step, ok := s.deps.TOTP.Validate(secret, code, now)
	return step, ok, nil
}

// useTOTPCode accepts a valid code only once: its time step must be newer than the last used one.
func (s *AuthService) useTOTPCode(ctx context.Context, account model.AuthAccount, code string, now time.Time) (bool, error) {
	step, ok, err := s.validateTOTP(account, code, now)
	if err != nil || !ok {
		return false, err
	}
	return s.deps.Accounts.ClaimTOTPStep(ctx, account.ID, step)
}

// useBackupCode finds the unused backup code that matches and marks it used.
func (s *AuthService) useBackupCode(ctx context.Context, accountID, backupCode string, now time.Time) (bool, error) {
	codes, err := s.deps.Accounts.ListUnusedBackupCodes(ctx, accountID)
	if err != nil {
		return false, err
	}
	normalized := security.NormalizeBackupCode(backupCode)
	for _, stored := range codes {
		match, err := s.deps.Hasher.Verify(normalized, stored.CodeHash)
		if err != nil {
			return false, fmt.Errorf("service: verify backup code: %w", err)
		}
		if match {
			return s.deps.Accounts.UseBackupCode(ctx, stored.ID, now)
		}
	}
	return false, nil
}

// newBackupCodes returns the codes to show once and the hashes to store.
func (s *AuthService) newBackupCodes() (codes, hashes []string, err error) {
	codes = make([]string, 0, backupCodeCount)
	hashes = make([]string, 0, backupCodeCount)
	for range backupCodeCount {
		code, err := security.NewBackupCode()
		if err != nil {
			return nil, nil, err
		}
		hash, err := s.deps.Hasher.Hash(security.NormalizeBackupCode(code))
		if err != nil {
			return nil, nil, fmt.Errorf("service: hash backup code: %w", err)
		}
		codes = append(codes, code)
		hashes = append(hashes, hash)
	}
	return codes, hashes, nil
}

func (s *AuthService) newSession(ctx context.Context, account model.AuthAccount, now time.Time) (Session, error) {
	access, err := s.issue(account.ID, security.TokenTypeAccess, AccessTokenTTL)
	if err != nil {
		return Session{}, err
	}
	refresh, err := security.NewRefreshToken()
	if err != nil {
		return Session{}, err
	}
	if err := s.deps.RefreshTokens.Create(ctx, account.ID, security.SHA256Hex(refresh), now.Add(refreshTokenTTL)); err != nil {
		return Session{}, err
	}
	return Session{AccessToken: access.Token, RefreshToken: refresh, ExpiresIn: access.ExpiresIn, Account: account}, nil
}

func (s *AuthService) revokeAllAfterReuse(ctx context.Context, userID string, now time.Time) error {
	slog.WarnContext(ctx, "revoked refresh token reused; revoking all sessions", "role", s.role, "account_id", userID)
	if err := s.deps.RefreshTokens.RevokeAll(ctx, userID, now); err != nil {
		return err
	}
	return model.ErrTokenRevoked
}
