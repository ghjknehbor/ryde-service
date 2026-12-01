// Package service holds the business logic. It knows nothing about HTTP or SQL.
package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"ryde-service/internal/model"
)

const (
	indonesiaPrefix      = "+62"
	indonesiaPrefixPlain = "62"
	localTrunkPrefix     = "0"
	minPasswordLength    = 8
)

var (
	// normalizedPhone is +62 followed by 8 to 13 digits.
	normalizedPhone = regexp.MustCompile(`^\+62[0-9]{8,13}$`)
	// phoneSeparators are characters people type inside phone numbers.
	phoneSeparators = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "")
)

// PassengerStore is what PassengerService needs from the data layer.
//
// It is declared here, by the consumer, not in the repository package: the Go idiom
// "accept interfaces, return structs". repository.PassengerRepository satisfies it
// implicitly (no "implements" keyword), and tests can pass an in-memory fake.
type PassengerStore interface {
	Create(ctx context.Context, p model.Passenger) (model.Passenger, error)
	GetByID(ctx context.Context, id string) (model.Passenger, error)
}

// PasswordHasher turns a plain password into a storable hash.
type PasswordHasher interface {
	Hash(password string) (string, error)
}

// RegisterPassengerInput is the data needed to create a passenger account.
type RegisterPassengerInput struct {
	Email          string
	Phone          string
	FullName       string
	Password       string
	ConsentVersion string
}

// PassengerService implements the passenger use cases.
type PassengerService struct {
	store  PassengerStore
	hasher PasswordHasher
}

// NewPassengerService returns a PassengerService backed by the given store and hasher.
func NewPassengerService(store PassengerStore, hasher PasswordHasher) *PassengerService {
	return &PassengerService{store: store, hasher: hasher}
}

// Register validates and normalizes the input, hashes the password and stores the passenger.
// The consent time is the registration time.
// It returns model.ErrInvalidInput for bad input, and model.ErrEmailTaken or
// model.ErrPhoneTaken when the email or phone is already registered.
func (s *PassengerService) Register(ctx context.Context, in RegisterPassengerInput) (model.Passenger, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	fullName := strings.TrimSpace(in.FullName)
	consentVersion := strings.TrimSpace(in.ConsentVersion)
	if email == "" || fullName == "" || consentVersion == "" {
		return model.Passenger{}, fmt.Errorf("%w: email, full name and consent version are required", model.ErrInvalidInput)
	}
	if len(in.Password) < minPasswordLength {
		return model.Passenger{}, fmt.Errorf("%w: password must have at least %d characters", model.ErrInvalidInput, minPasswordLength)
	}
	phone, err := NormalizePhone(in.Phone)
	if err != nil {
		return model.Passenger{}, err
	}

	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return model.Passenger{}, fmt.Errorf("service: hash password: %w", err)
	}

	return s.store.Create(ctx, model.Passenger{
		Email:          email,
		Phone:          phone,
		FullName:       fullName,
		PasswordHash:   hash,
		ConsentVersion: consentVersion,
		ConsentAt:      time.Now(),
	})
}

// Get returns the passenger with the given ID, or model.ErrPassengerNotFound.
func (s *PassengerService) Get(ctx context.Context, id string) (model.Passenger, error) {
	return s.store.GetByID(ctx, id)
}

// NormalizePhone converts an Indonesian phone number to the stored +62 form.
// It accepts +62..., 62... and local 0... numbers, with spaces, dashes, dots or brackets.
// It returns model.ErrInvalidInput for anything else.
func NormalizePhone(raw string) (string, error) {
	phone := phoneSeparators.Replace(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(phone, indonesiaPrefix):
	case strings.HasPrefix(phone, indonesiaPrefixPlain):
		phone = "+" + phone
	case strings.HasPrefix(phone, localTrunkPrefix):
		phone = indonesiaPrefix + strings.TrimPrefix(phone, localTrunkPrefix)
	}
	if !normalizedPhone.MatchString(phone) {
		return "", fmt.Errorf("%w: phone must be an Indonesian number such as +628123456789", model.ErrInvalidInput)
	}
	return phone, nil
}
