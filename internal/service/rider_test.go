package service_test

import (
	"context"
	"errors"
	"testing"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const existingPhone = "+628111111111"

// fakeStore is an in-memory service.RiderStore, keyed by phone, so the service
// can be tested without a database (like a Mockito mock, but hand-written).
type fakeStore struct {
	byPhone map[string]model.Rider
	created []model.Rider
}

func newFakeStore() *fakeStore {
	return &fakeStore{byPhone: map[string]model.Rider{}}
}

func (f *fakeStore) Create(_ context.Context, r model.Rider) (model.Rider, error) {
	if _, exists := f.byPhone[r.Phone]; exists {
		return model.Rider{}, model.ErrPhoneTaken
	}
	r.ID = "rider-" + r.Phone
	f.byPhone[r.Phone] = r
	f.created = append(f.created, r)
	return r, nil
}

func (f *fakeStore) GetByID(_ context.Context, id string) (model.Rider, error) {
	for _, r := range f.byPhone {
		if r.ID == id {
			return r, nil
		}
	}
	return model.Rider{}, model.ErrRiderNotFound
}

func TestRegister_TrimsInputAndStoresRider(t *testing.T) {
	// Arrange
	store := newFakeStore()
	svc := service.NewRiderService(store)

	// Act
	got, err := svc.Register(context.Background(), "  Budi  ", " +628123456789 ")

	// Assert
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if got.Name != "Budi" || got.Phone != "+628123456789" {
		t.Errorf("Register() = %+v, want trimmed name and phone", got)
	}
	if len(store.created) != 1 {
		t.Errorf("store.Create called %d times, want 1", len(store.created))
	}
}

func TestRegister_Errors(t *testing.T) {
	tests := []struct {
		name    string
		rName   string
		phone   string
		wantErr error
	}{
		{name: "blank name", rName: "   ", phone: "+628123456789", wantErr: model.ErrInvalidInput},
		{name: "blank phone", rName: "Budi", phone: "", wantErr: model.ErrInvalidInput},
		{name: "duplicate phone", rName: "Ani", phone: existingPhone, wantErr: model.ErrPhoneTaken},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			store.byPhone[existingPhone] = model.Rider{ID: "existing", Phone: existingPhone}
			svc := service.NewRiderService(store)

			_, err := svc.Register(context.Background(), tt.rName, tt.phone)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Register() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestGet_ReturnsStoredRider(t *testing.T) {
	store := newFakeStore()
	store.byPhone[existingPhone] = model.Rider{ID: "r-1", Name: "Budi", Phone: existingPhone}
	svc := service.NewRiderService(store)

	got, err := svc.Get(context.Background(), "r-1")

	if err != nil || got.ID != "r-1" {
		t.Errorf("Get(r-1) = %+v, %v; want rider r-1", got, err)
	}
}

func TestGet_UnknownIDReturnsNotFound(t *testing.T) {
	svc := service.NewRiderService(newFakeStore())

	_, err := svc.Get(context.Background(), "missing")

	if !errors.Is(err, model.ErrRiderNotFound) {
		t.Errorf("Get(missing) error = %v, want %v", err, model.ErrRiderNotFound)
	}
}
