package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"ryde-service/internal/model"
)

// Booking history paging (passenger_after_trip.yaml, GET /me/bookings).
const (
	DefaultHistoryPage  = 1
	DefaultHistoryLimit = 20
	MaxHistoryLimit     = 50

	// Unicode bidi embedding/override (U+202A-U+202E) and isolate (U+2066-U+2069) characters.
	bidiEmbeddingFirst = '\u202A'
	bidiEmbeddingLast  = '\u202E'
	bidiIsolateFirst   = '\u2066'
	bidiIsolateLast    = '\u2069'

	// maxHistoryOffset keeps (page-1)*limit far from integer overflow; no passenger has this many bookings.
	maxHistoryOffset = math.MaxInt32
)

// AfterTripStore is what AfterTripService needs from the data layer. repository.AfterTripRepository satisfies it.
type AfterTripStore interface {
	CreatePassengerRating(ctx context.Context, in model.PassengerRating, check model.RatingCheck) (model.Rating, error)
	GetReceipt(ctx context.Context, bookingID, passengerID string) (model.Receipt, error)
	ListForPassenger(ctx context.Context, q model.BookingHistoryQuery) (model.BookingHistoryPage, error)
}

// RatingInput is the passenger's rating of the driver.
type RatingInput struct {
	Stars   int
	Comment *string
}

// HistoryInput is the query of GET /me/bookings; nil means the default (every status for Status).
type HistoryInput struct {
	Page   *int
	Limit  *int
	Status *string
}

// BookingHistory is one page of the passenger's bookings with the paging that produced it.
type BookingHistory struct {
	Page     int
	Limit    int
	Total    int
	Bookings []model.Booking
}

// AfterTripService implements api_contract/passenger/passenger_after_trip.yaml: rating the driver,
// the receipt and the booking history.
type AfterTripService struct {
	store AfterTripStore
	now   Clock
}

// NewAfterTripService returns an AfterTripService backed by the given store.
func NewAfterTripService(store AfterTripStore, now Clock) *AfterTripService {
	return &AfterTripService{store: store, now: clockOrDefault(now)}
}

// Rate stores the passenger's rating of the driver of a completed booking: once, within
// model.RatingWindow of completion. A blank comment is stored as none. It returns
// model.ErrInvalidInput for stars outside 1-5, a comment over 300 characters or with control or
// text-direction characters,
// model.ErrBookingNotFound, and (model.CheckRatable, decided under the booking lock)
// model.ErrBookingNotCompleted, model.ErrAlreadyRated and model.ErrRatingWindowClosed.
func (s *AfterTripService) Rate(ctx context.Context, passengerID, bookingID string, in RatingInput) (model.Rating, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.Rating{}, err
	}
	comment, err := validateRating(in)
	if err != nil {
		return model.Rating{}, err
	}
	now := s.now()
	return s.store.CreatePassengerRating(ctx, model.PassengerRating{
		BookingID:   bookingID,
		PassengerID: passengerID,
		Stars:       in.Stars,
		Comment:     comment,
		CreatedAt:   now,
	}, func(booking model.Booking, alreadyRated bool) error {
		return model.CheckRatable(booking, alreadyRated, now)
	})
}

// Receipt returns the receipt of the passenger's completed or cancelled booking. The driver and
// vehicle come only for a booking that was assigned (the store leaves them out otherwise). It returns
// model.ErrBookingNotFound and model.ErrReceiptNotReady.
func (s *AfterTripService) Receipt(ctx context.Context, passengerID, bookingID string) (model.Receipt, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.Receipt{}, err
	}
	receipt, err := s.store.GetReceipt(ctx, bookingID, passengerID)
	if err != nil {
		return model.Receipt{}, err
	}
	if err := model.CheckReceiptReady(receipt.Booking.Status); err != nil {
		return model.Receipt{}, err
	}
	if receipt.Date().IsZero() {
		// Broken data, not a client error: cancel and complete always set their timestamp.
		return model.Receipt{}, fmt.Errorf("service: booking %s ended without completed_at or cancelled_at", bookingID)
	}
	return receipt, nil
}

// History returns one page of the passenger's bookings, newest first. Page defaults to 1 and limit
// to 20 (at most 50); status, when given, must be a booking status. Otherwise it returns
// model.ErrInvalidInput.
func (s *AfterTripService) History(ctx context.Context, passengerID string, in HistoryInput) (BookingHistory, error) {
	q, page, err := historyQuery(passengerID, in)
	if err != nil {
		return BookingHistory{}, err
	}
	result, err := s.store.ListForPassenger(ctx, q)
	if err != nil {
		return BookingHistory{}, err
	}
	return BookingHistory{Page: page, Limit: q.Limit, Total: result.Total, Bookings: result.Bookings}, nil
}

// validateRating checks stars and comment and returns the comment to store: trimmed, nil when blank.
func validateRating(in RatingInput) (*string, error) {
	if in.Stars < model.MinStars || in.Stars > model.MaxStars {
		return nil, fmt.Errorf("%w: stars must be between %d and %d", model.ErrInvalidInput, model.MinStars, model.MaxStars)
	}
	if in.Comment == nil {
		return nil, nil
	}
	comment := strings.TrimSpace(*in.Comment)
	if strings.ContainsFunc(comment, unsafeCommentRune) {
		return nil, fmt.Errorf("%w: comment must not contain control or text-direction characters", model.ErrInvalidInput)
	}
	if utf8.RuneCountInString(comment) > model.MaxCommentLen {
		return nil, fmt.Errorf("%w: comment must be at most %d characters", model.ErrInvalidInput, model.MaxCommentLen)
	}
	if comment == "" {
		return nil, nil
	}
	return &comment, nil
}

// unsafeCommentRune reports characters user free text (a rating comment, a reject reason) must not
// hold: control characters other than a line break (PostgreSQL rejects NUL in text, the rest garble
// what others read) and the bidi override and isolate characters, which can make text display as
// different text.
func unsafeCommentRune(r rune) bool {
	if r == '\n' {
		return false
	}
	return unicode.IsControl(r) || (r >= bidiEmbeddingFirst && r <= bidiEmbeddingLast) ||
		(r >= bidiIsolateFirst && r <= bidiIsolateLast)
}

// historyQuery applies the defaults and limits of the history paging and returns the store query
// and the page number.
func historyQuery(passengerID string, in HistoryInput) (model.BookingHistoryQuery, int, error) {
	page, limit := DefaultHistoryPage, DefaultHistoryLimit
	if in.Page != nil {
		page = *in.Page
	}
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 1 || limit > MaxHistoryLimit {
		return model.BookingHistoryQuery{}, 0, fmt.Errorf("%w: limit must be between 1 and %d", model.ErrInvalidInput, MaxHistoryLimit)
	}
	if page < 1 || page-1 > maxHistoryOffset/limit {
		return model.BookingHistoryQuery{}, 0, fmt.Errorf("%w: page must be between 1 and %d", model.ErrInvalidInput, maxHistoryOffset/limit+1)
	}
	q := model.BookingHistoryQuery{PassengerID: passengerID, Limit: limit, Offset: (page - 1) * limit}
	if in.Status != nil {
		status := model.BookingStatus(*in.Status)
		if !status.Valid() {
			return model.BookingHistoryQuery{}, 0, fmt.Errorf("%w: status is not a booking status", model.ErrInvalidInput)
		}
		q.Status = &status
	}
	return q, page, nil
}
