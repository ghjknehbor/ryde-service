package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// fakeAfterTripStore is an in-memory service.AfterTripStore. CreatePassengerRating calls check like
// the repository does under its lock and keeps the rating when check passes.
type fakeAfterTripStore struct {
	booking  model.Booking // the passenger's booking
	rated    bool          // whether the passenger already rated it
	stored   *model.PassengerRating
	receipt  model.Receipt
	page     model.BookingHistoryPage
	query    *model.BookingHistoryQuery
	calls    int
	storeErr error
}

func (f *fakeAfterTripStore) CreatePassengerRating(_ context.Context, in model.PassengerRating,
	check model.RatingCheck) (model.Rating, error) {
	f.calls++
	if in.BookingID != f.booking.ID || in.PassengerID != f.booking.PassengerID {
		return model.Rating{}, model.ErrBookingNotFound
	}
	if err := check(f.booking, f.rated); err != nil {
		return model.Rating{}, err
	}
	f.stored = &in
	return model.Rating{ID: "r-1", BookingID: in.BookingID, RaterType: model.ActorTypePassenger, Stars: in.Stars,
		Comment: in.Comment, CreatedAt: in.CreatedAt}, nil
}

func (f *fakeAfterTripStore) GetReceipt(_ context.Context, bookingID, passengerID string) (model.Receipt, error) {
	f.calls++
	b := f.receipt.Booking
	if bookingID != b.ID || passengerID != b.PassengerID {
		return model.Receipt{}, model.ErrBookingNotFound
	}
	return f.receipt, nil
}

func (f *fakeAfterTripStore) ListForPassenger(_ context.Context, q model.BookingHistoryQuery) (model.BookingHistoryPage, error) {
	f.calls++
	f.query = &q
	return f.page, f.storeErr
}

func newAfterTripService(store *fakeAfterTripStore) *service.AfterTripService {
	return service.NewAfterTripService(store, newTestClock().Clock())
}

// ratableBooking is a booking of testPassengerID completed an hour before fixedNow.
func ratableBooking() model.Booking {
	completed := fixedNow.Add(-time.Hour)
	return model.Booking{ID: testBookingID, PassengerID: testPassengerID, Status: model.BookingStatusCompleted,
		CompletedAt: &completed}
}

func TestRate_StoresRating(t *testing.T) {
	store := &fakeAfterTripStore{booking: ratableBooking()}
	comment := "  Waited right at the Main Lobby.  "

	got, err := newAfterTripService(store).Rate(context.Background(), testPassengerID, testBookingID,
		service.RatingInput{Stars: 5, Comment: &comment})

	if err != nil {
		t.Fatalf("Rate: %v", err)
	}
	if got.Stars != 5 || !got.CreatedAt.Equal(fixedNow) {
		t.Errorf("rating = %+v, want 5 stars at fixedNow", got)
	}
	if store.stored.Comment == nil || *store.stored.Comment != "Waited right at the Main Lobby." {
		t.Errorf("stored comment = %v, want it trimmed", store.stored.Comment)
	}
}

func TestRate_BlankCommentIsStoredAsNone(t *testing.T) {
	for _, comment := range []string{"", "   "} {
		store := &fakeAfterTripStore{booking: ratableBooking()}

		_, err := newAfterTripService(store).Rate(context.Background(), testPassengerID, testBookingID,
			service.RatingInput{Stars: 4, Comment: &comment})

		if err != nil || store.stored.Comment != nil {
			t.Errorf("comment %q: err %v, stored %v; want stored as nil", comment, err, store.stored.Comment)
		}
	}
}

func TestRate_InvalidInput(t *testing.T) {
	long := strings.Repeat("é", model.MaxCommentLen+1)
	exactly := strings.Repeat("é", model.MaxCommentLen)
	tests := []struct {
		name    string
		in      service.RatingInput
		wantErr error
	}{
		{"0 stars", service.RatingInput{Stars: 0}, model.ErrInvalidInput},
		{"6 stars", service.RatingInput{Stars: 6}, model.ErrInvalidInput},
		{"negative stars", service.RatingInput{Stars: -1}, model.ErrInvalidInput},
		{"comment over 300 characters", service.RatingInput{Stars: 3, Comment: &long}, model.ErrInvalidInput},
		{"comment of exactly 300 multi-byte characters", service.RatingInput{Stars: 3, Comment: &exactly}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeAfterTripStore{booking: ratableBooking()}

			_, err := newAfterTripService(store).Rate(context.Background(), testPassengerID, testBookingID, tt.in)

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil && store.calls != 0 {
				t.Errorf("store called %d times for invalid input", store.calls)
			}
		})
	}
}

func TestRate_RunsCheckRatableUnderTheStore(t *testing.T) {
	tooLate := fixedNow.Add(-model.RatingWindow)
	inTrip := ratableBooking()
	inTrip.Status = model.BookingStatusInTrip
	closed := ratableBooking()
	closed.CompletedAt = &tooLate
	tests := []struct {
		name    string
		booking model.Booking
		rated   bool
		wantErr error
	}{
		{"not completed", inTrip, false, model.ErrBookingNotCompleted},
		{"already rated", ratableBooking(), true, model.ErrAlreadyRated},
		{"window closed", closed, false, model.ErrRatingWindowClosed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeAfterTripStore{booking: tt.booking, rated: tt.rated}

			_, err := newAfterTripService(store).Rate(context.Background(), testPassengerID, testBookingID,
				service.RatingInput{Stars: 5})

			if !errors.Is(err, tt.wantErr) || store.stored != nil {
				t.Errorf("err = %v, stored %v; want %v and nothing stored", err, store.stored, tt.wantErr)
			}
		})
	}
}

func TestRate_NotFound(t *testing.T) {
	tests := []struct{ name, passengerID, bookingID string }{
		{"not a UUID", testPassengerID, "not-a-uuid"},
		{"another passenger's booking", "someone-else", testBookingID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeAfterTripStore{booking: ratableBooking()}

			_, err := newAfterTripService(store).Rate(context.Background(), tt.passengerID, tt.bookingID,
				service.RatingInput{Stars: 5})

			if !errors.Is(err, model.ErrBookingNotFound) {
				t.Errorf("err = %v, want ErrBookingNotFound", err)
			}
		})
	}
}

// receiptOf returns a receipt of testPassengerID's booking in status, with a driver.
func receiptOf(status model.BookingStatus, assigned bool) model.Receipt {
	ended := fixedNow.Add(-time.Minute)
	b := model.Booking{ID: testBookingID, PassengerID: testPassengerID, Status: status}
	if status == model.BookingStatusCancelled {
		b.CancelledAt = &ended
	} else {
		b.CompletedAt = &ended
	}
	if assigned {
		at := fixedNow.Add(-time.Hour)
		b.AssignedAt = &at
	}
	plate := "B 1234 XYZ"
	return model.Receipt{Booking: b, Driver: &model.BookingDriver{FullName: "Andi Wijaya", PlateNumber: &plate}}
}

func TestReceipt_CompletedShowsDriver(t *testing.T) {
	store := &fakeAfterTripStore{receipt: receiptOf(model.BookingStatusCompleted, true)}

	got, err := newAfterTripService(store).Receipt(context.Background(), testPassengerID, testBookingID)

	if err != nil || got.Driver == nil {
		t.Errorf("err = %v, driver %v; want the driver", err, got.Driver)
	}
}

func TestReceipt_NotReady(t *testing.T) {
	store := &fakeAfterTripStore{receipt: receiptOf(model.BookingStatusInTrip, true)}

	_, err := newAfterTripService(store).Receipt(context.Background(), testPassengerID, testBookingID)

	if !errors.Is(err, model.ErrReceiptNotReady) {
		t.Errorf("err = %v, want ErrReceiptNotReady", err)
	}
}

func TestReceipt_NotFound(t *testing.T) {
	store := &fakeAfterTripStore{receipt: receiptOf(model.BookingStatusCompleted, true)}
	svc := newAfterTripService(store)

	if _, err := svc.Receipt(context.Background(), testPassengerID, "not-a-uuid"); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("bad ID: err = %v, want ErrBookingNotFound", err)
	}
	if store.calls != 0 {
		t.Errorf("store called %d times for an ID that is not a UUID", store.calls)
	}
	if _, err := svc.Receipt(context.Background(), "someone-else", testBookingID); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("other passenger: err = %v, want ErrBookingNotFound", err)
	}
}

func TestHistory_Defaults(t *testing.T) {
	store := &fakeAfterTripStore{page: model.BookingHistoryPage{Total: 42}}

	got, err := newAfterTripService(store).History(context.Background(), testPassengerID, service.HistoryInput{})

	if err != nil {
		t.Fatalf("History: %v", err)
	}
	want := model.BookingHistoryQuery{PassengerID: testPassengerID, Limit: service.DefaultHistoryLimit, Offset: 0}
	if *store.query != want {
		t.Errorf("query = %+v, want %+v", *store.query, want)
	}
	if got.Page != 1 || got.Limit != service.DefaultHistoryLimit || got.Total != 42 {
		t.Errorf("history = %+v, want page 1, limit 20, total 42", got)
	}
}

func TestHistory_PageLimitAndStatus(t *testing.T) {
	store := &fakeAfterTripStore{}
	status := "completed"

	got, err := newAfterTripService(store).History(context.Background(), testPassengerID,
		service.HistoryInput{Page: intPtr(3), Limit: intPtr(service.MaxHistoryLimit), Status: &status})

	if err != nil {
		t.Fatalf("History: %v", err)
	}
	q := store.query
	if q.Limit != 50 || q.Offset != 100 || q.Status == nil || *q.Status != model.BookingStatusCompleted {
		t.Errorf("query = %+v, want limit 50, offset 100, status completed", *q)
	}
	if got.Page != 3 || got.Limit != 50 {
		t.Errorf("history = %+v, want page 3, limit 50", got)
	}
}

func TestHistory_InvalidInput(t *testing.T) {
	bad, upper := "done", "COMPLETED"
	tests := []struct {
		name string
		in   service.HistoryInput
	}{
		{"page 0", service.HistoryInput{Page: intPtr(0)}},
		{"negative page", service.HistoryInput{Page: intPtr(-1)}},
		{"page that would overflow the offset", service.HistoryInput{Page: intPtr(1 << 40)}},
		{"limit 0", service.HistoryInput{Limit: intPtr(0)}},
		{"limit 51", service.HistoryInput{Limit: intPtr(service.MaxHistoryLimit + 1)}},
		{"unknown status", service.HistoryInput{Status: &bad}},
		{"status in upper case", service.HistoryInput{Status: &upper}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeAfterTripStore{}

			_, err := newAfterTripService(store).History(context.Background(), testPassengerID, tt.in)

			if !errors.Is(err, model.ErrInvalidInput) || store.calls != 0 {
				t.Errorf("err = %v, store calls %d; want ErrInvalidInput and no store call", err, store.calls)
			}
		})
	}
}

func TestHistory_StoreError(t *testing.T) {
	boom := errors.New("db down")
	store := &fakeAfterTripStore{storeErr: boom}

	_, err := newAfterTripService(store).History(context.Background(), testPassengerID, service.HistoryInput{})

	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the store error", err)
	}
}

// TestReceipt_WithoutEndTimeIsAnError: a receipt must carry a date; a completed booking without
// completed_at is broken data, reported as an internal error rather than an empty date.
func TestReceipt_WithoutEndTimeIsAnError(t *testing.T) {
	r := receiptOf(model.BookingStatusCompleted, true)
	r.Booking.CompletedAt = nil
	store := &fakeAfterTripStore{receipt: r}

	_, err := newAfterTripService(store).Receipt(context.Background(), testPassengerID, testBookingID)

	if err == nil || errors.Is(err, model.ErrReceiptNotReady) || errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("err = %v, want an internal error", err)
	}
}

func TestRate_RejectsControlAndBidiCharacters(t *testing.T) {
	for _, comment := range []string{"nul\x00byte", "bell\a", "tab\tstop", "c1" + string(rune(0x85)) + "x", "spoof" + string(rune(0x202E)) + "txt", "iso" + string(rune(0x2066)) + "late"} {
		t.Run(strings.ToValidUTF8(comment, "?"), func(t *testing.T) {
			store := &fakeAfterTripStore{booking: ratableBooking()}

			_, err := newAfterTripService(store).Rate(context.Background(), testPassengerID, testBookingID,
				service.RatingInput{Stars: 4, Comment: &comment})

			if !errors.Is(err, model.ErrInvalidInput) || store.calls != 0 {
				t.Errorf("err = %v, store calls %d; want ErrInvalidInput and no store call", err, store.calls)
			}
		})
	}
}

func TestRate_AllowsLineBreaksAndEmoji(t *testing.T) {
	comment := "Great driver 👍\nVery polite"
	store := &fakeAfterTripStore{booking: ratableBooking()}

	_, err := newAfterTripService(store).Rate(context.Background(), testPassengerID, testBookingID,
		service.RatingInput{Stars: 5, Comment: &comment})

	if err != nil || store.stored == nil || *store.stored.Comment != comment {
		t.Errorf("err = %v; want the comment stored as sent", err)
	}
}
