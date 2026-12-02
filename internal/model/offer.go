package model

import "time"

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
