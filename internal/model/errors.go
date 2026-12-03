package model

import (
	"errors"
	"time"
)

// Domain errors. The repository returns them, the service passes them on,
// and the handler maps them to HTTP status codes and the contract error codes
// (like @ControllerAdvice in Spring).
// Callers compare with errors.Is, so wrapping them with fmt.Errorf("...: %w", err) is safe.
var (
	ErrPassengerNotFound = errors.New("passenger not found")
	ErrAccountNotFound   = errors.New("account not found")
	ErrEmailTaken        = errors.New("email already registered")
	ErrPhoneTaken        = errors.New("phone number already registered")
	ErrPlateTaken        = errors.New("plate number already registered")
	ErrInvalidInput      = errors.New("invalid input")
	ErrWeakPassword      = errors.New("password is too short or too common")

	ErrInvalidCredentials = errors.New("wrong email, phone or password")
	ErrTOTPSetupRequired  = errors.New("authenticator setup is not finished")
	ErrAccountLocked      = errors.New("account locked after too many failed attempts")
	ErrInvalidCode        = errors.New("wrong, expired or already used code")
	ErrMFATokenExpired    = errors.New("login session expired, log in again")
	ErrInvalidSetupToken  = errors.New("setup token missing or expired")
	ErrTOTPAlreadyEnabled = errors.New("authenticator setup already completed")
	ErrTooManyAttempts    = errors.New("too many wrong codes, start setup again")
	ErrTokenRevoked       = errors.New("session ended, log in again")
	ErrUnauthorized       = errors.New("access token missing or invalid")

	ErrBookingNotFound     = errors.New("booking not found")
	ErrInvalidStatus       = errors.New("the booking is not in a status that allows this")
	ErrDriverUnavailable   = errors.New("this driver was just taken, please pick another one")
	ErrNoDriverAvailable   = errors.New("no driver available nearby, please try again")
	ErrTooManyPassengers   = errors.New("too many passengers for this vehicle type")
	ErrNoRoute             = errors.New("no route found between pickup and destination")
	ErrMapsUnavailable     = errors.New("maps service unavailable, please try again")
	ErrActiveBookingExists = errors.New("you already have an active booking; finish or cancel it first")
)

// SetupRequiredError is returned by login when the password is right but the authenticator
// was never set up. It carries a fresh setup token so the app can resume the setup.
// errors.Is(err, ErrTOTPSetupRequired) is true for it.
type SetupRequiredError struct {
	SetupToken string
}

func (e *SetupRequiredError) Error() string { return ErrTOTPSetupRequired.Error() }
func (e *SetupRequiredError) Unwrap() error { return ErrTOTPSetupRequired }

// AccountLockedError is returned while an account is locked. errors.Is(err, ErrAccountLocked) is true for it.
type AccountLockedError struct {
	Until time.Time
}

func (e *AccountLockedError) Error() string { return ErrAccountLocked.Error() }
func (e *AccountLockedError) Unwrap() error { return ErrAccountLocked }
