package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// fakeDriverProfileStore returns one driver and records the vehicle it is given.
type fakeDriverProfileStore struct {
	driver     model.Driver
	vehicle    model.Vehicle
	getErr     error
	replaceErr error
	replaced   []model.Vehicle
}

func (f *fakeDriverProfileStore) GetProfile(context.Context, string) (model.Driver, model.Vehicle, error) {
	return f.driver, f.vehicle, f.getErr
}

func (f *fakeDriverProfileStore) ReplaceVehicle(_ context.Context, _ string, v model.Vehicle, _ time.Time) (model.Vehicle, error) {
	if f.replaceErr != nil {
		return model.Vehicle{}, f.replaceErr
	}
	f.replaced = append(f.replaced, v)
	return v, nil
}

func newDriverProfileService(store *fakeDriverProfileStore) *service.DriverProfileService {
	return service.NewDriverProfileService(store, fakeCipher{}, newTestClock().Clock())
}

func validVehicleInput() service.VehicleInput {
	return service.VehicleInput{Type: " Motorbike ", Make: "Honda", Model: "Vario", Colour: "Black", Year: 2023,
		PlateNumber: " b  77  xy ", Seats: 1}
}

func TestDriverProfile_ShowsOnlyLicenceTail(t *testing.T) {
	tests := []struct {
		licence string
		want    string
	}{
		{licence: "1234-5678-901234", want: "1234"},
		{licence: "AB9", want: "AB9"},
		{licence: "SIM-ÄÖÜß", want: "ÄÖÜß"}, // characters, not bytes
	}
	for _, tt := range tests {
		store := &fakeDriverProfileStore{driver: model.Driver{ID: "d-1", LicenceNumberEnc: "enc:" + tt.licence}}

		got, err := newDriverProfileService(store).Profile(context.Background(), "d-1")

		if err != nil || got.LicenceLast4 != tt.want || got.Driver.ID != "d-1" {
			t.Errorf("Profile(%q) = %q, %v; want %q", tt.licence, got.LicenceLast4, err, tt.want)
		}
	}
}

func TestDriverProfile_PayoutAccountLinked(t *testing.T) {
	ref := "gw-ref"
	if (service.DriverProfile{}).PayoutAccountLinked() {
		t.Error("no reference: linked")
	}
	if !(service.DriverProfile{Driver: model.Driver{PayoutAccountRef: &ref}}).PayoutAccountLinked() {
		t.Error("with reference: not linked")
	}
}

func TestDriverProfile_AccountGone(t *testing.T) {
	store := &fakeDriverProfileStore{getErr: model.ErrAccountNotFound}

	if _, err := newDriverProfileService(store).Profile(context.Background(), "d-1"); !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("err = %v, want ErrUnauthorized", err)
	}
}

func TestDriverProfile_ReplaceVehicleNormalizes(t *testing.T) {
	store := &fakeDriverProfileStore{}

	err := newDriverProfileService(store).ReplaceVehicle(context.Background(), "d-1", validVehicleInput())

	if err != nil || len(store.replaced) != 1 {
		t.Fatalf("ReplaceVehicle = %v, %d store calls", err, len(store.replaced))
	}
	v := store.replaced[0]
	if v.Type != model.VehicleTypeMotorbike || v.PlateNumber != "B 77 XY" || v.Seats != 1 {
		t.Errorf("vehicle = %+v; want motorbike, plate B 77 XY", v)
	}
}

func TestDriverProfile_ReplaceVehicleRefusals(t *testing.T) {
	twoSeatBike := validVehicleInput()
	twoSeatBike.Seats = 2
	tooOld := validVehicleInput()
	tooOld.Year = 1979
	nextNextYear := validVehicleInput()
	nextNextYear.Year = fixedNow.Year() + 2
	tests := []struct {
		name     string
		in       service.VehicleInput
		storeErr error
		want     error
	}{
		{name: "motorbike with 2 seats", in: twoSeatBike, want: model.ErrInvalidInput},
		{name: "before 1980", in: tooOld, want: model.ErrInvalidInput},
		{name: "two years ahead", in: nextNextYear, want: model.ErrInvalidInput},
		{name: "busy", in: validVehicleInput(), storeErr: model.ErrDriverBusy, want: model.ErrDriverBusy},
		{name: "plate taken", in: validVehicleInput(), storeErr: model.ErrPlateTaken, want: model.ErrPlateTaken},
		{name: "account gone", in: validVehicleInput(), storeErr: model.ErrAccountNotFound, want: model.ErrUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeDriverProfileStore{replaceErr: tt.storeErr}

			err := newDriverProfileService(store).ReplaceVehicle(context.Background(), "d-1", tt.in)

			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDriverProfile_UpdatePayoutAccountValidates(t *testing.T) {
	svc := newDriverProfileService(&fakeDriverProfileStore{})
	valid := service.PayoutAccountInput{BankCode: "BCA", AccountNumber: "1234567890", AccountHolderName: "Andi"}

	if err := svc.UpdatePayoutAccount(context.Background(), "d-1", valid); err != nil {
		t.Errorf("valid account: %v", err)
	}
	blank := valid
	blank.AccountNumber = "  "
	if err := svc.UpdatePayoutAccount(context.Background(), "d-1", blank); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("blank account number: %v, want ErrInvalidInput", err)
	}
}
