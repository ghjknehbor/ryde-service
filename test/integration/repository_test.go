//go:build integration

// Integration tests for the SQL in internal/repository, against a real PostgreSQL with migration 0001.
// They are excluded from the default build so `go test ./...` needs no Docker. Run them with:
//
//	docker compose up -d
//	$env:TEST_DATABASE_URL = "postgres://postgres:postgres@localhost:5432/ryde?sslmode=disable"
//	go test -tags integration -count=1 ./test/integration/
//
// Every test creates its own accounts with unique email, phone and plate, so tests are independent
// and can run against a database that already holds data.
package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
)

const (
	envTestDatabaseURL = "TEST_DATABASE_URL"
	maxAttempts        = 5
	backupCodes        = 8
)

var uniqueCounter atomic.Int64

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv(envTestDatabaseURL)
	if url == "" {
		t.Fatalf("%s is not set; integration tests need a database (see the file comment)", envTestDatabaseURL)
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// unique returns a value no other test run uses: nanoseconds plus a counter.
func unique() int64 {
	return time.Now().UnixNano()%1e9*100 + uniqueCounter.Add(1)%100
}

func newPassenger(t *testing.T, pool *pgxpool.Pool) model.Passenger {
	t.Helper()
	n := unique()
	p, err := repository.NewPassengerRepository(pool).Create(context.Background(), model.Passenger{
		Email: fmt.Sprintf("it-%d@example.com", n), Phone: fmt.Sprintf("+628%011d", n), FullName: "IT Passenger",
		PasswordHash: "hash", ConsentVersion: "test", ConsentAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("create passenger: %v", err)
	}
	return p
}

func newDriver(n int64, email, plate string, vehicleType model.VehicleType, seats int) (model.Driver, model.Vehicle) {
	return model.Driver{
			Email: email, Phone: fmt.Sprintf("+628%011d", n), FullName: "IT Driver", PasswordHash: "hash",
			LicenceNumberEnc: "enc", ConsentVersion: "test", ConsentAt: time.Now(),
		}, model.Vehicle{
			Type: vehicleType, Make: "Toyota", Model: "Avanza", Colour: "Silver", Year: 2021, PlateNumber: plate, Seats: seats,
		}
}

func TestAccountRepository_Find(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	accounts := repository.NewAccountRepository(pool, model.RolePassenger)

	byEmail, err := accounts.FindByEmail(ctx, p.Email)
	if err != nil || byEmail.ID != p.ID || byEmail.Role != model.RolePassenger || byEmail.TOTPEnabled() {
		t.Errorf("FindByEmail = %+v, %v; want the new passenger without TOTP", byEmail, err)
	}
	if byPhone, err := accounts.FindByPhone(ctx, p.Phone); err != nil || byPhone.ID != p.ID {
		t.Errorf("FindByPhone = %+v, %v", byPhone, err)
	}
	if _, err := accounts.GetByID(ctx, "not-a-uuid"); !errors.Is(err, model.ErrAccountNotFound) {
		t.Errorf("GetByID(not-a-uuid) error = %v, want ErrAccountNotFound", err)
	}
	drivers := repository.NewAccountRepository(pool, model.RoleDriver)
	if _, err := drivers.FindByEmail(ctx, p.Email); !errors.Is(err, model.ErrAccountNotFound) {
		t.Errorf("driver repository found a passenger: error = %v", err)
	}
}

func TestAccountRepository_LoginAttemptsLockAndRelease(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	accounts := repository.NewAccountRepository(pool, model.RolePassenger)
	now := time.Now().UTC().Truncate(time.Microsecond)
	lockUntil := now.Add(15 * time.Minute)

	for attempt := 1; attempt < maxAttempts; attempt++ {
		reserved, locks, err := accounts.ReserveLoginAttempt(ctx, p.ID, maxAttempts, lockUntil, now)
		if err != nil || !reserved || locks {
			t.Fatalf("attempt %d = %v, %v, %v; want reserved without lock", attempt, reserved, locks, err)
		}
	}
	reserved, locks, err := accounts.ReserveLoginAttempt(ctx, p.ID, maxAttempts, lockUntil, now)
	if err != nil || !reserved || !locks {
		t.Fatalf("attempt %d = %v, %v, %v; want reserved and locking", maxAttempts, reserved, locks, err)
	}
	if reserved, _, _ := accounts.ReserveLoginAttempt(ctx, p.ID, maxAttempts, lockUntil, now); reserved {
		t.Fatal("attempt while locked was reserved")
	}
	if reserved, _, _ := accounts.ReserveLoginAttempt(ctx, p.ID, maxAttempts, lockUntil.Add(time.Hour), lockUntil.Add(time.Second)); !reserved {
		t.Error("attempt after the lock ended was refused")
	}

	if err := accounts.ReleaseLoginAttempt(ctx, p.ID, maxAttempts, true); err != nil {
		t.Fatalf("ReleaseLoginAttempt: %v", err)
	}
	got, _ := accounts.GetByID(ctx, p.ID)
	if got.LockedUntil != nil || got.FailedLoginCount != maxAttempts-1 {
		t.Errorf("after release = locked %v, failures %d; want unlocked, %d", got.LockedUntil, got.FailedLoginCount, maxAttempts-1)
	}
	if err := accounts.RecordLoginSuccess(ctx, p.ID, now); err != nil {
		t.Fatalf("RecordLoginSuccess: %v", err)
	}
	if got, _ := accounts.GetByID(ctx, p.ID); got.FailedLoginCount != 0 {
		t.Errorf("after success failures = %d, want 0", got.FailedLoginCount)
	}
}

// TestAccountRepository_ParallelReservationsStopAtTheLimit proves the single-UPDATE reservation is
// atomic in PostgreSQL: of many concurrent attempts, exactly maxAttempts are reserved.
func TestAccountRepository_ParallelReservationsStopAtTheLimit(t *testing.T) {
	const parallelAttempts = 40
	pool := newPool(t)
	p := newPassenger(t, pool)
	accounts := repository.NewAccountRepository(pool, model.RolePassenger)
	now := time.Now().UTC()

	var reserved, locking atomic.Int32
	var wg sync.WaitGroup
	for range parallelAttempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, locks, err := accounts.ReserveLoginAttempt(context.Background(), p.ID, maxAttempts, now.Add(15*time.Minute), now)
			if err != nil {
				t.Errorf("ReserveLoginAttempt: %v", err)
			}
			if ok {
				reserved.Add(1)
			}
			if locks {
				locking.Add(1)
			}
		}()
	}
	wg.Wait()

	if reserved.Load() != maxAttempts || locking.Load() != 1 {
		t.Errorf("reserved %d, locking %d; want %d reserved and exactly 1 locking", reserved.Load(), locking.Load(), maxAttempts)
	}
}

func TestAccountRepository_TOTPSetupAndBackupCodes(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	accounts := repository.NewAccountRepository(pool, model.RolePassenger)

	if err := accounts.StartTOTPSetup(ctx, p.ID, "enc-secret"); err != nil {
		t.Fatalf("StartTOTPSetup: %v", err)
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if reserved, n, err := accounts.ReserveTOTPSetupAttempt(ctx, p.ID, maxAttempts); err != nil || !reserved || n != attempt {
			t.Fatalf("setup attempt %d = %v, %d, %v", attempt, reserved, n, err)
		}
	}
	if reserved, _, _ := accounts.ReserveTOTPSetupAttempt(ctx, p.ID, maxAttempts); reserved {
		t.Fatal("setup attempt over the limit was reserved")
	}
	if err := accounts.StartTOTPSetup(ctx, p.ID, "enc-secret-2"); err != nil {
		t.Fatalf("StartTOTPSetup again: %v", err)
	}
	if reserved, n, _ := accounts.ReserveTOTPSetupAttempt(ctx, p.ID, maxAttempts); !reserved || n != 1 {
		t.Fatalf("restarting setup did not reset attempts: %v, %d", reserved, n)
	}

	hashes := make([]string, backupCodes)
	for i := range hashes {
		hashes[i] = fmt.Sprintf("hash-%d", i)
	}
	if err := accounts.EnableTOTP(ctx, p.ID, 100, hashes, time.Now()); err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	if err := accounts.EnableTOTP(ctx, p.ID, 100, hashes, time.Now()); !errors.Is(err, model.ErrTOTPAlreadyEnabled) {
		t.Errorf("EnableTOTP twice error = %v, want ErrTOTPAlreadyEnabled", err)
	}
	if err := accounts.StartTOTPSetup(ctx, p.ID, "enc-3"); !errors.Is(err, model.ErrTOTPAlreadyEnabled) {
		t.Errorf("StartTOTPSetup after enable error = %v, want ErrTOTPAlreadyEnabled", err)
	}
	got, _ := accounts.GetByID(ctx, p.ID)
	if !got.TOTPEnabled() || got.TOTPSecretEnc == nil || *got.TOTPSecretEnc != "enc-secret-2" ||
		got.TOTPLastUsedStep == nil || *got.TOTPLastUsedStep != 100 || got.TOTPFailedAttempts != 0 {
		t.Errorf("after EnableTOTP = %+v", got)
	}

	codes, err := accounts.ListUnusedBackupCodes(ctx, p.ID)
	if err != nil || len(codes) != backupCodes {
		t.Fatalf("ListUnusedBackupCodes = %d codes, %v; want %d", len(codes), err, backupCodes)
	}
	if used, err := accounts.UseBackupCode(ctx, codes[0].ID, time.Now()); err != nil || !used {
		t.Errorf("UseBackupCode first = %v, %v", used, err)
	}
	if used, _ := accounts.UseBackupCode(ctx, codes[0].ID, time.Now()); used {
		t.Error("UseBackupCode second time = true, want false")
	}
	if codes, _ := accounts.ListUnusedBackupCodes(ctx, p.ID); len(codes) != backupCodes-1 {
		t.Errorf("unused codes = %d, want %d", len(codes), backupCodes-1)
	}
}

func TestAccountRepository_ClaimTOTPStep(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	accounts := repository.NewAccountRepository(pool, model.RolePassenger)

	for _, tt := range []struct {
		step int64
		want bool
	}{{step: 100, want: true}, {step: 100, want: false}, {step: 99, want: false}, {step: 101, want: true}} {
		if got, err := accounts.ClaimTOTPStep(ctx, p.ID, tt.step); err != nil || got != tt.want {
			t.Errorf("ClaimTOTPStep(%d) = %v, %v; want %v", tt.step, got, err, tt.want)
		}
	}
}

func TestRefreshTokenRepository_RotateAndRevoke(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	tokens := repository.NewRefreshTokenRepository(pool, model.RolePassenger)
	expires := time.Now().Add(time.Hour)
	first, second := fmt.Sprint("h1-", unique()), fmt.Sprint("h2-", unique())

	if err := tokens.Create(ctx, p.ID, first, expires); err != nil {
		t.Fatalf("Create: %v", err)
	}
	stored, err := tokens.FindByHash(ctx, first)
	if err != nil || stored.UserID != p.ID || stored.RevokedAt != nil {
		t.Fatalf("FindByHash = %+v, %v", stored, err)
	}
	if _, err := repository.NewRefreshTokenRepository(pool, model.RoleDriver).FindByHash(ctx, first); !errors.Is(err, model.ErrTokenRevoked) {
		t.Errorf("driver repository found a passenger token: %v", err)
	}
	if err := tokens.Rotate(ctx, stored.ID, p.ID, second, expires, time.Now()); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if err := tokens.Rotate(ctx, stored.ID, p.ID, fmt.Sprint("h3-", unique()), expires, time.Now()); !errors.Is(err, model.ErrTokenRevoked) {
		t.Errorf("Rotate of a revoked token error = %v, want ErrTokenRevoked", err)
	}
	if old, _ := tokens.FindByHash(ctx, first); old.RevokedAt == nil {
		t.Error("rotated token not revoked")
	}

	if err := tokens.RevokeAll(ctx, p.ID, time.Now()); err != nil {
		t.Fatalf("RevokeAll: %v", err)
	}
	if newest, _ := tokens.FindByHash(ctx, second); newest.RevokedAt == nil {
		t.Error("RevokeAll left the newest token active")
	}
}

func TestDriverRepository_CreateWithVehicle(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	drivers := repository.NewDriverRepository(pool)
	passenger := newPassenger(t, pool)
	n := unique()
	plate := fmt.Sprintf("IT %d", n%1e8)

	// The same email as a passenger is allowed: driver accounts are separate.
	firstDriver, firstVehicle := newDriver(n, passenger.Email, plate, model.VehicleTypeCar, 4)
	d, v, err := drivers.CreateWithVehicle(ctx, firstDriver, firstVehicle)
	if err != nil || d.ID == "" || v.ID == "" || v.DriverID != d.ID {
		t.Fatalf("CreateWithVehicle = %+v, %+v, %v", d, v, err)
	}

	tests := []struct {
		name    string
		driver  model.Driver
		vehicle model.Vehicle
		wantErr error
	}{}
	add := func(name string, mutate func(*model.Driver, *model.Vehicle), wantErr error) {
		m := unique()
		dr, ve := newDriver(m, fmt.Sprintf("it-d-%d@example.com", m), fmt.Sprintf("IT %d", m%1e8), model.VehicleTypeCar, 4)
		mutate(&dr, &ve)
		tests = append(tests, struct {
			name    string
			driver  model.Driver
			vehicle model.Vehicle
			wantErr error
		}{name, dr, ve, wantErr})
	}
	add("email taken", func(dr *model.Driver, _ *model.Vehicle) { dr.Email = d.Email }, model.ErrEmailTaken)
	add("phone taken", func(dr *model.Driver, _ *model.Vehicle) { dr.Phone = d.Phone }, model.ErrPhoneTaken)
	add("plate taken", func(_ *model.Driver, ve *model.Vehicle) { ve.PlateNumber = plate }, model.ErrPlateTaken)
	add("motorbike with two seats", func(_ *model.Driver, ve *model.Vehicle) {
		ve.Type, ve.Seats = model.VehicleTypeMotorbike, 2
	}, model.ErrInvalidInput)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := drivers.CreateWithVehicle(ctx, tt.driver, tt.vehicle)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("CreateWithVehicle error = %v, want %v", err, tt.wantErr)
			}
		})
	}
	// A failed vehicle insert must roll back the driver row too.
	if _, err := repository.NewAccountRepository(pool, model.RoleDriver).FindByEmail(ctx, tests[2].driver.Email); !errors.Is(err, model.ErrAccountNotFound) {
		t.Errorf("driver of the failed plate insert was kept: %v", err)
	}
}
