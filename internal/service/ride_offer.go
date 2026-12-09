package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"ryde-service/internal/model"
)

// RideOfferStore is what RideOfferService needs from the data layer. repository.RideOfferRepository
// satisfies it.
type RideOfferStore interface {
	// CurrentOffer returns the driver's pending offer that has not run out at now; nil when none.
	CurrentOffer(ctx context.Context, driverID string, now time.Time) (*model.DriverOffer, error)
	// AcceptOffer and RejectOffer store the driver's answer to one of their offers.
	AcceptOffer(ctx context.Context, reply model.OfferReply) (model.OfferAnswer, error)
	RejectOffer(ctx context.Context, reply model.OfferReply) (model.OfferAnswer, error)
}

// RideOfferService implements the Driver Offers part of api_contract/driver/driver_trip.yaml: the
// pending offer, accept and reject. The driver is always the owner of the access token.
type RideOfferService struct {
	store RideOfferStore
	now   Clock
}

// NewRideOfferService returns a RideOfferService backed by the given store.
func NewRideOfferService(store RideOfferStore, now Clock) *RideOfferService {
	return &RideOfferService{store: store, now: clockOrDefault(now)}
}

// Current returns the driver's pending offer, or nil when there is none (also when its 60 s ran
// out before the offer worker marked it expired).
func (s *RideOfferService) Current(ctx context.Context, driverID string) (*model.DriverOffer, error) {
	return s.store.CurrentOffer(ctx, driverID, s.now())
}

// Accept accepts the driver's offer. It returns model.ErrOfferNotFound for an ID that is not a UUID
// (without asking the store), an unknown offer or another driver's, and model.ErrOfferExpired,
// model.ErrOfferWithdrawn or model.ErrOfferAlreadyAnswered (see RideOfferRepository.AcceptOffer).
func (s *RideOfferService) Accept(ctx context.Context, driverID, offerID string) (model.OfferAnswer, error) {
	if err := checkOfferID(offerID); err != nil {
		return model.OfferAnswer{}, err
	}
	return s.store.AcceptOffer(ctx, model.OfferReply{OfferID: offerID, DriverID: driverID, Now: s.now()})
}

// Reject rejects the driver's offer with an optional reason; a blank reason is stored as none.
// It returns model.ErrInvalidInput for a reason with control or text-direction characters, and the
// errors of Accept.
func (s *RideOfferService) Reject(ctx context.Context, driverID, offerID string, reason *string) (model.OfferAnswer, error) {
	if err := checkOfferID(offerID); err != nil {
		return model.OfferAnswer{}, err
	}
	stored, err := rejectReason(reason)
	if err != nil {
		return model.OfferAnswer{}, err
	}
	return s.store.RejectOffer(ctx, model.OfferReply{OfferID: offerID, DriverID: driverID, Reason: stored, Now: s.now()})
}

// rejectReason trims the reason and turns a blank one into none. Like a rating comment it is free
// text of the user, so control and text-direction characters are refused (unsafeCommentRune); the
// length is checked by the request binding.
func rejectReason(reason *string) (*string, error) {
	if reason == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*reason)
	if strings.ContainsFunc(trimmed, unsafeCommentRune) {
		return nil, fmt.Errorf("%w: reason must not contain control or text-direction characters", model.ErrInvalidInput)
	}
	if trimmed == "" {
		return nil, nil
	}
	return &trimmed, nil
}

// checkOfferID reports an offer ID that is not a UUID as model.ErrOfferNotFound: such an offer
// cannot exist, so the store is not asked (the rule of checkBookingID).
func checkOfferID(offerID string) error {
	if uuid.Validate(offerID) != nil {
		return model.ErrOfferNotFound
	}
	return nil
}
