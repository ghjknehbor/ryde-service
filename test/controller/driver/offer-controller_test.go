package driver_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/driver"
	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const (
	currentOfferURL   = ct.APIPrefix + "/drivers/me/offers/current"
	acceptOfferURL    = ct.APIPrefix + "/ride-offers/" + contractOfferID + "/accept"
	rejectOfferURL    = ct.APIPrefix + "/ride-offers/" + contractOfferID + "/reject"
	contractBookingID = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
)

// fakeOffers is a driver.OfferUseCase returning canned values or err and recording what it got.
type fakeOffers struct {
	current  *model.DriverOffer
	answer   model.OfferAnswer
	err      error
	calls    int
	driverID string
	offerID  string
	reason   *string
}

func (f *fakeOffers) Current(_ context.Context, driverID string) (*model.DriverOffer, error) {
	f.calls++
	f.driverID = driverID
	return f.current, f.err
}

func (f *fakeOffers) Accept(_ context.Context, driverID, offerID string) (model.OfferAnswer, error) {
	f.calls++
	f.driverID, f.offerID = driverID, offerID
	return f.answer, f.err
}

func (f *fakeOffers) Reject(_ context.Context, driverID, offerID string, reason *string) (model.OfferAnswer, error) {
	f.calls++
	f.driverID, f.offerID, f.reason = driverID, offerID, reason
	return f.answer, f.err
}

func newOfferRouter(uc driver.OfferUseCase) *gin.Engine {
	router := ct.NewRouter()
	driver.NewOfferController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

// contractOffer is the RideOfferDto example of driver_trip.yaml as the service returns it.
func contractOffer() *model.DriverOffer {
	eta, label, dest, rating := 4, "Main Lobby", "ICE BSD Hall 5", 4.7
	automatic := model.MatchMethodAutomatic
	return &model.DriverOffer{
		Offer: model.RideOffer{ID: contractOfferID, BookingID: contractBookingID, Status: model.OfferStatusPending,
			ETAToPickupMin: &eta, ExpiresAt: *utcAt(9, 3, 30)},
		Booking: model.Booking{ID: contractBookingID, MatchMethod: &automatic, PassengerCount: 2,
			PickupPointLabel: &label, PickupLat: -6.30455, PickupLng: 106.64372,
			DestLabel: &dest, DestLat: -6.30121, DestLng: 106.6536, DistanceKM: 12.4, DurationMin: 28, FareTotal: 55600},
		Passenger: model.OfferPassenger{FullName: "Budi Santoso", RatingAvg: &rating},
	}
}

func TestOfferRoutes_NeedTheAccessToken(t *testing.T) {
	for _, r := range []struct{ method, url string }{
		{http.MethodGet, currentOfferURL},
		{http.MethodPost, acceptOfferURL},
		{http.MethodPost, rejectOfferURL},
	} {
		t.Run(r.method+" "+r.url, func(t *testing.T) {
			uc := &fakeOffers{}

			rec := ct.DoRequestWithToken(newOfferRouter(uc), r.method, r.url, "", "wrong-token")

			ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
			if uc.calls != 0 {
				t.Errorf("use case called %d times without a valid token", uc.calls)
			}
		})
	}
}

func TestGetCurrentOffer_OK(t *testing.T) {
	uc := &fakeOffers{current: contractOffer()}

	rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodGet, currentOfferURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"offer_id":"`+contractOfferID+`","booking_id":"`+contractBookingID+`",`+
		`"status":"pending","match_method":"automatic","expires_at":"2026-11-30T16:03:30+07:00","eta_to_pickup_min":4,`+
		`"pickup":{"label":"Main Lobby","place_name":null,"lat":-6.30455,"lng":106.64372,"photo_url":null,"photo_attribution":null,"note":null},`+
		`"destination":{"label":"ICE BSD Hall 5","lat":-6.30121,"lng":106.6536},`+
		`"route":{"distance_km":12.4,"duration_min":28},`+
		`"passenger":{"first_name":"Budi","rating":4.7,"passenger_count":2},"fare_total":55600}`)
	if uc.driverID != ct.TestUserID {
		t.Errorf("use case got driver %q, want the token's driver", uc.driverID)
	}
}

func TestGetCurrentOffer_NoneIsNoContent(t *testing.T) {
	rec := ct.DoRequestWithToken(newOfferRouter(&fakeOffers{}), http.MethodGet, currentOfferURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusNoContent, "")
	if rec.Body.Len() != 0 {
		t.Errorf("body = %q, want none", rec.Body)
	}
}

func TestPostAccept_AwaitingPayment(t *testing.T) {
	uc := &fakeOffers{answer: model.OfferAnswer{OfferID: contractOfferID, BookingID: contractBookingID,
		Status: model.OfferStatusAccepted, DriverAvailability: model.DriverAvailabilityAwaitingPayment, PaymentDueBy: utcAt(9, 6, 0)}}

	rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodPost, acceptOfferURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"offer_id":"`+contractOfferID+`","status":"accepted","booking_id":"`+
		contractBookingID+`","driver_status":"awaiting_payment","payment_due_by":"2026-11-30T16:06:00+07:00"}`)
	if uc.driverID != ct.TestUserID || uc.offerID != contractOfferID {
		t.Errorf("use case got %q, %q; want the token's driver and the path's offer", uc.driverID, uc.offerID)
	}
}

func TestPostAccept_AlreadyPaidIsOnBooking(t *testing.T) {
	uc := &fakeOffers{answer: model.OfferAnswer{OfferID: contractOfferID, BookingID: contractBookingID,
		Status: model.OfferStatusAccepted, DriverAvailability: model.DriverAvailabilityOnBooking}}

	rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodPost, acceptOfferURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"driver_status":"on_booking","payment_due_by":null}`)
}

func TestPostReject_WithReason(t *testing.T) {
	uc := &fakeOffers{answer: model.OfferAnswer{OfferID: contractOfferID, Status: model.OfferStatusRejected,
		DriverAvailability: model.DriverAvailabilityAvailable}}

	rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodPost, rejectOfferURL, `{"reason":"too_far"}`, ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"offer_id":"`+contractOfferID+`","status":"rejected","driver_status":"available"}`)
	if uc.reason == nil || *uc.reason != "too_far" || uc.offerID != contractOfferID || uc.driverID != ct.TestUserID {
		t.Errorf("use case got %q, %q, reason %v; want the token's driver, the path's offer and too_far", uc.driverID, uc.offerID, uc.reason)
	}
}

func TestPostReject_BodyIsOptional(t *testing.T) {
	for _, body := range []string{"", "{}"} {
		t.Run("body "+body, func(t *testing.T) {
			uc := &fakeOffers{answer: model.OfferAnswer{Status: model.OfferStatusRejected}}

			rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodPost, rejectOfferURL, body, ct.ValidAccess)

			ct.AssertResponse(t, rec, http.StatusOK, `"status":"rejected"`)
			if uc.reason != nil {
				t.Errorf("use case got reason %q, want none", *uc.reason)
			}
		})
	}
}

func TestPostReject_InvalidBody(t *testing.T) {
	for name, body := range map[string]string{
		"reason too long":     `{"reason":"` + strings.Repeat("x", 101) + `"}`,
		"reason not a string": `{"reason":5}`,
		"not JSON":            `{reason`,
	} {
		t.Run(name, func(t *testing.T) {
			uc := &fakeOffers{}

			rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodPost, rejectOfferURL, body, ct.ValidAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`)
			if uc.calls != 0 {
				t.Errorf("use case called %d times for an invalid body", uc.calls)
			}
		})
	}
}

func TestOfferAnswers_Errors(t *testing.T) {
	tests := []struct {
		name       string
		useCaseErr error
		wantStatus int
		wantCode   string
	}{
		{"not found", model.ErrOfferNotFound, http.StatusNotFound, "OFFER_NOT_FOUND"},
		{"expired", model.ErrOfferExpired, http.StatusConflict, "OFFER_EXPIRED"},
		{"withdrawn", model.ErrOfferWithdrawn, http.StatusConflict, "OFFER_WITHDRAWN"},
		{"already answered", model.ErrOfferAlreadyAnswered, http.StatusConflict, "OFFER_ALREADY_ANSWERED"},
	}
	for _, tt := range tests {
		for _, url := range []string{acceptOfferURL, rejectOfferURL} {
			t.Run(tt.name+" "+url, func(t *testing.T) {
				uc := &fakeOffers{err: tt.useCaseErr}

				rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodPost, url, "", ct.ValidAccess)

				ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
			})
		}
	}
}

func TestPostAccept_SuspendedDriverIsForbidden(t *testing.T) {
	uc := &fakeOffers{err: model.ErrDriverSuspended}

	rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodPost, acceptOfferURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusForbidden, `"code":"DRIVER_SUSPENDED"`)
}

func TestGetCurrentOffer_StoreFailureIsHidden(t *testing.T) {
	uc := &fakeOffers{err: context.DeadlineExceeded}

	rec := ct.DoRequestWithToken(newOfferRouter(uc), http.MethodGet, currentOfferURL, "", ct.ValidAccess)

	ct.AssertResponse(t, rec, http.StatusInternalServerError, `"code":"INTERNAL_ERROR"`)
}
