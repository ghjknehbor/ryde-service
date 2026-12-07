package passenger_test

import (
	"net/http"
	"testing"
	"time"

	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const bookingDetailURL = bookingsPath + "/" + bookingID

// assignedDetail is an assigned booking with every optional field set, times at 16:00 WIB.
func assignedDetail() model.BookingDetail {
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	method, rating, photo, plate, eta := model.MatchMethodManual, 4.8, "https://storage.ryde.example/d/3f1b.jpg", "B 1234 XYZ", 4
	placeID, label, note := "ChIJ_example_aeon_bsd", "Main Lobby", "near the lobby"
	return model.BookingDetail{
		Booking: model.Booking{
			ID: bookingID, Status: model.BookingStatusAssigned, MatchMethod: &method,
			VehicleType: model.VehicleTypeCar, PassengerCount: 2,
			PickupPlaceID: &placeID, PickupPointLabel: &label, PickupLat: -6.30455, PickupLng: 106.64372, PickupNote: &note,
			DestLat: -6.30121, DestLng: 106.6536, DistanceKM: 12.4, DurationMin: 28,
			FareBase: 8000, FareDistance: 37200, FareTime: 8400, BookingFee: 2000, FareTotal: 55600,
			CreatedAt: at, DriverAcceptedAt: &at, PaidAt: &at, AssignedAt: &at,
		},
		Driver: &model.BookingDriver{ID: driverID, FullName: "Andi Pratama", RatingAvg: &rating, ProfilePhotoURL: &photo,
			VehicleMake: "Toyota", VehicleModel: "Avanza", VehicleColour: "Silver", PlateNumber: &plate, ETAMin: &eta},
	}
}

func TestGetBookingDetail_OK(t *testing.T) {
	uc := &fakeBookings{detail: assignedDetail()}

	rec := ct.DoRequestWithToken(newBookingRouter(uc), http.MethodGet, bookingDetailURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"booking_id":"7c9e6679-7425-40de-944b-e07fc1f90ae7","status":"assigned",`+
		`"matching":{"method":"manual","offer_expires_at":null,"last_result":null},"vehicle_type":"car","passenger_count":2,`+
		`"pickup":{"place_id":"ChIJ_example_aeon_bsd","entrance_id":null,"label":"Main Lobby","lat":-6.30455,"lng":106.64372,"note":"near the lobby"},`+
		`"destination":{"place_id":null,"label":null,"lat":-6.30121,"lng":106.6536},`+
		`"route":{"distance_km":12.4,"duration_min":28},`+
		`"fare":{"base":8000,"distance":37200,"time":8400,"booking_fee":2000,"total":55600},`+
		`"driver":{"driver_id":"3f1b2c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d","first_name":"Andi","rating":4.8,`+
		`"profile_photo_url":"https://storage.ryde.example/d/3f1b.jpg","eta_min":4,`+
		`"vehicle":{"make":"Toyota","model":"Avanza","colour":"Silver","plate_number":"B 1234 XYZ"}},`+
		`"payment_due_by":null,"timestamps":{"created_at":"2026-11-30T16:00:00+07:00",`+
		`"driver_accepted_at":"2026-11-30T16:00:00+07:00","paid_at":"2026-11-30T16:00:00+07:00",`+
		`"assigned_at":"2026-11-30T16:00:00+07:00","arrived_at":null,"started_at":null,"completed_at":null,"cancelled_at":null}}`)
	if uc.passengerID != testUserID || uc.bookingID != bookingID {
		t.Errorf("use case got %s, %s; want the caller and the path booking", uc.passengerID, uc.bookingID)
	}
}

func TestGetBookingDetail_NoDriverIsNull(t *testing.T) {
	detail := assignedDetail()
	detail.Booking.Status, detail.Driver = model.BookingStatusDraft, nil

	rec := ct.DoRequestWithToken(newBookingRouter(&fakeBookings{detail: detail}), http.MethodGet, bookingDetailURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"driver":null`)
}

func TestGetBookingDetail_Errors(t *testing.T) {
	for _, tt := range []struct {
		name       string
		token      string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not found", validAccess, model.ErrBookingNotFound, http.StatusNotFound, "BOOKING_NOT_FOUND"},
		{"no valid token", "wrong-token", nil, http.StatusUnauthorized, "UNAUTHORIZED"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := ct.DoRequestWithToken(newBookingRouter(&fakeBookings{err: tt.err}), http.MethodGet, bookingDetailURL, "", tt.token)

			ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
		})
	}
}

func TestGetBookingDetail_PendingOfferExpiry(t *testing.T) {
	detail := assignedDetail()
	detail.Booking.Status = model.BookingStatusOffering
	detail.PendingOffer = &model.RideOffer{ExpiresAt: offerExpiry}

	rec := ct.DoRequestWithToken(newBookingRouter(&fakeBookings{detail: detail}), http.MethodGet, bookingDetailURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `"matching":{"method":"manual","offer_expires_at":"2026-11-30T16:03:30+07:00","last_result":null}`)
}
