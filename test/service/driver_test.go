package service_test

import (
	"context"
	"errors"
	"testing"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const takenPlate = "B 9999 ZZ"

// fakeDriverStore is an in-memory service.DriverStore enforcing the unique plate.
type fakeDriverStore struct {
	created []model.Driver
}

func (f *fakeDriverStore) CreateWithVehicle(_ context.Context, d model.Driver, v model.Vehicle) (model.Driver, model.Vehicle, error) {
	if v.PlateNumber == takenPlate {
		return model.Driver{}, model.Vehicle{}, model.ErrPlateTaken
	}
	d.ID = "d-1"
	v.ID, v.DriverID = "v-1", d.ID
	f.created = append(f.created, d)
	return d, v, nil
}

func validDriverInput() service.RegisterDriverInput {
	return service.RegisterDriverInput{
		AccountInput: service.AccountInput{
			Email: "Andi@Example.com", Phone: "081298765432", FullName: "Andi Pratama",
			Password: "Dr1ver-pass!", ConsentVersion: "2026-11",
		},
		LicenceNumber: "1234-5678-901234",
		Vehicle: service.VehicleInput{
			Type: "car", Make: "Toyota", Model: "Avanza", Colour: "Silver", Year: 2021, PlateNumber: " b  1234 xyz ", Seats: 6,
		},
		PayoutAccount: service.PayoutAccountInput{BankCode: "BCA", AccountNumber: "1234567890", AccountHolderName: "Andi Pratama"},
	}
}

func newDriverService(store *fakeDriverStore) *service.DriverService {
	return service.NewDriverService(store, fakeHasher{}, fakeCipher{}, fakeSetupIssuer{}, newTestClock().Clock())
}

func TestRegisterDriver_StoresNormalizedDriverAndVehicle(t *testing.T) {
	store := &fakeDriverStore{}

	got, err := newDriverService(store).Register(context.Background(), validDriverInput())

	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	d := got.Driver
	if d.Email != "andi@example.com" || d.Phone != "+6281298765432" || d.PasswordHash != fakeHash+"Dr1ver-pass!" {
		t.Errorf("Driver = %+v, want normalized email/phone and hashed password", d)
	}
	if d.LicenceNumberEnc != "enc:1234-5678-901234" {
		t.Errorf("LicenceNumberEnc = %q, want the encrypted licence", d.LicenceNumberEnc)
	}
	if d.PayoutAccountRef != nil {
		t.Errorf("PayoutAccountRef = %v, want nil until the gateway is integrated", *d.PayoutAccountRef)
	}
	if got.Vehicle.PlateNumber != "B 1234 XYZ" || got.Vehicle.Type != model.VehicleTypeCar || got.Vehicle.ID != "v-1" {
		t.Errorf("Vehicle = %+v, want normalized plate and stored ID", got.Vehicle)
	}
	if got.SetupToken.Token != "setup-d-1" {
		t.Errorf("SetupToken = %q, want a setup token for the new driver", got.SetupToken.Token)
	}
}

func TestRegisterDriver_Errors(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*service.RegisterDriverInput)
		wantErr error
	}{
		{name: "motorbike with two seats", modify: func(in *service.RegisterDriverInput) {
			in.Vehicle.Type, in.Vehicle.Seats = "motorbike", 2
		}, wantErr: model.ErrInvalidInput},
		{name: "car with seven seats", modify: func(in *service.RegisterDriverInput) { in.Vehicle.Seats = 7 }, wantErr: model.ErrInvalidInput},
		{name: "zero seats", modify: func(in *service.RegisterDriverInput) { in.Vehicle.Seats = 0 }, wantErr: model.ErrInvalidInput},
		{name: "unknown vehicle type", modify: func(in *service.RegisterDriverInput) { in.Vehicle.Type = "truck" }, wantErr: model.ErrInvalidInput},
		{name: "vehicle too old", modify: func(in *service.RegisterDriverInput) { in.Vehicle.Year = 1970 }, wantErr: model.ErrInvalidInput},
		{name: "vehicle from the future", modify: func(in *service.RegisterDriverInput) { in.Vehicle.Year = 2030 }, wantErr: model.ErrInvalidInput},
		{name: "plate too long", modify: func(in *service.RegisterDriverInput) { in.Vehicle.PlateNumber = "B 1234 XYZABCDEFG" }, wantErr: model.ErrInvalidInput},
		{name: "blank licence", modify: func(in *service.RegisterDriverInput) { in.LicenceNumber = " " }, wantErr: model.ErrInvalidInput},
		{name: "blank payout account", modify: func(in *service.RegisterDriverInput) { in.PayoutAccount.AccountNumber = "" }, wantErr: model.ErrInvalidInput},
		{name: "weak password", modify: func(in *service.RegisterDriverInput) { in.Password = "password1" }, wantErr: model.ErrWeakPassword},
		{name: "plate taken", modify: func(in *service.RegisterDriverInput) { in.Vehicle.PlateNumber = "b 9999 zz" }, wantErr: model.ErrPlateTaken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validDriverInput()
			tt.modify(&in)

			_, err := newDriverService(&fakeDriverStore{}).Register(context.Background(), in)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Register() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestRegisterDriver_MotorbikeWithOneSeatIsValid(t *testing.T) {
	in := validDriverInput()
	in.Vehicle.Type, in.Vehicle.Seats = "motorbike", 1

	if _, err := newDriverService(&fakeDriverStore{}).Register(context.Background(), in); err != nil {
		t.Errorf("Register(motorbike, 1 seat) error = %v, want nil", err)
	}
}
