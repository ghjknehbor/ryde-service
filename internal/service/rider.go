// Package service holds the business logic. It knows nothing about HTTP or SQL.
package service

import (
	"context"
	"fmt"
	"strings"

	"ryde-service/internal/model"
)

// RiderStore is what RiderService needs from the data layer.
//
// It is declared here, by the consumer, not in the repository package: the Go idiom
// "accept interfaces, return structs". repository.RiderRepository satisfies it
// implicitly (no "implements" keyword), and tests can pass an in-memory fake.
type RiderStore interface {
	Create(ctx context.Context, rider model.Rider) (model.Rider, error)
	GetByID(ctx context.Context, id string) (model.Rider, error)
}

// RiderService implements the rider use cases.
type RiderService struct {
	store RiderStore
}

// NewRiderService returns a RiderService backed by the given store.
func NewRiderService(store RiderStore) *RiderService {
	return &RiderService{store: store}
}

// Register creates a new rider after normalizing the input.
// It returns model.ErrInvalidInput for blank fields and model.ErrPhoneTaken for a duplicate phone.
func (s *RiderService) Register(ctx context.Context, name, phone string) (model.Rider, error) {
	name = strings.TrimSpace(name)
	phone = strings.TrimSpace(phone)
	if name == "" || phone == "" {
		return model.Rider{}, fmt.Errorf("%w: name and phone are required", model.ErrInvalidInput)
	}
	return s.store.Create(ctx, model.Rider{Name: name, Phone: phone})
}

// Get returns the rider with the given ID, or model.ErrRiderNotFound.
func (s *RiderService) Get(ctx context.Context, id string) (model.Rider, error) {
	return s.store.GetByID(ctx, id)
}
