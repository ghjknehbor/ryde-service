package passenger_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
	ct "ryde-service/test/controller/controllertest"
)

const (
	ratingURL     = bookingsPath + "/" + bookingID + "/rating"
	receiptURL    = bookingsPath + "/" + bookingID + "/receipt"
	myBookingsURL = ct.APIPrefix + "/me/bookings"
	ratingBody    = `{"stars":5,"comment":"Waited right at the Main Lobby, very easy."}`
)

// fakeAfterTrip is a passenger.AfterTripUseCase returning canned results or err.
type fakeAfterTrip struct {
	rating      model.Rating
	receipt     model.Receipt
	history     service.BookingHistory
	err         error
	calls       int
	passengerID string
	bookingID   string
	ratingIn    service.RatingInput
	historyIn   service.HistoryInput
}

func (f *fakeAfterTrip) Rate(_ context.Context, passengerID, bookingID string, in service.RatingInput) (model.Rating, error) {
	f.calls++
	f.passengerID, f.bookingID, f.ratingIn = passengerID, bookingID, in
	return f.rating, f.err
}

func (f *fakeAfterTrip) Receipt(_ context.Context, passengerID, bookingID string) (model.Receipt, error) {
	f.calls++
	f.passengerID, f.bookingID = passengerID, bookingID
	return f.receipt, f.err
}

func (f *fakeAfterTrip) History(_ context.Context, passengerID string, in service.HistoryInput) (service.BookingHistory, error) {
	f.calls++
	f.passengerID, f.historyIn = passengerID, in
	return f.history, f.err
}

func newAfterTripRouter(uc passenger.AfterTripUseCase) *gin.Engine {
	router := ct.NewRouter()
	passenger.NewAfterTripController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestAfterTrip_RequiresToken(t *testing.T) {
	for _, tt := range []struct{ method, url, body string }{
		{http.MethodPost, ratingURL, ratingBody},
		{http.MethodGet, receiptURL, ""},
		{http.MethodGet, myBookingsURL, ""},
	} {
		t.Run(tt.method+" "+tt.url, func(t *testing.T) {
			uc := &fakeAfterTrip{}

			rec := ct.DoRequestWithToken(newAfterTripRouter(uc), tt.method, tt.url, tt.body, "wrong")

			ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
			if uc.calls != 0 {
				t.Errorf("use case called without a valid token")
			}
		})
	}
}

func TestRate_Created(t *testing.T) {
	created := time.Date(2026, 11, 30, 9, 41, 0, 0, time.UTC)
	uc := &fakeAfterTrip{rating: model.Rating{ID: "c3d4e5f6-7081-4923-a4b5-c6d7e8f90a1b", BookingID: bookingID,
		Stars: 5, CreatedAt: created}}

	rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodPost, ratingURL, ratingBody, validAccess)

	ct.AssertResponse(t, rec, http.StatusCreated, `{"rating_id":"c3d4e5f6-7081-4923-a4b5-c6d7e8f90a1b",`+
		`"booking_id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","stars":5,"created_at":"2026-11-30T16:41:00+07:00"}`)
	if uc.passengerID != testUserID || uc.bookingID != bookingID || uc.ratingIn.Stars != 5 ||
		uc.ratingIn.Comment == nil || *uc.ratingIn.Comment != "Waited right at the Main Lobby, very easy." {
		t.Errorf("use case got %s, %s, %+v; want the caller, the path booking and the body", uc.passengerID,
			uc.bookingID, uc.ratingIn)
	}
}

func TestRate_BodyErrors(t *testing.T) {
	for _, tt := range []struct{ name, body, want string }{
		{"stars missing", `{"comment":"ok"}`, "stars fails required"},
		{"stars not a number", `{"stars":"five"}`, "not valid JSON"},
		{"not JSON", `{`, "not valid JSON"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakeAfterTrip{}

			rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodPost, ratingURL, tt.body, validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, tt.want)
			if uc.calls != 0 {
				t.Errorf("use case called for a bad body")
			}
		})
	}
}

// TestRate_ZeroStarsReachesTheService: 0 is a value, so the service's range check answers it.
func TestRate_ZeroStarsReachesTheService(t *testing.T) {
	uc := &fakeAfterTrip{err: model.ErrInvalidInput}

	rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodPost, ratingURL, `{"stars":0}`, validAccess)

	ct.AssertResponse(t, rec, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`)
	if uc.ratingIn.Stars != 0 || uc.calls != 1 {
		t.Errorf("use case got %+v (%d calls), want stars 0 passed on", uc.ratingIn, uc.calls)
	}
}

func TestRate_DomainErrors(t *testing.T) {
	for _, tt := range []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{model.ErrInvalidInput, http.StatusBadRequest, "VALIDATION_ERROR"},
		{model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{model.ErrBookingNotCompleted, http.StatusConflict, "BOOKING_NOT_COMPLETED"},
		{model.ErrAlreadyRated, http.StatusConflict, "ALREADY_RATED"},
		{model.ErrRatingWindowClosed, http.StatusConflict, "RATING_WINDOW_CLOSED"},
	} {
		t.Run(tt.wantCode, func(t *testing.T) {
			uc := &fakeAfterTrip{err: tt.err}

			rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodPost, ratingURL, ratingBody, validAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
		})
	}
}

// contractReceipt is the example of ReceiptResponseDto in the contract, plus a partial refund.
func contractReceipt() model.Receipt {
	completed := time.Date(2026, 11, 30, 9, 40, 0, 0, time.UTC)
	paidAt := time.Date(2026, 11, 30, 9, 3, 10, 0, time.UTC)
	refundAt := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	pickup, dest, plate, method := "AEON Mall BSD City – Main Lobby", "ICE BSD Hall 5", "B 1234 XYZ", "OVO"
	return model.Receipt{
		Booking: model.Booking{
			ID: bookingID, Status: model.BookingStatusCompleted, PickupPointLabel: &pickup, DestLabel: &dest,
			DistanceKM: 12.4, DurationMin: 28, FareBase: 8000, FareDistance: 37200, FareTime: 8400, BookingFee: 2000,
			FareTotal: 55600, CompletedAt: &completed,
		},
		Driver: &model.BookingDriver{FullName: "Andi Wijaya", VehicleMake: "Toyota", VehicleModel: "Avanza",
			VehicleColour: "Silver", PlateNumber: &plate},
		Payment: &model.Payment{Amount: 55600, Method: &method, PaidAt: &paidAt},
		Refunds: []model.Refund{{Amount: 5600, Status: model.RefundStatusSucceeded, Reason: "passenger_cancel",
			CreatedAt: refundAt}},
	}
}

func TestReceipt_OK(t *testing.T) {
	uc := &fakeAfterTrip{receipt: contractReceipt()}

	rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodGet, receiptURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"7c9e6679-7425-40de-944b-e07fc1f90ae7",`+
		`"date":"2026-11-30","pickup_label":"AEON Mall BSD City – Main Lobby","destination_label":"ICE BSD Hall 5",`+
		`"driver_first_name":"Andi","vehicle":{"make":"Toyota","model":"Avanza","colour":"Silver","plate_number":"B 1234 XYZ"},`+
		`"distance_km":12.4,"duration_min":28,`+
		`"fare":{"base":8000,"distance":37200,"time":8400,"booking_fee":2000,"total":55600},`+
		`"payment":{"method":"OVO","paid_at":"2026-11-30T16:03:10+07:00"},`+
		`"refunds":[{"amount":5600,"status":"succeeded","reason":"passenger_cancel","created_at":"2026-11-30T17:00:00+07:00"}],`+
		`"total_paid":50000}`)
	if uc.passengerID != testUserID || uc.bookingID != bookingID {
		t.Errorf("use case got %s, %s; want the caller and the path booking", uc.passengerID, uc.bookingID)
	}
}

// TestReceipt_WithoutDriverOrPayment: a booking cancelled before assignment and never paid gives
// nulls and an empty refund list, never a missing field.
func TestReceipt_WithoutDriverOrPayment(t *testing.T) {
	cancelled := time.Date(2026, 11, 30, 17, 30, 0, 0, time.UTC) // 00:30 WIB the next day
	uc := &fakeAfterTrip{receipt: model.Receipt{Booking: model.Booking{ID: bookingID,
		Status: model.BookingStatusCancelled, CancelledAt: &cancelled}}}

	rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodGet, receiptURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"date":"2026-12-01","pickup_label":null,"destination_label":null,`+
		`"driver_first_name":null,"vehicle":null`)
	ct.AssertResponse(t, rec, http.StatusOK, `"payment":null,"refunds":[],"total_paid":0}`)
}

func TestReceipt_DomainErrors(t *testing.T) {
	for _, tt := range []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{model.ErrReceiptNotReady, http.StatusConflict, "RECEIPT_NOT_READY"},
	} {
		t.Run(tt.wantCode, func(t *testing.T) {
			uc := &fakeAfterTrip{err: tt.err}

			rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodGet, receiptURL, "", validAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
		})
	}
}

func TestMyBookings_OK(t *testing.T) {
	created := time.Date(2026, 11, 30, 9, 2, 0, 0, time.UTC)
	pickup, dest := "AEON Mall BSD City – Main Lobby", "ICE BSD Hall 5"
	uc := &fakeAfterTrip{history: service.BookingHistory{Page: 2, Limit: 1, Total: 42, Bookings: []model.Booking{{
		ID: bookingID, CreatedAt: created, Status: model.BookingStatusCompleted, PickupPointLabel: &pickup,
		DestLabel: &dest, FareTotal: 55600,
	}}}}

	rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodGet, myBookingsURL+"?page=2&limit=1&status=completed",
		"", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"page":2,"limit":1,"total":42,"items":[{`+
		`"booking_id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","created_at":"2026-11-30T16:02:00+07:00",`+
		`"status":"completed","pickup_label":"AEON Mall BSD City – Main Lobby","destination_label":"ICE BSD Hall 5",`+
		`"fare_total":55600}]}`)
	in := uc.historyIn
	if uc.passengerID != testUserID || in.Page == nil || *in.Page != 2 || in.Limit == nil || *in.Limit != 1 ||
		in.Status == nil || *in.Status != "completed" {
		t.Errorf("use case got %s, %+v; want the caller and the query", uc.passengerID, in)
	}
}

func TestMyBookings_EmptyPageIsAnEmptyList(t *testing.T) {
	uc := &fakeAfterTrip{history: service.BookingHistory{Page: 1, Limit: 20}}

	rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodGet, myBookingsURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"page":1,"limit":20,"total":0,"items":[]}`)
	if uc.historyIn.Page != nil || uc.historyIn.Limit != nil || uc.historyIn.Status != nil {
		t.Errorf("use case got %+v, want no query values (the service applies the defaults)", uc.historyIn)
	}
}

func TestMyBookings_QueryNotANumber(t *testing.T) {
	for _, query := range []string{"?page=abc", "?limit=1.5"} {
		t.Run(query, func(t *testing.T) {
			uc := &fakeAfterTrip{}

			rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodGet, myBookingsURL+query, "", validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, "query parameter has the wrong type")
			if uc.calls != 0 {
				t.Errorf("use case called for a malformed query")
			}
		})
	}
}

func TestMyBookings_InvalidInput(t *testing.T) {
	uc := &fakeAfterTrip{err: model.ErrInvalidInput}

	rec := ct.DoRequestWithToken(newAfterTripRouter(uc), http.MethodGet, myBookingsURL+"?limit=51", "", validAccess)

	ct.AssertResponse(t, rec, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`)
	if !strings.Contains(rec.Body.String(), "invalid input") {
		t.Errorf("body = %s, want the service's message", rec.Body)
	}
}
