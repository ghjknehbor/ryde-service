// Package httperror writes errors in the contract error envelope (the @ControllerAdvice of
// Spring Boot): domain errors become their HTTP status and code, binding errors name the JSON
// fields that failed, and unknown errors are hidden behind a generic 500.
package httperror

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"

	"ryde-service/internal/dto"
	"ryde-service/internal/model"
)

// Error codes of the API contracts.
const (
	codeValidationError     = "VALIDATION_ERROR"
	codeWeakPassword        = "WEAK_PASSWORD"
	codeEmailTaken          = "EMAIL_TAKEN"
	codePhoneTaken          = "PHONE_TAKEN"
	codePlateTaken          = "PLATE_TAKEN"
	codeNotFound            = "NOT_FOUND"
	codeInvalidCredentials  = "INVALID_CREDENTIALS"
	codeTOTPSetupRequired   = "TOTP_SETUP_REQUIRED"
	codeAccountLocked       = "ACCOUNT_LOCKED"
	codeInvalidCode         = "INVALID_CODE"
	codeMFATokenExpired     = "MFA_TOKEN_EXPIRED"
	codeInvalidSetupToken   = "INVALID_SETUP_TOKEN"
	codeTOTPAlreadyEnabled  = "TOTP_ALREADY_ENABLED"
	codeTooManyAttempts     = "TOO_MANY_ATTEMPTS"
	codeTokenRevoked        = "TOKEN_REVOKED"
	codeUnauthorized        = "UNAUTHORIZED"
	codeBookingNotFound     = "BOOKING_NOT_FOUND"
	codeInvalidStatus       = "INVALID_STATUS"
	codeDriverUnavailable   = "DRIVER_UNAVAILABLE"
	codeNoDriverAvailable   = "NO_DRIVER_AVAILABLE"
	codeTooManyPassengers   = "TOO_MANY_PASSENGERS"
	codeNoRoute             = "NO_ROUTE"
	codeMapsUnavailable     = "MAPS_UNAVAILABLE"
	codeActiveBooking       = "ACTIVE_BOOKING_EXISTS"
	codeCannotCancelInTrip  = "CANNOT_CANCEL_IN_TRIP"
	codeBookingNotCompleted = "BOOKING_NOT_COMPLETED"
	codeAlreadyRated        = "ALREADY_RATED"
	codeRatingWindowClosed  = "RATING_WINDOW_CLOSED"
	codeReceiptNotReady     = "RECEIPT_NOT_READY"
	codeTrackingClosed      = "TRACKING_CLOSED"
	codeSharingClosed       = "LOCATION_SHARING_CLOSED"
	codeImplausibleLocation = "IMPLAUSIBLE_LOCATION"
	codeTooManyRequests     = "TOO_MANY_REQUESTS"
	codeGatewayUnavailable  = "GATEWAY_UNAVAILABLE"
	codeDriverNotAccepted   = "DRIVER_NOT_ACCEPTED"
	codeReservationExpired  = "RESERVATION_EXPIRED"
	codeAlreadyPaid         = "ALREADY_PAID"
	codeInvalidSignature    = "INVALID_SIGNATURE"
	codeQueryTooShort       = "QUERY_TOO_SHORT"
	codePlaceNotFound       = "PLACE_NOT_FOUND"
	codeDriverSuspended     = "DRIVER_SUSPENDED"
	codePendingOffer        = "PENDING_OFFER"
	codeDriverActiveBooking = "ACTIVE_BOOKING" // driver side; the passenger's is ACTIVE_BOOKING_EXISTS
	codeDriverOffline       = "DRIVER_OFFLINE"
	codeOfferNotFound       = "OFFER_NOT_FOUND"
	codeOfferExpired        = "OFFER_EXPIRED"
	codeOfferWithdrawn      = "OFFER_WITHDRAWN"
	codeOfferAnswered       = "OFFER_ALREADY_ANSWERED"
	codeDriverBusy          = "DRIVER_BUSY"
	codePhotoInvalid        = "PHOTO_INVALID"
	codePhotoTooLarge       = "PHOTO_TOO_LARGE"
	codeTooFarFromPickup    = "TOO_FAR_FROM_PICKUP"
	codeTooFarFromDest      = "TOO_FAR_FROM_DESTINATION"
	codeNoShowTooEarly      = "NO_SHOW_TOO_EARLY"
	codeReasonRequired      = "REASON_REQUIRED"
	codeInternalError       = "INTERNAL_ERROR"

	msgInternalError  = "internal server error"
	msgMalformedBody  = "request body is not valid JSON or a field has the wrong type"
	msgMalformedQuery = "a query parameter has the wrong type"

	jsonTag     = "json"
	jsonTagSkip = "-"
)

// init makes Gin's validator report fields by their JSON names (vehicle.plate_number), so binding
// errors speak the contract's language instead of exposing Go struct and field names.
func init() {
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		v.RegisterTagNameFunc(jsonFieldName)
	}
}

func jsonFieldName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get(jsonTag), ",")
	if name == jsonTagSkip {
		return ""
	}
	return name
}

// errorSpec is the HTTP status and contract code of a domain error.
type errorSpec struct {
	sentinel error
	status   int
	code     string
}

// upstreamErrors wrap failures of other systems (network errors, upstream status codes). The
// client gets only the sentinel's message; the full error goes to the log for operations.
var upstreamErrors = []error{model.ErrMapsUnavailable, model.ErrGatewayUnavailable}

// errorSpecs maps domain errors to responses. Order does not matter: every domain error matches
// at most one sentinel.
var errorSpecs = []errorSpec{
	{model.ErrInvalidInput, http.StatusBadRequest, codeValidationError},
	{model.ErrWeakPassword, http.StatusBadRequest, codeWeakPassword},
	{model.ErrEmailTaken, http.StatusConflict, codeEmailTaken},
	{model.ErrPhoneTaken, http.StatusConflict, codePhoneTaken},
	{model.ErrPlateTaken, http.StatusConflict, codePlateTaken},
	{model.ErrPassengerNotFound, http.StatusNotFound, codeNotFound},
	{model.ErrDriverNotFound, http.StatusNotFound, codeNotFound},
	{model.ErrDriverSuspended, http.StatusForbidden, codeDriverSuspended},
	{model.ErrPendingOffer, http.StatusConflict, codePendingOffer},
	{model.ErrActiveBooking, http.StatusConflict, codeDriverActiveBooking},
	{model.ErrDriverOffline, http.StatusConflict, codeDriverOffline},
	{model.ErrOfferNotFound, http.StatusNotFound, codeOfferNotFound},
	{model.ErrOfferExpired, http.StatusConflict, codeOfferExpired},
	{model.ErrOfferWithdrawn, http.StatusConflict, codeOfferWithdrawn},
	{model.ErrOfferAlreadyAnswered, http.StatusConflict, codeOfferAnswered},
	{model.ErrInvalidCredentials, http.StatusUnauthorized, codeInvalidCredentials},
	{model.ErrTOTPSetupRequired, http.StatusForbidden, codeTOTPSetupRequired},
	{model.ErrAccountLocked, http.StatusLocked, codeAccountLocked},
	{model.ErrInvalidCode, http.StatusBadRequest, codeInvalidCode},
	{model.ErrMFATokenExpired, http.StatusUnauthorized, codeMFATokenExpired},
	{model.ErrInvalidSetupToken, http.StatusUnauthorized, codeInvalidSetupToken},
	{model.ErrTOTPAlreadyEnabled, http.StatusConflict, codeTOTPAlreadyEnabled},
	{model.ErrTooManyAttempts, http.StatusTooManyRequests, codeTooManyAttempts},
	{model.ErrTokenRevoked, http.StatusUnauthorized, codeTokenRevoked},
	{model.ErrUnauthorized, http.StatusUnauthorized, codeUnauthorized},
	{model.ErrBookingNotFound, http.StatusNotFound, codeBookingNotFound},
	{model.ErrInvalidStatus, http.StatusConflict, codeInvalidStatus},
	{model.ErrDriverUnavailable, http.StatusConflict, codeDriverUnavailable},
	{model.ErrNoDriverAvailable, http.StatusConflict, codeNoDriverAvailable},
	{model.ErrTooManyPassengers, http.StatusBadRequest, codeTooManyPassengers},
	{model.ErrNoRoute, http.StatusUnprocessableEntity, codeNoRoute},
	{model.ErrMapsUnavailable, http.StatusServiceUnavailable, codeMapsUnavailable},
	{model.ErrActiveBookingExists, http.StatusConflict, codeActiveBooking},
	{model.ErrCannotCancelInTrip, http.StatusConflict, codeCannotCancelInTrip},
	{model.ErrBookingNotCompleted, http.StatusConflict, codeBookingNotCompleted},
	{model.ErrAlreadyRated, http.StatusConflict, codeAlreadyRated},
	{model.ErrRatingWindowClosed, http.StatusConflict, codeRatingWindowClosed},
	{model.ErrReceiptNotReady, http.StatusConflict, codeReceiptNotReady},
	{model.ErrTrackingClosed, http.StatusConflict, codeTrackingClosed},
	{model.ErrLocationSharingClosed, http.StatusConflict, codeSharingClosed},
	{model.ErrImplausibleLocation, http.StatusUnprocessableEntity, codeImplausibleLocation},
	{model.ErrTooManyRequests, http.StatusTooManyRequests, codeTooManyRequests},
	{model.ErrGatewayUnavailable, http.StatusBadGateway, codeGatewayUnavailable},
	{model.ErrDriverNotAccepted, http.StatusConflict, codeDriverNotAccepted},
	{model.ErrReservationExpired, http.StatusConflict, codeReservationExpired},
	{model.ErrAlreadyPaid, http.StatusConflict, codeAlreadyPaid},
	{model.ErrInvalidSignature, http.StatusUnauthorized, codeInvalidSignature},
	{model.ErrUnknownGateway, http.StatusNotFound, codeNotFound},
	{model.ErrQueryTooShort, http.StatusBadRequest, codeQueryTooShort},
	{model.ErrPlaceNotFound, http.StatusNotFound, codePlaceNotFound},
	{model.ErrDriverBusy, http.StatusConflict, codeDriverBusy},
	{model.ErrPhotoInvalid, http.StatusBadRequest, codePhotoInvalid},
	{model.ErrPhotoTooLarge, http.StatusRequestEntityTooLarge, codePhotoTooLarge},
	{model.ErrPhotoNotFound, http.StatusNotFound, codeNotFound},
	{model.ErrTooFarFromPickup, http.StatusUnprocessableEntity, codeTooFarFromPickup},
	{model.ErrTooFarFromDestination, http.StatusUnprocessableEntity, codeTooFarFromDest},
	{model.ErrNoShowTooEarly, http.StatusUnprocessableEntity, codeNoShowTooEarly},
	{model.ErrReasonRequired, http.StatusBadRequest, codeReasonRequired},
}

// Write writes err in the contract error envelope with its default status and aborts the request.
// Unknown errors are logged and hidden behind a generic 500 so internals never leak to clients.
func Write(c *gin.Context, err error) {
	WriteWithStatus(c, err, 0)
}

// WriteWithStatus is Write with the status replaced when status is not 0.
// Used where a contract gives the same code a different status (INVALID_CODE is 400 during setup
// but 401 at login).
func WriteWithStatus(c *gin.Context, err error, status int) {
	for _, spec := range errorSpecs {
		if !errors.Is(err, spec.sentinel) {
			continue
		}
		if status == 0 {
			status = spec.status
		}
		message := err.Error()
		if slices.Contains(upstreamErrors, spec.sentinel) {
			message = spec.sentinel.Error()
			slog.WarnContext(c.Request.Context(), "request failed upstream", "path", c.FullPath(), "error", err)
		}
		body := dto.ErrorBody{Code: spec.code, Message: message}
		addErrorDetails(&body, err)
		c.AbortWithStatusJSON(status, dto.ErrorResponse{Error: body})
		return
	}
	slog.ErrorContext(c.Request.Context(), "request failed", "path", c.FullPath(), "error", err)
	c.AbortWithStatusJSON(http.StatusInternalServerError,
		dto.ErrorResponse{Error: dto.ErrorBody{Code: codeInternalError, Message: msgInternalError}})
}

// addErrorDetails copies the extra fields some errors carry into the envelope.
func addErrorDetails(body *dto.ErrorBody, err error) {
	var setupRequired *model.SetupRequiredError
	if errors.As(err, &setupRequired) {
		body.SetupToken = setupRequired.SetupToken
	}
	var locked *model.AccountLockedError
	if errors.As(err, &locked) {
		body.LockedUntil = dto.FormatTime(&locked.Until)
	}
	var tooFar *model.TooFarError
	if errors.As(err, &tooFar) {
		distance := tooFar.DistanceM
		body.DistanceM = &distance
	}
	var tooEarly *model.NoShowTooEarlyError
	if errors.As(err, &tooEarly) {
		body.NoShowAllowedFrom = dto.FormatTime(&tooEarly.AllowedFrom)
	}
}

// WriteBinding answers a request body that failed JSON parsing or the binding tags and aborts the
// request. The message names the JSON fields and rules that failed, never Go types or parser
// internals.
func WriteBinding(c *gin.Context, err error) {
	writeBindingMessage(c, bindingErrorMessage(err, msgMalformedBody))
}

// WriteQueryBinding is WriteBinding for query parameters (ShouldBindQuery): the same field
// messages, and a message about the query instead of the body when a value cannot be parsed.
func WriteQueryBinding(c *gin.Context, err error) {
	writeBindingMessage(c, bindingErrorMessage(err, msgMalformedQuery))
}

func writeBindingMessage(c *gin.Context, message string) {
	c.AbortWithStatusJSON(http.StatusBadRequest,
		dto.ErrorResponse{Error: dto.ErrorBody{Code: codeValidationError, Message: message}})
}

// bindingErrorMessage names the fields and rules that failed, or returns malformed when the
// input could not be parsed at all.
func bindingErrorMessage(err error, malformed string) string {
	var fieldErrs validator.ValidationErrors
	if !errors.As(err, &fieldErrs) {
		return malformed
	}
	problems := make([]string, 0, len(fieldErrs))
	for _, fe := range fieldErrs {
		path := jsonPath(fe.Namespace())
		rule := fe.Tag()
		if fe.Param() != "" {
			rule += "=" + fe.Param()
		}
		problems = append(problems, fmt.Sprintf("%s fails %s", path, rule))
	}
	return "invalid fields: " + strings.Join(problems, "; ")
}

// jsonPath turns a validator namespace such as "RegisterDriverRequest.AccountRequest.email" or
// "RegisterDriverRequest.vehicle.type" into the JSON path "email" or "vehicle.type". JSON names are
// lower case, so capitalized segments are Go struct names (the request type, embedded structs).
func jsonPath(namespace string) string {
	segments := strings.Split(namespace, ".")
	kept := segments[:0]
	for _, segment := range segments {
		if segment != "" && !unicode.IsUpper(rune(segment[0])) {
			kept = append(kept, segment)
		}
	}
	return strings.Join(kept, ".")
}
