package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/security"
	"ryde-service/internal/service"
)

const (
	accountID      = "a1b2c3d4-0000-4000-8000-000000000001"
	accountEmail   = "budi@example.com"
	accountPhone   = "+6281234567890"
	accountPass    = "S3cure-pass!"
	totpSecret     = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	jwtTestSecret  = "0123456789abcdef0123456789abcdef"
	maxFailures    = 5
	wrongTOTPCode  = "000000"
	setupAttempts  = 5
	backupCodeSize = 8
)

// authFixture runs the real AuthService with real JWT and TOTP code, in-memory stores,
// the fake hasher (fast) and a settable clock.
type authFixture struct {
	t        *testing.T
	svc      *service.AuthService
	accounts *fakeAccountStore
	refresh  *fakeRefreshStore
	clock    *testClock
	tokens   *security.TokenIssuer
	totp     *security.TOTP
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	f := &authFixture{t: t, accounts: newFakeAccountStore(), refresh: &fakeRefreshStore{}, clock: newTestClock(), totp: security.NewTOTP()}
	tokens, err := security.NewTokenIssuer([]byte(jwtTestSecret), f.clock.Now)
	if err != nil {
		t.Fatalf("NewTokenIssuer() error = %v", err)
	}
	f.tokens = tokens
	f.svc, err = service.NewAuthService(model.RolePassenger, service.AuthDeps{
		Accounts: f.accounts, RefreshTokens: f.refresh, Tokens: tokens, Hasher: fakeHasher{},
		TOTP: f.totp, Cipher: fakeCipher{}, Now: f.clock.Clock(),
	})
	if err != nil {
		t.Fatalf("NewAuthService() error = %v", err)
	}
	return f
}

// addAccount stores a passenger; withTOTP finishes the authenticator setup with totpSecret.
func (f *authFixture) addAccount(withTOTP bool) *model.AuthAccount {
	a := &model.AuthAccount{ID: accountID, Role: model.RolePassenger, Email: accountEmail, Phone: accountPhone,
		FullName: "Budi Santoso", PasswordHash: fakeHash + accountPass}
	if withTOTP {
		enc, _ := fakeCipher{}.Encrypt(totpSecret)
		enabled := fixedNow.Add(-time.Hour)
		a.TOTPSecretEnc, a.TOTPEnabledAt = &enc, &enabled
	}
	f.accounts.accounts[a.ID] = a
	return a
}

func (f *authFixture) code() string {
	f.t.Helper()
	code, err := f.totp.Code(totpSecret, f.clock.Now())
	if err != nil {
		f.t.Fatalf("Code() error = %v", err)
	}
	return code
}

func (f *authFixture) token(typ security.TokenType, role model.Role) string {
	f.t.Helper()
	token, err := f.tokens.Issue(accountID, string(role), typ, time.Minute)
	if err != nil {
		f.t.Fatalf("Issue() error = %v", err)
	}
	return token
}

func (f *authFixture) mfaToken() string {
	f.t.Helper()
	mfa, err := f.svc.Login(context.Background(), accountEmail, accountPass)
	if err != nil {
		f.t.Fatalf("Login() error = %v", err)
	}
	return mfa.Token
}

func (f *authFixture) loggedIn() service.Session {
	f.t.Helper()
	session, err := f.svc.LoginTwoFactor(context.Background(), f.mfaToken(), f.code(), "")
	if err != nil {
		f.t.Fatalf("LoginTwoFactor() error = %v", err)
	}
	return session
}

// ── Registration step 2: start setup ────────────────────────────────────

func TestStartTOTPSetup_StoresEncryptedSecret(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(false)

	setup, err := f.svc.StartTOTPSetup(context.Background(), f.token(security.TokenTypeSetup, model.RolePassenger))

	if err != nil {
		t.Fatalf("StartTOTPSetup() error = %v", err)
	}
	stored := f.accounts.accounts[accountID].TOTPSecretEnc
	if stored == nil || *stored != "enc:"+setup.Secret || setup.OTPAuthURI == "" {
		t.Errorf("stored secret = %v, setup = %+v; want the secret stored encrypted and a URI", stored, setup)
	}
}

func TestStartTOTPSetup_Errors(t *testing.T) {
	tests := []struct {
		name     string
		withTOTP bool
		token    func(*authFixture) string
		wantErr  error
	}{
		{name: "setup finished", withTOTP: true,
			token: func(f *authFixture) string { return f.token(security.TokenTypeSetup, model.RolePassenger) }, wantErr: model.ErrTOTPAlreadyEnabled},
		{name: "missing token", token: func(*authFixture) string { return "" }, wantErr: model.ErrInvalidSetupToken},
		{name: "mfa token instead of setup token",
			token: func(f *authFixture) string { return f.token(security.TokenTypeMFA, model.RolePassenger) }, wantErr: model.ErrInvalidSetupToken},
		{name: "driver setup token on passenger route",
			token: func(f *authFixture) string { return f.token(security.TokenTypeSetup, model.RoleDriver) }, wantErr: model.ErrInvalidSetupToken},
		{name: "expired token", token: func(f *authFixture) string {
			token := f.token(security.TokenTypeSetup, model.RolePassenger)
			f.clock.Advance(2 * time.Minute)
			return token
		}, wantErr: model.ErrInvalidSetupToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixture(t)
			f.addAccount(tt.withTOTP)

			_, err := f.svc.StartTOTPSetup(context.Background(), tt.token(f))

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("StartTOTPSetup() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// ── Registration step 3: verify first code ──────────────────────────────

// pendingSetup returns a fixture whose account started setup with totpSecret.
func pendingSetup(t *testing.T) (*authFixture, string) {
	f := newAuthFixture(t)
	f.addAccount(false)
	enc, _ := fakeCipher{}.Encrypt(totpSecret)
	f.accounts.accounts[accountID].TOTPSecretEnc = &enc
	return f, f.token(security.TokenTypeSetup, model.RolePassenger)
}

func TestVerifyTOTPSetup_ActivatesAndReturnsBackupCodes(t *testing.T) {
	f, setupToken := pendingSetup(t)

	codes, err := f.svc.VerifyTOTPSetup(context.Background(), setupToken, f.code())

	if err != nil {
		t.Fatalf("VerifyTOTPSetup() error = %v", err)
	}
	if len(codes) != backupCodeSize || len(f.accounts.backupCodes[accountID]) != backupCodeSize {
		t.Errorf("got %d codes, stored %d; want %d", len(codes), len(f.accounts.backupCodes[accountID]), backupCodeSize)
	}
	if stored := f.accounts.backupCodes[accountID][0].CodeHash; stored != fakeHash+security.NormalizeBackupCode(codes[0]) {
		t.Errorf("stored backup code = %q, want only the hash of the normalized code", stored)
	}
	if !f.accounts.accounts[accountID].TOTPEnabled() {
		t.Error("TOTP not enabled after a correct code")
	}
}

func TestVerifyTOTPSetup_CodeCannotBeReusedAtLogin(t *testing.T) {
	f, setupToken := pendingSetup(t)
	code := f.code()
	if _, err := f.svc.VerifyTOTPSetup(context.Background(), setupToken, code); err != nil {
		t.Fatalf("VerifyTOTPSetup() error = %v", err)
	}

	_, err := f.svc.LoginTwoFactor(context.Background(), f.mfaToken(), code, "")

	if !errors.Is(err, model.ErrInvalidCode) {
		t.Errorf("LoginTwoFactor(setup code) error = %v, want ErrInvalidCode", err)
	}
}

func TestVerifyTOTPSetup_WrongCodes(t *testing.T) {
	f, setupToken := pendingSetup(t)

	for attempt := 1; attempt < setupAttempts; attempt++ {
		if _, err := f.svc.VerifyTOTPSetup(context.Background(), setupToken, wrongTOTPCode); !errors.Is(err, model.ErrInvalidCode) {
			t.Fatalf("attempt %d: error = %v, want ErrInvalidCode", attempt, err)
		}
	}
	if _, err := f.svc.VerifyTOTPSetup(context.Background(), setupToken, wrongTOTPCode); !errors.Is(err, model.ErrTooManyAttempts) {
		t.Fatalf("attempt %d: error = %v, want ErrTooManyAttempts", setupAttempts, err)
	}
	if _, err := f.svc.VerifyTOTPSetup(context.Background(), setupToken, f.code()); !errors.Is(err, model.ErrTooManyAttempts) {
		t.Errorf("right code after the limit: error = %v, want ErrTooManyAttempts", err)
	}
}

func TestVerifyTOTPSetup_StartingAgainResetsAttempts(t *testing.T) {
	f, setupToken := pendingSetup(t)
	f.accounts.accounts[accountID].TOTPFailedAttempts = setupAttempts

	setup, err := f.svc.StartTOTPSetup(context.Background(), setupToken)
	if err != nil {
		t.Fatalf("StartTOTPSetup() error = %v", err)
	}
	code, _ := f.totp.Code(setup.Secret, f.clock.Now())

	if _, err := f.svc.VerifyTOTPSetup(context.Background(), setupToken, code); err != nil {
		t.Errorf("VerifyTOTPSetup() after restart error = %v, want nil", err)
	}
}

func TestVerifyTOTPSetup_BeforeSetupStarted(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(false)

	_, err := f.svc.VerifyTOTPSetup(context.Background(), f.token(security.TokenTypeSetup, model.RolePassenger), f.code())

	if !errors.Is(err, model.ErrInvalidCode) {
		t.Errorf("VerifyTOTPSetup() error = %v, want ErrInvalidCode", err)
	}
}

// ── Login step 1 ────────────────────────────────────────────────────────

func TestLogin_IssuesMFATokenByEmailOrPhone(t *testing.T) {
	for _, identifier := range []string{" BUDI@example.com ", "081234567890", "+62 812-3456-7890"} {
		t.Run(identifier, func(t *testing.T) {
			f := newAuthFixture(t)
			f.addAccount(true)

			mfa, err := f.svc.Login(context.Background(), identifier, accountPass)

			if err != nil {
				t.Fatalf("Login() error = %v", err)
			}
			if _, err := f.tokens.Parse(mfa.Token, security.TokenTypeMFA, string(model.RolePassenger)); err != nil || mfa.ExpiresIn != service.MFATokenTTL {
				t.Errorf("Login() = %+v; want a passenger MFA token valid %v (parse error %v)", mfa, service.MFATokenTTL, err)
			}
		})
	}
}

func TestLogin_RejectsUnknownAndWrongPasswordAlike(t *testing.T) {
	for _, tt := range []struct{ identifier, password string }{
		{identifier: "nobody@example.com", password: accountPass},
		{identifier: "not a phone", password: accountPass},
		{identifier: accountEmail, password: "wrong-password"},
	} {
		t.Run(tt.identifier+"/"+tt.password, func(t *testing.T) {
			f := newAuthFixture(t)
			f.addAccount(true)

			if _, err := f.svc.Login(context.Background(), tt.identifier, tt.password); !errors.Is(err, model.ErrInvalidCredentials) {
				t.Errorf("Login() error = %v, want ErrInvalidCredentials", err)
			}
		})
	}
}

func TestLogin_LocksAfterFiveWrongPasswords(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	for attempt := 1; attempt < maxFailures; attempt++ {
		if _, err := f.svc.Login(context.Background(), accountEmail, "wrong-password"); !errors.Is(err, model.ErrInvalidCredentials) {
			t.Fatalf("attempt %d: error = %v, want ErrInvalidCredentials", attempt, err)
		}
	}

	_, err := f.svc.Login(context.Background(), accountEmail, "wrong-password")

	var locked *model.AccountLockedError
	if !errors.As(err, &locked) || !locked.Until.Equal(fixedNow.Add(15*time.Minute)) {
		t.Fatalf("5th wrong password: error = %v, want AccountLockedError until +15 min", err)
	}
	if _, err := f.svc.Login(context.Background(), accountEmail, accountPass); !errors.Is(err, model.ErrAccountLocked) {
		t.Errorf("right password while locked: error = %v, want ErrAccountLocked", err)
	}
	f.clock.Advance(15 * time.Minute)
	if _, err := f.svc.Login(context.Background(), accountEmail, accountPass); err != nil {
		t.Errorf("right password after the lock: error = %v, want nil", err)
	}
}

func TestLogin_SetupNotFinishedReturnsNewSetupToken(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(false)

	_, err := f.svc.Login(context.Background(), accountEmail, accountPass)

	var setupRequired *model.SetupRequiredError
	if !errors.As(err, &setupRequired) {
		t.Fatalf("Login() error = %v, want SetupRequiredError", err)
	}
	if _, err := f.tokens.Parse(setupRequired.SetupToken, security.TokenTypeSetup, string(model.RolePassenger)); err != nil {
		t.Errorf("SetupToken does not parse as a passenger setup token: %v", err)
	}
}

// ── Login step 2 ────────────────────────────────────────────────────────

func TestLoginTwoFactor_WithCodeCreatesSession(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	f.accounts.accounts[accountID].FailedLoginCount = 3

	session := f.loggedIn()

	if _, err := f.tokens.Parse(session.AccessToken, security.TokenTypeAccess, string(model.RolePassenger)); err != nil {
		t.Errorf("AccessToken does not parse: %v", err)
	}
	if session.ExpiresIn != service.AccessTokenTTL || session.Account.ID != accountID {
		t.Errorf("Session = %+v, want 15 min access token for the account", session)
	}
	if len(f.refresh.records) != 1 || f.refresh.records[0].hash != security.SHA256Hex(session.RefreshToken) {
		t.Error("refresh token not stored as its SHA-256 hash")
	}
	if f.accounts.accounts[accountID].FailedLoginCount != 0 {
		t.Error("failed login count not reset after a full login")
	}
}

func TestLoginTwoFactor_SameCodeOnlyOnce(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	code := f.code()
	if _, err := f.svc.LoginTwoFactor(context.Background(), f.mfaToken(), code, ""); err != nil {
		t.Fatalf("first use: error = %v", err)
	}

	_, err := f.svc.LoginTwoFactor(context.Background(), f.mfaToken(), code, "")

	if !errors.Is(err, model.ErrInvalidCode) {
		t.Errorf("replayed code: error = %v, want ErrInvalidCode", err)
	}
}

func TestLoginTwoFactor_BackupCodeWorksOnce(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	f.accounts.setBackupCodes(accountID, []string{fakeHash + "7KQ29XMA", fakeHash + "P4ZT2LWC"})

	if _, err := f.svc.LoginTwoFactor(context.Background(), f.mfaToken(), "", "7kq2-9xma"); err != nil {
		t.Fatalf("first use (lower case): error = %v", err)
	}
	if _, err := f.svc.LoginTwoFactor(context.Background(), f.mfaToken(), "", "7KQ2-9XMA"); !errors.Is(err, model.ErrInvalidCode) {
		t.Errorf("second use: error = %v, want ErrInvalidCode", err)
	}
}

func TestLoginTwoFactor_Errors(t *testing.T) {
	tests := []struct {
		name       string
		mfaToken   func(*authFixture) string
		code       func(*authFixture) string
		backupCode string
		wantErr    error
	}{
		{name: "neither code", mfaToken: (*authFixture).mfaToken, code: func(*authFixture) string { return "" }, wantErr: model.ErrInvalidInput},
		{name: "both codes", mfaToken: (*authFixture).mfaToken, code: (*authFixture).code, backupCode: "7KQ2-9XMA", wantErr: model.ErrInvalidInput},
		{name: "wrong code", mfaToken: (*authFixture).mfaToken, code: func(*authFixture) string { return wrongTOTPCode }, wantErr: model.ErrInvalidCode},
		{name: "unknown backup code", mfaToken: (*authFixture).mfaToken, code: func(*authFixture) string { return "" }, backupCode: "AAAA-BBBB", wantErr: model.ErrInvalidCode},
		{name: "expired mfa token", mfaToken: func(f *authFixture) string {
			token := f.mfaToken()
			f.clock.Advance(service.MFATokenTTL + time.Second)
			return token
		}, code: (*authFixture).code, wantErr: model.ErrMFATokenExpired},
		{name: "driver mfa token on passenger route", mfaToken: func(f *authFixture) string {
			return f.token(security.TokenTypeMFA, model.RoleDriver)
		}, code: (*authFixture).code, wantErr: model.ErrMFATokenExpired},
		{name: "access token instead of mfa token", mfaToken: func(f *authFixture) string {
			return f.token(security.TokenTypeAccess, model.RolePassenger)
		}, code: (*authFixture).code, wantErr: model.ErrMFATokenExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixture(t)
			f.addAccount(true)
			mfa := tt.mfaToken(f)

			_, err := f.svc.LoginTwoFactor(context.Background(), mfa, tt.code(f), tt.backupCode)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("LoginTwoFactor() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestLoginTwoFactor_WrongCodesLockTheAccount(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	mfa := f.mfaToken()
	for attempt := 1; attempt < maxFailures; attempt++ {
		if _, err := f.svc.LoginTwoFactor(context.Background(), mfa, wrongTOTPCode, ""); !errors.Is(err, model.ErrInvalidCode) {
			t.Fatalf("attempt %d: error = %v, want ErrInvalidCode", attempt, err)
		}
	}

	_, err := f.svc.LoginTwoFactor(context.Background(), mfa, wrongTOTPCode, "")

	if !errors.Is(err, model.ErrAccountLocked) {
		t.Errorf("5th wrong code: error = %v, want ErrAccountLocked", err)
	}
	if _, err := f.svc.LoginTwoFactor(context.Background(), mfa, f.code(), ""); !errors.Is(err, model.ErrAccountLocked) {
		t.Errorf("right code while locked: error = %v, want ErrAccountLocked", err)
	}
}

func TestLoginTwoFactor_ParallelGuessesCannotPassTheLimit(t *testing.T) {
	const parallelGuesses = 50
	f := newAuthFixture(t)
	f.addAccount(true)
	mfa := f.mfaToken()

	errs := make(chan error, parallelGuesses)
	var wg sync.WaitGroup
	for range parallelGuesses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.svc.LoginTwoFactor(context.Background(), mfa, wrongTOTPCode, "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	checked := 0
	for err := range errs {
		if errors.Is(err, model.ErrInvalidCode) {
			checked++
		} else if !errors.Is(err, model.ErrAccountLocked) {
			t.Fatalf("unexpected error %v", err)
		}
	}
	// Login step 1 left 0 failures; 4 wrong codes answer INVALID_CODE, the 5th locks, the rest are refused unchecked.
	if checked != maxFailures-1 {
		t.Errorf("%d guesses were answered INVALID_CODE, want %d", checked, maxFailures-1)
	}
}

func TestLogin_RightPasswordKeepsEarlierFailures(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	for range 3 {
		_, _ = f.svc.Login(context.Background(), accountEmail, "wrong-password")
	}

	f.mfaToken()

	if got := f.accounts.accounts[accountID].FailedLoginCount; got != 3 {
		t.Errorf("FailedLoginCount = %d, want 3 (right password neither counts nor resets)", got)
	}
}

func TestLogin_RightPasswordOnLastAttemptDoesNotLock(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	for range maxFailures - 1 {
		_, _ = f.svc.Login(context.Background(), accountEmail, "wrong-password")
	}

	if _, err := f.svc.Login(context.Background(), accountEmail, accountPass); err != nil {
		t.Fatalf("right password on the last attempt: error = %v, want nil", err)
	}
	if a := f.accounts.accounts[accountID]; a.LockedUntil != nil || a.FailedLoginCount != maxFailures-1 {
		t.Errorf("account = locked %v, failures %d; want unlocked with %d failures", a.LockedUntil, a.FailedLoginCount, maxFailures-1)
	}
}

// ── Session ─────────────────────────────────────────────────────────────

func TestRefresh_RotatesToken(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	first := f.loggedIn()

	second, err := f.svc.Refresh(context.Background(), first.RefreshToken)

	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if second.RefreshToken == first.RefreshToken || second.AccessToken == "" {
		t.Errorf("Refresh() = %+v, want a new token pair", second)
	}
	if f.refresh.activeCount(accountID) != 1 {
		t.Errorf("active refresh tokens = %d, want 1 (old one revoked)", f.refresh.activeCount(accountID))
	}
}

func TestRefresh_ReusedTokenRevokesAllSessions(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	first := f.loggedIn()
	second, err := f.svc.Refresh(context.Background(), first.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}

	_, err = f.svc.Refresh(context.Background(), first.RefreshToken)

	if !errors.Is(err, model.ErrTokenRevoked) {
		t.Fatalf("reused token: error = %v, want ErrTokenRevoked", err)
	}
	if _, err := f.svc.Refresh(context.Background(), second.RefreshToken); !errors.Is(err, model.ErrTokenRevoked) {
		t.Errorf("newest token after reuse: error = %v, want ErrTokenRevoked", err)
	}
}

func TestRefresh_RejectsUnknownAndExpired(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	session := f.loggedIn()

	if _, err := f.svc.Refresh(context.Background(), "rt_unknown"); !errors.Is(err, model.ErrTokenRevoked) {
		t.Errorf("unknown token: error = %v, want ErrTokenRevoked", err)
	}
	f.clock.Advance(31 * 24 * time.Hour)
	if _, err := f.svc.Refresh(context.Background(), session.RefreshToken); !errors.Is(err, model.ErrTokenRevoked) {
		t.Errorf("expired token: error = %v, want ErrTokenRevoked", err)
	}
}

func TestLogout_RevokesRefreshToken(t *testing.T) {
	f := newAuthFixture(t)
	f.addAccount(true)
	session := f.loggedIn()

	if err := f.svc.Logout(context.Background(), accountID, session.RefreshToken); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}

	if _, err := f.svc.Refresh(context.Background(), session.RefreshToken); !errors.Is(err, model.ErrTokenRevoked) {
		t.Errorf("refresh after logout: error = %v, want ErrTokenRevoked", err)
	}
}

func TestAuthenticate(t *testing.T) {
	f := newAuthFixture(t)

	if id, err := f.svc.Authenticate(f.token(security.TokenTypeAccess, model.RolePassenger)); err != nil || id != accountID {
		t.Errorf("Authenticate(access) = %q, %v; want the account ID", id, err)
	}
	if _, err := f.svc.Authenticate(f.token(security.TokenTypeMFA, model.RolePassenger)); !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("Authenticate(mfa token) error = %v, want ErrUnauthorized", err)
	}
	if _, err := f.svc.Authenticate(f.token(security.TokenTypeAccess, model.RoleDriver)); !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("Authenticate(driver token) error = %v, want ErrUnauthorized", err)
	}
}
