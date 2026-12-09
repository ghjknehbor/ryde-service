package model

import (
	"errors"
	"fmt"
	"time"
)

// Domain errors. The repository returns them, the service passes them on,
// and httperror maps them to HTTP status codes and the contract error codes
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
	ErrCannotCancelInTrip  = errors.New("the trip has started and can no longer be cancelled")

	ErrTrackingClosed        = errors.New("this booking has ended; tracking is closed")
	ErrLocationSharingClosed = errors.New("location sharing is only open while waiting for pickup; stop sending")
	ErrImplausibleLocation   = errors.New("location jump is not plausible; the point was ignored")
	ErrTooManyRequests       = errors.New("too many location updates; slow down")

	ErrBookingNotCompleted = errors.New("the trip is not completed yet")
	ErrAlreadyRated        = errors.New("you have already rated this trip")
	ErrRatingWindowClosed  = fmt.Errorf("a trip can only be rated within %g hours of completion", RatingWindow.Hours())
	ErrReceiptNotReady     = errors.New("the receipt is ready once the booking is completed or cancelled")

	ErrDriverBusy   = errors.New("the vehicle cannot change while you are offered a booking or on one; try again after the trip")
	ErrPhotoInvalid = fmt.Errorf("the photo must be a JPEG or PNG of at most %d x %d pixels",
		MaxPhotoSidePx, MaxPhotoSidePx)
	ErrPhotoTooLarge  = fmt.Errorf("the photo is over %d MiB", MaxPhotoBytes>>20)
	ErrPhotoNotFound  = errors.New("photo not found")
	ErrNothingToApply = fmt.Errorf("%w: send at least one field to change", ErrInvalidInput)

	ErrQueryTooShort = errors.New("search text needs at least 2 characters")
	ErrPlaceNotFound = errors.New("place not found")

	ErrDriverNotAccepted  = errors.New("no driver has accepted this booking yet")
	ErrReservationExpired = errors.New("the 3 minutes to pay have passed and the driver was released; please find a driver again")
	ErrAlreadyPaid        = errors.New("this booking is already paid")
	ErrGatewayUnavailable = errors.New("payment service unavailable, please try again")
	ErrInvalidSignature   = errors.New("notification signature is invalid")
	ErrUnknownGateway     = errors.New("unknown payment gateway")
	// ErrRefundRejected is a refund the gateway refused for good (method not refundable, amount
	// wrong, window passed); retrying will not help, the team has to refund by hand.
	ErrRefundRejected = errors.New("refund rejected by the payment gateway")

	ErrDriverNotFound  = errors.New("driver not found")
	ErrDriverSuspended = errors.New("your driver account is suspended; contact support")
	ErrDriverOffline   = errors.New("you are offline; go online first")
	ErrPendingOffer    = errors.New("you have an unanswered offer; accept or reject it first")
	ErrActiveBooking   = errors.New("you can't go offline while a booking is waiting for payment or in progress")

	ErrOfferNotFound        = errors.New("offer not found")
	ErrOfferExpired         = errors.New("the time to answer this offer has run out")
	ErrOfferWithdrawn       = errors.New("this offer was withdrawn: the passenger cancelled or the booking expired")
	ErrOfferAlreadyAnswered = errors.New("this offer was already accepted or rejected")

	ErrTooFarFromPickup      = fmt.Errorf("you must be within %d m of the pickup point", ArrivalRadiusM)
	ErrTooFarFromDestination = fmt.Errorf("you must be within %d m of the destination, or send the reason passenger_got_off_early", CompletionRadiusM)
	ErrNoShowTooEarly        = fmt.Errorf("a no-show can be reported %g minutes after arriving", NoShowWait.Minutes())
	ErrReasonRequired        = errors.New("drivers must give a reason to cancel")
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
