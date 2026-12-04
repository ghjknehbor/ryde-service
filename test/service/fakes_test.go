package service_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// Hand-written in-memory fakes of the service's ports, so the services run without a database
// (like Mockito mocks, but with state). They mimic the SQL semantics of the repositories.

const fakeHash = "hashed:"

var fixedNow = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// testClock is a settable clock for service.Clock.
type testClock struct{ now time.Time }

func newTestClock() *testClock               { return &testClock{now: fixedNow} }
func (c *testClock) Now() time.Time          { return c.now }
func (c *testClock) Advance(d time.Duration) { c.now = c.now.Add(d) }
func (c *testClock) Clock() service.Clock    { return c.Now }

// fakeHasher prefixes the secret so tests can see it was hashed, and verifies by comparing.
type fakeHasher struct{ err error }

func (f fakeHasher) Hash(password string) (string, error) {
	return fakeHash + password, f.err
}

func (f fakeHasher) Verify(password, encoded string) (bool, error) {
	return encoded == fakeHash+password, nil
}

// fakeSetupIssuer returns a predictable setup token.
type fakeSetupIssuer struct{ err error }

func (f fakeSetupIssuer) IssueSetupToken(userID string) (service.IssuedToken, error) {
	return service.IssuedToken{Token: "setup-" + userID, ExpiresIn: service.SetupTokenTTL}, f.err
}

// fakeCipher reverses the "enc:" prefix; good enough where encryption itself is not under test.
type fakeCipher struct{}

func (fakeCipher) Encrypt(plain string) (string, error) { return "enc:" + plain, nil }
func (fakeCipher) Decrypt(enc string) (string, error)   { return strings.TrimPrefix(enc, "enc:"), nil }

type fakeBackupCode struct {
	model.BackupCode
	used bool
}

// fakeAccountStore is an in-memory service.AccountStore. The mutex makes each method atomic,
// like a single SQL statement, so tests can send parallel requests.
type fakeAccountStore struct {
	mu          sync.Mutex
	accounts    map[string]*model.AuthAccount
	backupCodes map[string][]*fakeBackupCode
	nextCodeID  int
}

func newFakeAccountStore() *fakeAccountStore {
	return &fakeAccountStore{accounts: map[string]*model.AuthAccount{}, backupCodes: map[string][]*fakeBackupCode{}}
}

func (f *fakeAccountStore) find(match func(model.AuthAccount) bool) (model.AuthAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.accounts {
		if match(*a) {
			return *a, nil
		}
	}
	return model.AuthAccount{}, model.ErrAccountNotFound
}

func (f *fakeAccountStore) FindByEmail(_ context.Context, email string) (model.AuthAccount, error) {
	return f.find(func(a model.AuthAccount) bool { return a.Email == email })
}

func (f *fakeAccountStore) FindByPhone(_ context.Context, phone string) (model.AuthAccount, error) {
	return f.find(func(a model.AuthAccount) bool { return a.Phone == phone })
}

func (f *fakeAccountStore) GetByID(_ context.Context, id string) (model.AuthAccount, error) {
	return f.find(func(a model.AuthAccount) bool { return a.ID == id })
}

func (f *fakeAccountStore) ReserveLoginAttempt(_ context.Context, id string, maxAttempts int, lockUntil, now time.Time) (bool, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.accounts[id]
	if a.LockedAt(now) {
		return false, false, nil
	}
	a.FailedLoginCount++
	if a.FailedLoginCount >= maxAttempts {
		a.FailedLoginCount = 0
		a.LockedUntil = &lockUntil
		return true, true, nil
	}
	return true, false, nil
}

func (f *fakeAccountStore) ReleaseLoginAttempt(_ context.Context, id string, maxAttempts int, lockedByAttempt bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.accounts[id]
	if lockedByAttempt {
		a.LockedUntil, a.FailedLoginCount = nil, maxAttempts-1
		return nil
	}
	a.FailedLoginCount = max(a.FailedLoginCount-1, 0)
	return nil
}

func (f *fakeAccountStore) RecordLoginSuccess(_ context.Context, id string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accounts[id].FailedLoginCount = 0
	f.accounts[id].LockedUntil = nil
	return nil
}

func (f *fakeAccountStore) StartTOTPSetup(_ context.Context, id, secretEnc string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.accounts[id]
	if a.TOTPEnabled() {
		return model.ErrTOTPAlreadyEnabled
	}
	a.TOTPSecretEnc = &secretEnc
	a.TOTPFailedAttempts = 0
	return nil
}

func (f *fakeAccountStore) ReserveTOTPSetupAttempt(_ context.Context, id string, maxAttempts int) (bool, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.accounts[id]
	if a.TOTPFailedAttempts >= maxAttempts {
		return false, 0, nil
	}
	a.TOTPFailedAttempts++
	return true, a.TOTPFailedAttempts, nil
}

func (f *fakeAccountStore) EnableTOTP(_ context.Context, id string, step int64, hashes []string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.accounts[id]
	if a.TOTPEnabled() {
		return model.ErrTOTPAlreadyEnabled
	}
	a.TOTPEnabledAt, a.TOTPLastUsedStep, a.TOTPFailedAttempts = &at, &step, 0
	f.setBackupCodes(id, hashes)
	return nil
}

func (f *fakeAccountStore) setBackupCodes(id string, hashes []string) {
	f.backupCodes[id] = nil
	for _, h := range hashes {
		f.nextCodeID++
		f.backupCodes[id] = append(f.backupCodes[id],
			&fakeBackupCode{BackupCode: model.BackupCode{ID: fmt.Sprint("bc-", f.nextCodeID), CodeHash: h}})
	}
}

func (f *fakeAccountStore) ClaimTOTPStep(_ context.Context, id string, step int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.accounts[id]
	if a.TOTPLastUsedStep != nil && *a.TOTPLastUsedStep >= step {
		return false, nil
	}
	a.TOTPLastUsedStep = &step
	return true, nil
}

func (f *fakeAccountStore) ListUnusedBackupCodes(_ context.Context, id string) ([]model.BackupCode, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.BackupCode
	for _, c := range f.backupCodes[id] {
		if !c.used {
			out = append(out, c.BackupCode)
		}
	}
	return out, nil
}

func (f *fakeAccountStore) UseBackupCode(_ context.Context, codeID string, _ time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, codes := range f.backupCodes {
		for _, c := range codes {
			if c.ID == codeID && !c.used {
				c.used = true
				return true, nil
			}
		}
	}
	return false, nil
}

type fakeRefreshRecord struct {
	model.RefreshToken
	hash string
}

// fakeRefreshStore is an in-memory service.RefreshTokenStore.
type fakeRefreshStore struct {
	records []*fakeRefreshRecord
}

func (f *fakeRefreshStore) Create(_ context.Context, userID, hash string, expiresAt time.Time) error {
	f.records = append(f.records, &fakeRefreshRecord{
		RefreshToken: model.RefreshToken{ID: fmt.Sprint("rt-", len(f.records)+1), UserID: userID, ExpiresAt: expiresAt},
		hash:         hash,
	})
	return nil
}

func (f *fakeRefreshStore) FindByHash(_ context.Context, hash string) (model.RefreshToken, error) {
	for _, r := range f.records {
		if r.hash == hash {
			return r.RefreshToken, nil
		}
	}
	return model.RefreshToken{}, model.ErrTokenRevoked
}

func (f *fakeRefreshStore) Rotate(ctx context.Context, oldID, userID, newHash string, expiresAt, at time.Time) error {
	for _, r := range f.records {
		if r.ID == oldID {
			if r.RevokedAt != nil {
				return model.ErrTokenRevoked
			}
			r.RevokedAt = &at
		}
	}
	return f.Create(ctx, userID, newHash, expiresAt)
}

func (f *fakeRefreshStore) RevokeAll(_ context.Context, userID string, at time.Time) error {
	for _, r := range f.records {
		if r.UserID == userID && r.RevokedAt == nil {
			r.RevokedAt = &at
		}
	}
	return nil
}

func (f *fakeRefreshStore) Revoke(_ context.Context, userID, hash string, at time.Time) error {
	for _, r := range f.records {
		if r.UserID == userID && r.hash == hash && r.RevokedAt == nil {
			r.RevokedAt = &at
		}
	}
	return nil
}

func (f *fakeRefreshStore) activeCount(userID string) int {
	n := 0
	for _, r := range f.records {
		if r.UserID == userID && r.RevokedAt == nil {
			n++
		}
	}
	return n
}
