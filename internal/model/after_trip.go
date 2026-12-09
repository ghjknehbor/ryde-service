package model

import "time"

// Rating rules from api_contract/passenger/passenger_after_trip.yaml (POST /bookings/{id}/rating).
const (
	RatingWindow  = 24 * time.Hour // a side may rate this long after completion
	MinStars      = 1
	MaxStars      = 5
	MaxCommentLen = 300 // characters, as ratings.comment VARCHAR(300)
)

// PassengerRating is a passenger's rating of the driver of their booking, before it is stored.
// The driver's side (rating the passenger) is not built yet (README gap G-37).
type PassengerRating struct {
	BookingID   string
	PassengerID string // the booking must belong to this passenger
	Stars       int
	Comment     *string // nil when none
	CreatedAt   time.Time
}

// RatingCheck decides, under the booking lock, whether a booking may be rated: it sees the locked
// booking and whether this side already rated it, and returns nil or the domain error that refuses.
type RatingCheck func(booking Booking, alreadyRated bool) error

// CheckRatable returns nil when a booking may be rated at now: it is completed, this side has not
// rated it yet, and less than RatingWindow has passed since completion. Checked in that order:
// ErrBookingNotCompleted, ErrAlreadyRated, ErrRatingWindowClosed. A completed booking without
// completed_at cannot prove it is within the window, so it counts as closed.
func CheckRatable(b Booking, alreadyRated bool, now time.Time) error {
	switch {
	case b.Status != BookingStatusCompleted:
		return ErrBookingNotCompleted
	case alreadyRated:
		return ErrAlreadyRated
	case b.CompletedAt == nil || !now.Before(b.CompletedAt.Add(RatingWindow)):
		return ErrRatingWindowClosed
	}
	return nil
}

// Receipt is what GET /bookings/{id}/receipt is built from: the booking, its driver (nil when none
// or not shown), the paid payment (nil when nothing was paid) and the refunds of that payment.
type Receipt struct {
	Booking Booking
	Driver  *BookingDriver
	Payment *Payment
	Refunds []Refund // oldest first; empty when none
}

// CheckReceiptReady returns nil for a booking that has a receipt (completed or cancelled) and
// ErrReceiptNotReady for every other status, as the contract says.
func CheckReceiptReady(status BookingStatus) error {
	if status == BookingStatusCompleted || status == BookingStatusCancelled {
		return nil
	}
	return ErrReceiptNotReady
}

// Date is when the booking ended: completed_at, or cancelled_at for a cancelled booking. Zero when
// neither is set.
func (r Receipt) Date() time.Time {
	for _, t := range []*time.Time{r.Booking.CompletedAt, r.Booking.CancelledAt} {
		if t != nil {
			return *t
		}
	}
	return time.Time{}
}

// TotalPaid is what the passenger paid in the end, whole rupiah: the paid amount minus the refunds
// that succeeded. Pending and failed refunds are not subtracted; nothing paid is 0.
func (r Receipt) TotalPaid() int64 {
	if r.Payment == nil {
		return 0
	}
	total := r.Payment.Amount
	for _, refund := range r.Refunds {
		if refund.Status == RefundStatusSucceeded {
			total -= refund.Amount
		}
	}
	return max(total, 0)
}

// BookingHistoryQuery asks for one page of a passenger's bookings, newest first.
type BookingHistoryQuery struct {
	PassengerID string
	Status      *BookingStatus // nil means every status
	Limit       int
	Offset      int
}

// BookingHistoryPage is one page of bookings and how many match the query in total.
type BookingHistoryPage struct {
	Bookings []Booking
	Total    int
}
