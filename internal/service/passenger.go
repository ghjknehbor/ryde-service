// Package service holds the business logic. It knows nothing about HTTP or SQL.
package service

import (
	"context"
	"fmt"

	"ryde-service/internal/model"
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

// SetupTokenIssuer issues the short-lived token for the authenticator setup that follows
// registration. AuthService satisfies it.
type SetupTokenIssuer interface {
	IssueSetupToken(userID string) (IssuedToken, error)
}

// RegisterPassengerInput is the data needed to create a passenger account.
type RegisterPassengerInput struct {
	AccountInput
}

// RegisteredPassenger is the new account and the token for the authenticator setup.
type RegisteredPassenger struct {
	Passenger  model.Passenger
	SetupToken IssuedToken
}

// PassengerService implements the passenger use cases.
type PassengerService struct {
	store       PassengerStore
	hasher      PasswordHasher
	setupTokens SetupTokenIssuer
	now         Clock
}

// NewPassengerService returns a PassengerService backed by the given store, hasher and token issuer.
func NewPassengerService(store PassengerStore, hasher PasswordHasher, setupTokens SetupTokenIssuer, now Clock) *PassengerService {
	return &PassengerService{store: store, hasher: hasher, setupTokens: setupTokens, now: clockOrDefault(now)}
}

// Register validates and normalizes the input, hashes the password, stores the passenger and
// issues a setup token. The account cannot log in until the authenticator setup is finished.
// The consent time is the registration time.
// It returns model.ErrInvalidInput or model.ErrWeakPassword for bad input, and model.ErrEmailTaken
// or model.ErrPhoneTaken when the email or phone is already registered as a passenger.
func (s *PassengerService) Register(ctx context.Context, in RegisterPassengerInput) (RegisteredPassenger, error) {
	account, err := validateAccount(in.AccountInput)
	if err != nil {
		return RegisteredPassenger{}, err
	}
	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return RegisteredPassenger{}, fmt.Errorf("service: hash password: %w", err)
	}

	passenger, err := s.store.Create(ctx, model.Passenger{
		Email:          account.Email,
		Phone:          account.Phone,
		FullName:       account.FullName,
		PasswordHash:   hash,
		ConsentVersion: account.ConsentVersion,
		ConsentAt:      s.now(),
	})
	if err != nil {
		return RegisteredPassenger{}, err
	}
	setup, err := s.setupTokens.IssueSetupToken(passenger.ID)
	if err != nil {
		return RegisteredPassenger{}, err
	}
	return RegisteredPassenger{Passenger: passenger, SetupToken: setup}, nil
}

// Get returns the passenger with the given ID, or model.ErrPassengerNotFound.
func (s *PassengerService) Get(ctx context.Context, id string) (model.Passenger, error) {
	return s.store.GetByID(ctx, id)
}

// Profile returns the passenger's own profile (GET /passengers/me). It differs from Get only in
// the error: the ID comes from the access token, so a missing account means the token no longer
// stands for anyone (model.ErrUnauthorized).
func (s *PassengerService) Profile(ctx context.Context, id string) (model.Passenger, error) {
	p, err := s.store.GetByID(ctx, id)
	return p, accountGone(err)
}
