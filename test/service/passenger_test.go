package service_test

import (
	"context"
	"errors"
	"testing"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	existingEmail = "taken@example.com"
	existingPhone = "+628111111111"
)

// fakeStore is an in-memory service.PassengerStore so the service
// can be tested without a database (like a Mockito mock, but hand-written).
type fakeStore struct {
	passengers []model.Passenger
}

func (f *fakeStore) Create(_ context.Context, p model.Passenger) (model.Passenger, error) {
	for _, existing := range f.passengers {
		if existing.Email == p.Email {
			return model.Passenger{}, model.ErrEmailTaken
		}
		if existing.Phone == p.Phone {
			return model.Passenger{}, model.ErrPhoneTaken
		}
	}
	p.ID = "p-" + p.Phone
	f.passengers = append(f.passengers, p)
	return p, nil
}

func (f *fakeStore) GetByID(_ context.Context, id string) (model.Passenger, error) {
	for _, p := range f.passengers {
		if p.ID == id {
			return p, nil
		}
	}
	return model.Passenger{}, model.ErrPassengerNotFound
}

func newStoreWithExisting() *fakeStore {
	return &fakeStore{passengers: []model.Passenger{{ID: "existing", Email: existingEmail, Phone: existingPhone}}}
}

func validInput() service.RegisterPassengerInput {
	return service.RegisterPassengerInput{AccountInput: service.AccountInput{
		Email:          "  Budi@Example.com ",
		Phone:          "0812-3456-789",
		FullName:       "  Budi Santoso ",
		Password:       "s3cret-pass",
		ConsentVersion: "2026-12",
	}}
}

func TestRegister_NormalizesAndHashes(t *testing.T) {
	store := &fakeStore{}
	svc := service.NewPassengerService(store, fakeHasher{}, fakeSetupIssuer{}, newTestClock().Clock())

	registered, err := svc.Register(context.Background(), validInput())

	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	got := registered.Passenger
	if got.Email != "budi@example.com" || got.Phone != "+628123456789" || got.FullName != "Budi Santoso" {
		t.Errorf("Register() = %+v, want normalized email, phone and name", got)
	}
	if got.PasswordHash != fakeHash+"s3cret-pass" {
		t.Errorf("PasswordHash = %q, want the hasher output", got.PasswordHash)
	}
	if !got.ConsentAt.Equal(fixedNow) {
		t.Errorf("ConsentAt = %v, want the registration time %v", got.ConsentAt, fixedNow)
	}
	if registered.SetupToken.Token != "setup-"+got.ID || registered.SetupToken.ExpiresIn != service.SetupTokenTTL {
		t.Errorf("SetupToken = %+v, want a setup token for the new passenger", registered.SetupToken)
	}
}

func TestRegister_Errors(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*service.RegisterPassengerInput)
		wantErr error
	}{
		{name: "blank email", modify: func(in *service.RegisterPassengerInput) { in.Email = " " }, wantErr: model.ErrInvalidInput},
		{name: "blank full name", modify: func(in *service.RegisterPassengerInput) { in.FullName = "" }, wantErr: model.ErrInvalidInput},
		{name: "blank consent", modify: func(in *service.RegisterPassengerInput) { in.ConsentVersion = "" }, wantErr: model.ErrInvalidInput},
		{name: "short password", modify: func(in *service.RegisterPassengerInput) { in.Password = "short" }, wantErr: model.ErrWeakPassword},
		{name: "common password", modify: func(in *service.RegisterPassengerInput) { in.Password = "Password1" }, wantErr: model.ErrWeakPassword},
		{name: "foreign phone", modify: func(in *service.RegisterPassengerInput) { in.Phone = "+4915112345678" }, wantErr: model.ErrInvalidInput},
		{name: "email taken", modify: func(in *service.RegisterPassengerInput) { in.Email = existingEmail }, wantErr: model.ErrEmailTaken},
		{name: "phone taken", modify: func(in *service.RegisterPassengerInput) { in.Phone = existingPhone }, wantErr: model.ErrPhoneTaken},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := service.NewPassengerService(newStoreWithExisting(), fakeHasher{}, fakeSetupIssuer{}, nil)
			in := validInput()
			tt.modify(&in)

			_, err := svc.Register(context.Background(), in)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Register() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestRegister_HasherFailureIsReturned(t *testing.T) {
	hashErr := errors.New("no entropy")
	svc := service.NewPassengerService(&fakeStore{}, fakeHasher{err: hashErr}, fakeSetupIssuer{}, nil)

	_, err := svc.Register(context.Background(), validInput())

	if !errors.Is(err, hashErr) {
		t.Errorf("Register() error = %v, want %v", err, hashErr)
	}
}

func TestGet(t *testing.T) {
	svc := service.NewPassengerService(newStoreWithExisting(), fakeHasher{}, fakeSetupIssuer{}, nil)

	got, err := svc.Get(context.Background(), "existing")
	if err != nil || got.ID != "existing" {
		t.Errorf("Get(existing) = %+v, %v; want the stored passenger", got, err)
	}

	if _, err := svc.Get(context.Background(), "missing"); !errors.Is(err, model.ErrPassengerNotFound) {
		t.Errorf("Get(missing) error = %v, want %v", err, model.ErrPassengerNotFound)
	}
}

func TestNormalizePhone(t *testing.T) {
	tests := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{raw: "+628123456789", want: "+628123456789"},
		{raw: "628123456789", want: "+628123456789"},
		{raw: "08123456789", want: "+628123456789"},
		{raw: " 0812 3456-789 ", want: "+628123456789"},
		{raw: "(021) 555.1234", want: "+62215551234"},
		{raw: "0812", wantErr: true},
		{raw: "+4915112345678", wantErr: true},
		{raw: "phone", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, err := service.NormalizePhone(tt.raw)

			if tt.wantErr {
				if !errors.Is(err, model.ErrInvalidInput) {
					t.Errorf("NormalizePhone(%q) error = %v, want ErrInvalidInput", tt.raw, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("NormalizePhone(%q) = %q, %v; want %q", tt.raw, got, err, tt.want)
			}
		})
	}
}
