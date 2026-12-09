package model

import (
	"fmt"
	"time"
)

// DriverLocationMinInterval is the shortest time between two accepted driver positions
// (driver_availability.yaml, POST /drivers/me/location: at most one update per 2 s).
const DriverLocationMinInterval = 2 * time.Second

// DriverState is the part of a driver row the availability rules decide on.
type DriverState struct {
	AccountStatus DriverStatus
	Availability  DriverAvailability
	Since         *time.Time // availability_changed_at, or created_at before the first change
	Position      *LatLng    // last_lat, last_lng; nil until the first location
	LastSeenAt    *time.Time // server time of the last accepted location
}

// DriverStatusView is what GET /drivers/me/status returns: the availability with the pending
// offer or the current booking.
type DriverStatusView struct {
	Availability   DriverAvailability
	Since          *time.Time
	OfferID        *string
	OfferExpiresAt *time.Time
	BookingID      *string
	PaymentDueBy   *time.Time
}

// AvailabilityDecider decides, for a driver row the store has locked, the availability to store
// and the time of the change. Returning the current availability changes nothing.
type AvailabilityDecider func(state DriverState) (DriverAvailability, time.Time, error)

// DriverLocationCheck decides, for a driver row the store has locked, whether a new position is
// stored, and returns the server time to store as last_seen_at.
type DriverLocationCheck func(state DriverState) (time.Time, error)

// NextAvailability returns the availability a driver in state moves to when they ask to be online
// or offline. Asking for the state the driver is already in changes nothing: online in any status
// but offline, offline in offline. A suspended driver cannot go online (ErrDriverSuspended), but
// may always go offline. Going offline is allowed only from available: ErrPendingOffer in offered,
// ErrActiveBooking in awaiting_payment and on_booking.
func NextAvailability(state DriverState, online bool) (DriverAvailability, error) {
	if online {
		return nextWhenOnline(state)
	}
	return nextWhenOffline(state.Availability)
}

func nextWhenOnline(state DriverState) (DriverAvailability, error) {
	if err := CheckDriverActive(state); err != nil {
		return "", err
	}
	if state.Availability == DriverAvailabilityOffline {
		return DriverAvailabilityAvailable, nil
	}
	return state.Availability, nil
}

func nextWhenOffline(current DriverAvailability) (DriverAvailability, error) {
	switch current {
	case DriverAvailabilityOffline, DriverAvailabilityAvailable:
		return DriverAvailabilityOffline, nil
	case DriverAvailabilityOffered:
		return "", ErrPendingOffer
	case DriverAvailabilityAwaitingPayment, DriverAvailabilityOnBooking:
		return "", ErrActiveBooking
	}
	return "", fmt.Errorf("model: unknown driver availability %q", current)
}

// CheckDriverActive returns ErrDriverSuspended unless the driver's account is active: the one rule
// for whether a driver may take work (going online, accepting an offer).
func CheckDriverActive(state DriverState) error {
	if state.AccountStatus != DriverStatusActive {
		return ErrDriverSuspended
	}
	return nil
}

// CheckDriverLocation decides whether a driver in state may store the position next at now:
// ErrDriverOffline while offline, ErrTooManyRequests when the last accepted position arrived less
// than DriverLocationMinInterval ago, ErrImplausibleLocation for a jump faster than
// MaxPlausibleSpeedKMH. Both checks use the server clock: drivers keeps no device time of the last
// position, and the server gap cannot be widened by a made-up recorded_at.
func CheckDriverLocation(state DriverState, next LatLng, now time.Time) error {
	if state.Availability == DriverAvailabilityOffline {
		return ErrDriverOffline
	}
	if state.Position == nil || state.LastSeenAt == nil {
		return nil
	}
	gap := now.Sub(*state.LastSeenAt)
	if gap < DriverLocationMinInterval {
		return ErrTooManyRequests
	}
	if ImplausibleJump(*state.Position, next, gap) {
		return ErrImplausibleLocation
	}
	return nil
}

// ForContract keeps only the fields the contract sets for the view's availability and clears the
// rest: offered has the offer and its expiry, awaiting_payment the offer, booking and payment
// deadline, on_booking the booking. The store reads the pending offer while offered and the latest
// accepted offer otherwise, so in available or offline it can still hold an old trip's offer and
// booking; dropping what the status does not show keeps such values from reaching the app.
func (v DriverStatusView) ForContract() DriverStatusView {
	out := DriverStatusView{Availability: v.Availability, Since: v.Since}
	switch v.Availability {
	case DriverAvailabilityOffered:
		out.OfferID, out.OfferExpiresAt = v.OfferID, v.OfferExpiresAt
	case DriverAvailabilityAwaitingPayment:
		out.OfferID, out.BookingID, out.PaymentDueBy = v.OfferID, v.BookingID, v.PaymentDueBy
	case DriverAvailabilityOnBooking:
		out.BookingID = v.BookingID
	}
	return out
}
