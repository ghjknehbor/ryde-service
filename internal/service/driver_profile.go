package service

import (
	"context"
	"fmt"
	"time"

	"ryde-service/internal/model"
)

// licenceTailLength is how much of the licence number the profile shows (README A5).
const licenceTailLength = 4

// DriverProfileStore is what DriverProfileService needs from the data layer;
// repository.DriverRepository satisfies it.
type DriverProfileStore interface {
	GetProfile(ctx context.Context, id string) (model.Driver, model.Vehicle, error)
	ReplaceVehicle(ctx context.Context, driverID string, v model.Vehicle, at time.Time) (model.Vehicle, error)
}

// DriverProfile is what the driver sees on "My profile".
type DriverProfile struct {
	Driver       model.Driver
	Vehicle      model.Vehicle
	LicenceLast4 string // the full licence number never leaves the server after registration
}

// PayoutAccountLinked reports whether the payment gateway holds a payout account for the driver.
func (p DriverProfile) PayoutAccountLinked() bool {
	return p.Driver.PayoutAccountRef != nil
}

// DriverProfileService reads the driver's profile and changes the driver-only parts: vehicle and
// payout account. Account fields and the photo go through ProfileService.
type DriverProfileService struct {
	store  DriverProfileStore
	cipher FieldEncrypter
	now    Clock
}

// NewDriverProfileService returns a DriverProfileService.
func NewDriverProfileService(store DriverProfileStore, cipher FieldEncrypter, now Clock) *DriverProfileService {
	return &DriverProfileService{store: store, cipher: cipher, now: clockOrDefault(now)}
}

// Profile returns the driver's profile with the vehicle and the last characters of the licence
// number. Errors: model.ErrUnauthorized when the account is gone.
func (s *DriverProfileService) Profile(ctx context.Context, driverID string) (DriverProfile, error) {
	driver, vehicle, err := s.store.GetProfile(ctx, driverID)
	if err != nil {
		return DriverProfile{}, accountGone(err)
	}
	licence, err := s.cipher.Decrypt(driver.LicenceNumberEnc)
	if err != nil {
		return DriverProfile{}, fmt.Errorf("service: decrypt licence number: %w", err)
	}
	return DriverProfile{Driver: driver, Vehicle: vehicle, LicenceLast4: lastRunes(licence, licenceTailLength)}, nil
}

// ReplaceVehicle validates the vehicle with the rules of registration and replaces the driver's
// vehicle with it (README A4).
// Errors: model.ErrInvalidInput, model.ErrPlateTaken, model.ErrDriverBusy while the driver is
// offered a booking or on one, model.ErrUnauthorized when the account is gone.
func (s *DriverProfileService) ReplaceVehicle(ctx context.Context, driverID string, in VehicleInput) error {
	now := s.now()
	vehicle, err := validateVehicle(in, now.Year())
	if err != nil {
		return err
	}
	_, err = s.store.ReplaceVehicle(ctx, driverID, vehicle, now)
	return accountGone(err)
}

// UpdatePayoutAccount validates new bank details with the rules of registration.
// PLACEHOLDER: like at registration the details are not kept, because the payment gateway that
// turns them into payout_account_ref is not integrated (README gap G-2, assumption A6).
func (s *DriverProfileService) UpdatePayoutAccount(_ context.Context, _ string, in PayoutAccountInput) error {
	return validatePayoutAccount(in)
}

// lastRunes returns the last n characters of s, or all of s when it is shorter.
func lastRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[len(runes)-n:])
}
