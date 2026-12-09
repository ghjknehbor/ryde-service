package model

import (
	"fmt"
	"time"
)

// PaymentWindow is how long the passenger has to pay once a driver accepted (driver_trip.yaml,
// accept: "the passenger has 3 minutes (payment_due_by) to pay").
const PaymentWindow = 3 * time.Minute

// RideOffer is one offer of a booking to a driver (table ride_offers).
// The driver has 60 s to accept or reject. A driver is never offered the same booking twice,
// and there is at most one pending offer per booking and per driver.
type RideOffer struct {
	ID             string
	BookingID      string
	DriverID       string
	Status         OfferStatus
	ETAToPickupMin *int // ETA shown on the offer screen
	SentAt         time.Time
	ExpiresAt      time.Time  // SentAt + 60 s
	AnsweredAt     *time.Time // set on accept or reject
	RejectReason   *string    // optional reason given by the driver
	WithdrawReason *string    // passenger_cancelled or booking_expired
}

// CheckOfferAnswerable returns nil when the driver may still accept or reject the offer at now.
// A pending offer whose 60 s ran out counts as expired even before the offer worker marks it
// (ErrOfferExpired), like an expired offer; a withdrawn offer gives ErrOfferWithdrawn and an
// accepted or rejected one ErrOfferAlreadyAnswered.
func CheckOfferAnswerable(o RideOffer, now time.Time) error {
	switch o.Status {
	case OfferStatusPending:
		if !now.Before(o.ExpiresAt) {
			return ErrOfferExpired
		}
		return nil
	case OfferStatusExpired:
		return ErrOfferExpired
	case OfferStatusWithdrawn:
		return ErrOfferWithdrawn
	case OfferStatusAccepted, OfferStatusRejected:
		return ErrOfferAlreadyAnswered
	}
	return fmt.Errorf("model: unknown offer status %q", o.Status)
}

// PaymentDueAfterAccept is the payment_due_by of a booking a driver accepts at now: PaymentWindow
// later, but never after the booking's own expiry (Booking.PaymentDeadline).
func PaymentDueAfterAccept(b Booking, now time.Time) time.Time {
	due := now.Add(PaymentWindow)
	b.PaymentDueBy = &due // b is a copy
	return b.PaymentDeadline()
}

// DriverOffer is the pending offer as GET /drivers/me/offers/current shows it to the driver: the
// offer, its booking and the passenger's public profile.
type DriverOffer struct {
	Offer     RideOffer
	Booking   Booking
	Passenger OfferPassenger
}

// OfferPassenger is the passenger as a driver sees them on an offer.
type OfferPassenger struct {
	FullName  string
	RatingAvg *float64 // nil before the first rating
}

// FirstName is the only part of the name shown to drivers.
func (p OfferPassenger) FirstName() string {
	return firstName(p.FullName)
}

// OfferReply is a driver's accept or reject of one of their offers at Now.
type OfferReply struct {
	OfferID  string
	DriverID string
	Reason   *string // reject only; optional
	Now      time.Time
}

// OfferAnswer is the result of an accepted or rejected offer.
type OfferAnswer struct {
	OfferID            string
	BookingID          string
	Status             OfferStatus        // accepted or rejected
	DriverAvailability DriverAvailability // awaiting_payment, on_booking (booking already paid) or available
	PaymentDueBy       *time.Time         // set only while the passenger still has to pay
}
