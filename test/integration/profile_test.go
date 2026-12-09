//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/security"
)

// createDriver stores an offline driver with a car and returns both.
func createDriver(t *testing.T, pool *pgxpool.Pool) (model.Driver, model.Vehicle) {
	t.Helper()
	n := unique()
	d, v := newDriver(n, fmt.Sprintf("it-prof-%d@example.com", n), fmt.Sprintf("IT %d", n), model.VehicleTypeCar, 4)
	created, vehicle, err := repository.NewDriverRepository(pool).CreateWithVehicle(context.Background(), d, v)
	if err != nil {
		t.Fatalf("create driver: %v", err)
	}
	return created, vehicle
}

func ptr(s string) *string { return &s }

// newRefreshToken stores an active refresh token for the account and returns its hash.
func newRefreshToken(t *testing.T, pool *pgxpool.Pool, role model.Role, userID string) string {
	t.Helper()
	hash := security.SHA256Hex(fmt.Sprintf("rt-%d", unique()))
	if err := repository.NewRefreshTokenRepository(pool, role).Create(context.Background(), userID, hash, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create refresh token: %v", err)
	}
	return hash
}

func tokenRevoked(t *testing.T, pool *pgxpool.Pool, role model.Role, hash string) bool {
	t.Helper()
	token, err := repository.NewRefreshTokenRepository(pool, role).FindByHash(context.Background(), hash)
	if err != nil {
		t.Fatalf("FindByHash: %v", err)
	}
	return token.RevokedAt != nil
}

func TestProfileRepository_UpdatePassengerKeepsUnsentFields(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	n := unique()
	newPhone := fmt.Sprintf("+628%011d", n)

	err := repository.NewProfileRepository(pool, model.RolePassenger).UpdateAccount(ctx, p.ID,
		model.AccountChanges{FullName: ptr("Rina Wijaya"), Phone: &newPhone}, time.Now())

	if err != nil {
		t.Fatalf("UpdateAccount: %v", err)
	}
	got, err := repository.NewPassengerRepository(pool).GetByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.FullName != "Rina Wijaya" || got.Phone != newPhone || got.Email != p.Email || got.PasswordHash != p.PasswordHash {
		t.Errorf("passenger = %+v; want new name and phone, same email and password", got)
	}
	if got.ProfilePhotoURL != nil || got.RatingAvg != nil || got.RatingCount != 0 {
		t.Errorf("photo %v, rating %v/%d; want none", got.ProfilePhotoURL, got.RatingAvg, got.RatingCount)
	}
}

func TestProfileRepository_TakenEmailOrPhone(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	other := newPassenger(t, pool)
	profiles := repository.NewProfileRepository(pool, model.RolePassenger)

	if err := profiles.UpdateAccount(ctx, p.ID, model.AccountChanges{Email: &other.Email}, time.Now()); !errors.Is(err, model.ErrEmailTaken) {
		t.Errorf("email of another passenger: %v, want ErrEmailTaken", err)
	}
	if err := profiles.UpdateAccount(ctx, p.ID, model.AccountChanges{Phone: &other.Phone}, time.Now()); !errors.Is(err, model.ErrPhoneTaken) {
		t.Errorf("phone of another passenger: %v, want ErrPhoneTaken", err)
	}

	// Passenger and driver are separate accounts: a driver may use a passenger's email.
	d, _ := createDriver(t, pool)
	if err := repository.NewProfileRepository(pool, model.RoleDriver).UpdateAccount(ctx, d.ID,
		model.AccountChanges{Email: &other.Email}, time.Now()); err != nil {
		t.Errorf("driver taking a passenger's email: %v, want nil", err)
	}
}

func TestProfileRepository_PasswordChangeRevokesRefreshTokens(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	profiles := repository.NewProfileRepository(pool, model.RolePassenger)
	first := newRefreshToken(t, pool, model.RolePassenger, p.ID)

	if err := profiles.UpdateAccount(ctx, p.ID, model.AccountChanges{FullName: ptr("No Password")}, time.Now()); err != nil {
		t.Fatalf("UpdateAccount name: %v", err)
	}
	if tokenRevoked(t, pool, model.RolePassenger, first) {
		t.Fatal("a name change revoked the refresh token")
	}

	second := newRefreshToken(t, pool, model.RolePassenger, p.ID)
	if err := profiles.UpdateAccount(ctx, p.ID, model.AccountChanges{PasswordHash: ptr("new-hash")}, time.Now()); err != nil {
		t.Fatalf("UpdateAccount password: %v", err)
	}
	if !tokenRevoked(t, pool, model.RolePassenger, first) || !tokenRevoked(t, pool, model.RolePassenger, second) {
		t.Error("a password change left a refresh token active")
	}
	if got, _ := repository.NewPassengerRepository(pool).GetByID(ctx, p.ID); got.PasswordHash != "new-hash" {
		t.Errorf("password hash = %q, want new-hash", got.PasswordHash)
	}
}

// TestProfileRepository_FailedPasswordChangeKeepsTokens: the revoke runs in the transaction of the
// update, so a refused change (taken email) leaves the sessions alone.
func TestProfileRepository_FailedPasswordChangeKeepsTokens(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	p := newPassenger(t, pool)
	other := newPassenger(t, pool)
	token := newRefreshToken(t, pool, model.RolePassenger, p.ID)

	err := repository.NewProfileRepository(pool, model.RolePassenger).UpdateAccount(ctx, p.ID,
		model.AccountChanges{Email: &other.Email, PasswordHash: ptr("new-hash")}, time.Now())

	if !errors.Is(err, model.ErrEmailTaken) {
		t.Fatalf("err = %v, want ErrEmailTaken", err)
	}
	if tokenRevoked(t, pool, model.RolePassenger, token) {
		t.Error("refresh token revoked although the change was refused")
	}
}

func TestProfileRepository_UnknownAccount(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	profiles := repository.NewProfileRepository(pool, model.RolePassenger)
	d, _ := createDriver(t, pool)

	for _, id := range []string{"00000000-0000-4000-8000-000000000000", "not-a-uuid", d.ID} {
		if err := profiles.UpdateAccount(ctx, id, model.AccountChanges{FullName: ptr("x")}, time.Now()); !errors.Is(err, model.ErrAccountNotFound) {
			t.Errorf("UpdateAccount(%s) = %v, want ErrAccountNotFound", id, err)
		}
		if _, err := profiles.SetPhoto(ctx, id, ptr("x"), time.Now()); !errors.Is(err, model.ErrAccountNotFound) {
			t.Errorf("SetPhoto(%s) = %v, want ErrAccountNotFound", id, err)
		}
	}
}

func TestProfileRepository_DriverLicence(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	d, _ := createDriver(t, pool)

	if err := repository.NewProfileRepository(pool, model.RoleDriver).UpdateAccount(ctx, d.ID,
		model.AccountChanges{LicenceNumberEnc: ptr("new-cipher")}, time.Now()); err != nil {
		t.Fatalf("UpdateAccount licence: %v", err)
	}
	got, _, err := repository.NewDriverRepository(pool).GetProfile(ctx, d.ID)
	if err != nil || got.LicenceNumberEnc != "new-cipher" || got.FullName != d.FullName {
		t.Errorf("GetProfile = %+v, %v; want licence new-cipher, same name", got, err)
	}

	p := newPassenger(t, pool)
	if err := repository.NewProfileRepository(pool, model.RolePassenger).UpdateAccount(ctx, p.ID,
		model.AccountChanges{LicenceNumberEnc: ptr("x")}, time.Now()); err == nil {
		t.Error("licence on a passenger account accepted")
	}
}

func TestProfileRepository_SetPhotoReturnsReplacedLink(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	d, _ := createDriver(t, pool)
	profiles := repository.NewProfileRepository(pool, model.RoleDriver)

	previous, err := profiles.SetPhoto(ctx, d.ID, ptr("https://x/a.jpg"), time.Now())
	if err != nil || previous != nil {
		t.Fatalf("first SetPhoto = %v, %v; want nil, nil", previous, err)
	}
	previous, err = profiles.SetPhoto(ctx, d.ID, ptr("https://x/b.jpg"), time.Now())
	if err != nil || previous == nil || *previous != "https://x/a.jpg" {
		t.Fatalf("second SetPhoto = %v, %v; want a.jpg", previous, err)
	}
	previous, err = profiles.SetPhoto(ctx, d.ID, nil, time.Now())
	if err != nil || previous == nil || *previous != "https://x/b.jpg" {
		t.Fatalf("removing SetPhoto = %v, %v; want b.jpg", previous, err)
	}
	got, _, _ := repository.NewDriverRepository(pool).GetProfile(ctx, d.ID)
	if got.ProfilePhotoURL != nil {
		t.Errorf("photo = %v after remove, want nil", *got.ProfilePhotoURL)
	}
}

func TestDriverRepository_GetProfile(t *testing.T) {
	pool := newPool(t)
	d, v := createDriver(t, pool)

	got, vehicle, err := repository.NewDriverRepository(pool).GetProfile(context.Background(), d.ID)

	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if got.Email != d.Email || got.Status != model.DriverStatusActive || got.Availability != model.DriverAvailabilityOffline ||
		got.LicenceNumberEnc != d.LicenceNumberEnc || got.PayoutAccountRef != nil || got.PasswordHash != "" {
		t.Errorf("driver = %+v", got)
	}
	if vehicle != v {
		t.Errorf("vehicle = %+v, want %+v", vehicle, v)
	}
	if _, _, err := repository.NewDriverRepository(pool).GetProfile(context.Background(), newPassenger(t, pool).ID); !errors.Is(err, model.ErrAccountNotFound) {
		t.Errorf("a passenger ID: %v, want ErrAccountNotFound", err)
	}
}

func TestDriverRepository_ReplaceVehicle(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	drivers := repository.NewDriverRepository(pool)
	d, old := createDriver(t, pool)
	n := unique()
	bike := model.Vehicle{Type: model.VehicleTypeMotorbike, Make: "Honda", Model: "Vario", Colour: "Black",
		Year: 2023, PlateNumber: fmt.Sprintf("BK %d", n), Seats: 1}

	got, err := drivers.ReplaceVehicle(ctx, d.ID, bike, time.Now())

	if err != nil {
		t.Fatalf("ReplaceVehicle: %v", err)
	}
	bike.ID, bike.DriverID = old.ID, d.ID // same row, replaced in place
	if got != bike {
		t.Errorf("vehicle = %+v, want %+v", got, bike)
	}
	if _, stored, _ := drivers.GetProfile(ctx, d.ID); stored != bike {
		t.Errorf("stored vehicle = %+v, want %+v", stored, bike)
	}
}

func TestDriverRepository_ReplaceVehicleRefusals(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	drivers := repository.NewDriverRepository(pool)
	d, own := createDriver(t, pool)
	_, other := createDriver(t, pool)
	car := own
	car.Colour = "Red"

	taken := car
	taken.PlateNumber = other.PlateNumber
	if _, err := drivers.ReplaceVehicle(ctx, d.ID, taken, time.Now()); !errors.Is(err, model.ErrPlateTaken) {
		t.Errorf("plate of another driver: %v, want ErrPlateTaken", err)
	}
	twoSeatBike := car
	twoSeatBike.Type, twoSeatBike.Seats = model.VehicleTypeMotorbike, 2
	if _, err := drivers.ReplaceVehicle(ctx, d.ID, twoSeatBike, time.Now()); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("motorbike with 2 seats: %v, want ErrInvalidInput (CHECK)", err)
	}
	if _, err := drivers.ReplaceVehicle(ctx, "not-a-uuid", car, time.Now()); !errors.Is(err, model.ErrAccountNotFound) {
		t.Errorf("unknown driver: %v, want ErrAccountNotFound", err)
	}

	for _, busy := range []model.DriverAvailability{model.DriverAvailabilityOffered,
		model.DriverAvailabilityAwaitingPayment, model.DriverAvailabilityOnBooking} {
		setAvailability(t, pool, d.ID, busy)
		if _, err := drivers.ReplaceVehicle(ctx, d.ID, car, time.Now()); !errors.Is(err, model.ErrDriverBusy) {
			t.Errorf("%s: %v, want ErrDriverBusy", busy, err)
		}
	}
	if _, stored, _ := drivers.GetProfile(ctx, d.ID); stored != own {
		t.Errorf("vehicle changed by a refused replace: %+v, want %+v", stored, own)
	}

	setAvailability(t, pool, d.ID, model.DriverAvailabilityAvailable)
	if _, err := drivers.ReplaceVehicle(ctx, d.ID, car, time.Now()); err != nil {
		t.Errorf("available (online, idle) driver: %v, want nil", err)
	}
}

func setAvailability(t *testing.T, pool *pgxpool.Pool, driverID string, a model.DriverAvailability) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE drivers SET availability = $2 WHERE id = $1`, driverID, string(a)); err != nil {
		t.Fatalf("set availability %s: %v", a, err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `UPDATE drivers SET availability = 'offline' WHERE id = $1`, driverID); err != nil {
			t.Errorf("take driver offline: %v", err)
		}
	})
}
