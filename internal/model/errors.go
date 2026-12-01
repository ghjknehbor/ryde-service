package model

import "errors"

// Domain errors. The repository returns them, the service passes them on,
// and the handler maps them to HTTP status codes (like @ControllerAdvice in Spring).
// Callers compare with errors.Is, so wrapping them with fmt.Errorf("...: %w", err) is safe.
var (
	ErrPassengerNotFound = errors.New("passenger not found")
	ErrEmailTaken        = errors.New("email already registered")
	ErrPhoneTaken        = errors.New("phone number already registered")
	ErrInvalidInput      = errors.New("invalid input")
)
