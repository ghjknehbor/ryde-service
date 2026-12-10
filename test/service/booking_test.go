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

const (
	testPassengerID = "0b0f6f5e-0000-4000-8000-000000000001"
	testBookingID   = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	testDriverID    = "3f1b2c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
)

// contractFare is the placeholder fare setting of the booking contract.
var contractFare = model.FareSetting{ID: "fs-car", VehicleType: model.VehicleTypeCar, BaseFare: 8000, PerKM: 3000,
	PerMin: 300, MinFare: 10000, BookingFee: 2000}

// contractRoute is the route of the contract example (12.4 km, 28 min).
var contractRoute = model.Route{DistanceKM: 12.4, DurationMin: 28, Polyline: "rfme@cwpjS"}

// fakeRoutes is a service.RoutePlanner returning a canned route or error.
type fakeRoutes struct {
	route model.Route
	err   error
	calls int
}

func (f *fakeRoutes) ComputeRoute(context.Context, model.LatLng, model.LatLng, model.VehicleType) (model.Route, error) {
	f.calls++
	return f.route, f.err
}

// fakeBookingStore is an in-memory service.BookingStore that records what it was asked.
type fakeBookingStore struct {
	booking     model.Booking
	getErr      error
	candidates  []model.NearbyDriver
	matchErr    error
	created     *model.Booking
	search      *model.DriverSearch
	matchStart  *model.MatchStart
	detail      model.BookingDetail // returned by GetBookingDetail to its owner
	detailCalls int                 // how often GetBookingDetail was called
	cancelReq   *model.CancelRequest
	cancelErr   error
}

func (f *fakeBookingStore) CurrentFareSetting(context.Context, model.VehicleType, time.Time) (model.FareSetting, error) {
	return contractFare, nil
}

func (f *fakeBookingStore) CreateDraft(_ context.Context, b model.Booking) (model.Booking, error) {
	b.ID = testBookingID
	f.created = &b
	return b, nil
}

func (f *fakeBookingStore) GetForPassenger(_ context.Context, bookingID, passengerID string) (model.Booking, error) {
	if f.getErr != nil {
		return model.Booking{}, f.getErr
	}
	if bookingID != f.booking.ID || passengerID != f.booking.PassengerID {
		return model.Booking{}, model.ErrBookingNotFound
	}
	return f.booking, nil
}

func (f *fakeBookingStore) NearbyDrivers(_ context.Context, s model.DriverSearch) ([]model.NearbyDriver, error) {
	f.search = &s
	return f.candidates, nil
}

func (f *fakeBookingStore) StartMatch(_ context.Context, m model.MatchStart) (model.OfferPlaced, error) {
	f.matchStart = &m
	if f.matchErr != nil {
		return model.OfferPlaced{}, f.matchErr
	}
	b := f.booking
	b.Status = model.BookingStatusOffering
	b.MatchMethod = &m.Method
	return model.OfferPlaced{Booking: b, Offer: model.RideOffer{ExpiresAt: m.OfferExpiresAt}}, nil
}

// GetBookingDetail returns f.detail to its owner and ErrBookingNotFound to anyone else, like the
// repository. getErr fails it, as it fails GetForPassenger.
func (f *fakeBookingStore) GetBookingDetail(_ context.Context, bookingID, passengerID string) (model.BookingDetail, error) {
	f.detailCalls++
	if f.getErr != nil {
		return model.BookingDetail{}, f.getErr
	}
	if bookingID != f.detail.Booking.ID || passengerID != f.detail.Booking.PassengerID {
		return model.BookingDetail{}, model.ErrBookingNotFound
	}
	return f.detail, nil
}

func (f *fakeBookingStore) Cancel(_ context.Context, req model.CancelRequest) (model.CancelResult, error) {
	f.cancelReq = &req
	if f.cancelErr != nil {
		return model.CancelResult{}, f.cancelErr
	}
	return model.CancelResult{BookingID: req.BookingID, Status: model.BookingStatusCancelled}, nil
}

func draftBooking() model.Booking {
	return model.Booking{ID: testBookingID, PassengerID: testPassengerID, Status: model.BookingStatusDraft,
		VehicleType: model.VehicleTypeCar, PassengerCount: 2, PickupLat: -6.30455, PickupLng: 106.64372}
}

func validCreateInput() service.CreateBookingInput {
	note := "near the lobby"
	return service.CreateBookingInput{
		Pickup:         service.BookingPoint{Lat: -6.30455, Lng: 106.64372, Note: &note},
		Destination:    service.BookingPoint{Lat: -6.30121, Lng: 106.6536},
		VehicleType:    model.VehicleTypeCar,
		PassengerCount: 2,
	}
}

func TestCalculateFare(t *testing.T) {
	tests := []struct {
		name  string
		route model.Route
		want  service.Fare
	}{
		{name: "contract example", route: contractRoute,
			want: service.Fare{Base: 8000, Distance: 37200, Time: 8400, BookingFee: 2000, Total: 55600}},
		{name: "distance rounded to the rupiah", route: model.Route{DistanceKM: 1.23, DurationMin: 5},
			want: service.Fare{Base: 8000, Distance: 3690, Time: 1500, BookingFee: 2000, Total: 15190}},
		{name: "minimum fare tops up the base", route: model.Route{DistanceKM: 0.2, DurationMin: 1},
			want: service.Fare{Base: 9100, Distance: 600, Time: 300, BookingFee: 2000, Total: 12000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := service.CalculateFare(contractFare, tt.route)

			if got != tt.want {
				t.Errorf("CalculateFare() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCreateDraft_StoresRouteFareAndExpiry(t *testing.T) {
	store := &fakeBookingStore{}
	svc := service.NewBookingService(store, &fakeRoutes{route: contractRoute}, newTestClock().Clock())

	draft, err := svc.CreateDraft(context.Background(), testPassengerID, validCreateInput())

	if err != nil {
		t.Fatalf("CreateDraft() error = %v", err)
	}
	b := store.created
	if b.PassengerID != testPassengerID || b.Status != model.BookingStatusDraft || b.FareSettingID != contractFare.ID {
		t.Errorf("stored booking = %+v, want the passenger's draft with the fare setting", b)
	}
	if b.FareTotal != 55600 || b.DistanceKM != 12.4 || b.DurationMin != 28 {
		t.Errorf("fare/route = %d, %v, %d; want 55600, 12.4, 28", b.FareTotal, b.DistanceKM, b.DurationMin)
	}
	if b.ExpiresAt == nil || !b.ExpiresAt.Equal(fixedNow.Add(15*time.Minute)) {
		t.Errorf("ExpiresAt = %v, want created + 15 min", b.ExpiresAt)
	}
	if draft.Route.Polyline != contractRoute.Polyline {
		t.Errorf("Route.Polyline = %q, want the planner's polyline", draft.Route.Polyline)
	}
	if b.RoutePolyline == nil || *b.RoutePolyline != contractRoute.Polyline {
		t.Errorf("stored RoutePolyline = %v, want the planner's polyline for the driver", b.RoutePolyline)
	}
}

func TestCreateDraft_NoPolylineFromPlannerStoresNil(t *testing.T) {
	store := &fakeBookingStore{}
	route := contractRoute
	route.Polyline = ""
	svc := service.NewBookingService(store, &fakeRoutes{route: route}, newTestClock().Clock())

	if _, err := svc.CreateDraft(context.Background(), testPassengerID, validCreateInput()); err != nil {
		t.Fatalf("CreateDraft() error = %v", err)
	}
	if store.created.RoutePolyline != nil {
		t.Errorf("stored RoutePolyline = %q, want nil", *store.created.RoutePolyline)
	}
}

func TestCreateDraft_Errors(t *testing.T) {
	longNote := strings.Repeat("é", 201)
	tests := []struct {
		name      string
		mutate    func(*service.CreateBookingInput)
		routesErr error
		wantErr   error
	}{
		{name: "car with 7 passengers", mutate: func(in *service.CreateBookingInput) { in.PassengerCount = 7 },
			wantErr: model.ErrTooManyPassengers},
		{name: "motorbike with 2 passengers", mutate: func(in *service.CreateBookingInput) {
			in.VehicleType, in.PassengerCount = model.VehicleTypeMotorbike, 2
		}, wantErr: model.ErrTooManyPassengers},
		{name: "zero passengers", mutate: func(in *service.CreateBookingInput) { in.PassengerCount = 0 },
			wantErr: model.ErrInvalidInput},
		{name: "unknown vehicle type", mutate: func(in *service.CreateBookingInput) { in.VehicleType = "bus" },
			wantErr: model.ErrInvalidInput},
		{name: "latitude out of range", mutate: func(in *service.CreateBookingInput) { in.Destination.Lat = 91 },
			wantErr: model.ErrInvalidInput},
		{name: "note over 200 characters", mutate: func(in *service.CreateBookingInput) { in.Pickup.Note = &longNote },
			wantErr: model.ErrInvalidInput},
		{name: "no route", routesErr: model.ErrNoRoute, wantErr: model.ErrNoRoute},
		{name: "maps down", routesErr: model.ErrMapsUnavailable, wantErr: model.ErrMapsUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validCreateInput()
			if tt.mutate != nil {
				tt.mutate(&in)
			}
			store := &fakeBookingStore{}
			svc := service.NewBookingService(store, &fakeRoutes{route: contractRoute, err: tt.routesErr}, newTestClock().Clock())

			_, err := svc.CreateDraft(context.Background(), testPassengerID, in)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("CreateDraft() error = %v, want %v", err, tt.wantErr)
			}
			if store.created != nil {
				t.Error("a booking was stored despite the error")
			}
		})
	}
}

func TestCreateDraft_MotorbikeWithOnePassenger(t *testing.T) {
	in := validCreateInput()
	in.VehicleType, in.PassengerCount = model.VehicleTypeMotorbike, 1
	svc := service.NewBookingService(&fakeBookingStore{}, &fakeRoutes{route: contractRoute}, newTestClock().Clock())

	if _, err := svc.CreateDraft(context.Background(), testPassengerID, in); err != nil {
		t.Errorf("CreateDraft() error = %v, want nil", err)
	}
}

func TestWithinSmallestRadius(t *testing.T) {
	driver := func(id string, km float64) model.NearbyDriver { return model.NearbyDriver{ID: id, DistanceKM: km} }
	tests := []struct {
		name       string
		candidates []model.NearbyDriver
		wantRadius int
		wantIDs    []string
	}{
		{name: "nobody within 5 km", wantRadius: 5, wantIDs: []string{}},
		{name: "nearest at 0.4 km uses 1 km", candidates: []model.NearbyDriver{driver("a", 0.4), driver("b", 0.9), driver("c", 1.5)},
			wantRadius: 1, wantIDs: []string{"a", "b"}},
		{name: "nearest at 1.2 km widens to 2 km", candidates: []model.NearbyDriver{driver("a", 1.2), driver("b", 2.0), driver("c", 2.1)},
			wantRadius: 2, wantIDs: []string{"a", "b"}},
		{name: "nearest at 4.7 km widens to 5 km", candidates: []model.NearbyDriver{driver("a", 4.7)},
			wantRadius: 5, wantIDs: []string{"a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := service.WithinSmallestRadius(tt.candidates)

			ids := make([]string, 0, len(got.Drivers))
			for _, d := range got.Drivers {
				ids = append(ids, d.ID)
			}
			if got.RadiusKM != tt.wantRadius || strings.Join(ids, ",") != strings.Join(tt.wantIDs, ",") || got.Drivers == nil {
				t.Errorf("WithinSmallestRadius() = %d km %v, want %d km %v (non-nil)", got.RadiusKM, ids, tt.wantRadius, tt.wantIDs)
			}
		})
	}
}

func TestNearbyDrivers_SearchesForTheBooking(t *testing.T) {
	store := &fakeBookingStore{booking: draftBooking(), candidates: []model.NearbyDriver{{ID: testDriverID, DistanceKM: 0.8}}}
	svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())

	got, err := svc.NearbyDrivers(context.Background(), testPassengerID, testBookingID)

	if err != nil || got.RadiusKM != 1 || len(got.Drivers) != 1 {
		t.Fatalf("NearbyDrivers() = %+v, %v; want 1 driver within 1 km", got, err)
	}
	s := store.search
	if s.BookingID != testBookingID || s.VehicleType != model.VehicleTypeCar || s.PassengerCount != 2 ||
		s.MaxRadiusKM != 5 || s.Limit != 10 || s.DriverID != nil || s.SpeedKMH != service.AverageSpeedKMH(model.VehicleTypeCar) {
		t.Errorf("search = %+v, want the booking's car search, 5 km, 10 drivers", s)
	}
	if !s.SeenSince.Equal(fixedNow.Add(-2 * time.Minute)) {
		t.Errorf("SeenSince = %v, want now - 2 min", s.SeenSince)
	}
}

func TestBookingAccessErrors(t *testing.T) {
	notDraft := draftBooking()
	notDraft.Status = model.BookingStatusOffering
	expired := draftBooking()
	expiredAt := fixedNow // 15 min after creation is now: the draft has just expired
	expired.ExpiresAt = &expiredAt
	tests := []struct {
		name      string
		booking   model.Booking
		bookingID string
		wantErr   error
	}{
		{name: "not a uuid", booking: draftBooking(), bookingID: "abc", wantErr: model.ErrBookingNotFound},
		{name: "another passenger's booking", booking: model.Booking{ID: testBookingID, PassengerID: "other"},
			bookingID: testBookingID, wantErr: model.ErrBookingNotFound},
		{name: "not a draft", booking: notDraft, bookingID: testBookingID, wantErr: model.ErrInvalidStatus},
		{name: "draft past its expiry", booking: expired, bookingID: testBookingID, wantErr: model.ErrInvalidStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeBookingStore{booking: tt.booking}
			svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())

			_, nearbyErr := svc.NearbyDrivers(context.Background(), testPassengerID, tt.bookingID)
			_, matchErr := svc.Match(context.Background(), testPassengerID, tt.bookingID,
				service.MatchInput{Mode: model.MatchMethodAutomatic})

			if !errors.Is(nearbyErr, tt.wantErr) || !errors.Is(matchErr, tt.wantErr) {
				t.Errorf("errors = %v, %v; want %v", nearbyErr, matchErr, tt.wantErr)
			}
			if store.matchStart != nil {
				t.Error("matching started despite the error")
			}
		})
	}
}

func TestMatch_Manual(t *testing.T) {
	store := &fakeBookingStore{booking: draftBooking()}
	svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())
	driverID := testDriverID

	placed, err := svc.Match(context.Background(), testPassengerID, testBookingID,
		service.MatchInput{Mode: model.MatchMethodManual, DriverID: &driverID})

	if err != nil || placed.Booking.Status != model.BookingStatusOffering {
		t.Fatalf("Match() = %+v, %v; want offering", placed, err)
	}
	m := store.matchStart
	if m.Method != model.MatchMethodManual || m.Search.DriverID == nil || *m.Search.DriverID != testDriverID {
		t.Errorf("match start = %+v, want manual for the picked driver", m)
	}
	if !m.OfferExpiresAt.Equal(fixedNow.Add(60*time.Second)) || m.PassengerID != testPassengerID {
		t.Errorf("OfferExpiresAt, PassengerID = %v, %s; want now + 60 s and the caller", m.OfferExpiresAt, m.PassengerID)
	}
}

func TestMatch_AutomaticIgnoresDriverID(t *testing.T) {
	store := &fakeBookingStore{booking: draftBooking()}
	svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())
	driverID := testDriverID

	_, err := svc.Match(context.Background(), testPassengerID, testBookingID,
		service.MatchInput{Mode: model.MatchMethodAutomatic, DriverID: &driverID})

	if err != nil || store.matchStart.Search.DriverID != nil || store.matchStart.Method != model.MatchMethodAutomatic {
		t.Errorf("Match() error = %v, search driver = %v; want automatic over every driver", err, store.matchStart)
	}
}

func TestMatch_InputAndStoreErrors(t *testing.T) {
	badID := "not-a-uuid"
	tests := []struct {
		name     string
		in       service.MatchInput
		matchErr error
		wantErr  error
	}{
		{name: "manual without driver", in: service.MatchInput{Mode: model.MatchMethodManual}, wantErr: model.ErrInvalidInput},
		{name: "manual with bad driver id", in: service.MatchInput{Mode: model.MatchMethodManual, DriverID: &badID},
			wantErr: model.ErrInvalidInput},
		{name: "unknown mode", in: service.MatchInput{Mode: "random"}, wantErr: model.ErrInvalidInput},
		{name: "driver taken", in: service.MatchInput{Mode: model.MatchMethodAutomatic}, matchErr: model.ErrDriverUnavailable,
			wantErr: model.ErrDriverUnavailable},
		{name: "nobody nearby", in: service.MatchInput{Mode: model.MatchMethodAutomatic}, matchErr: model.ErrNoDriverAvailable,
			wantErr: model.ErrNoDriverAvailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeBookingStore{booking: draftBooking(), matchErr: tt.matchErr}
			svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())

			_, err := svc.Match(context.Background(), testPassengerID, testBookingID, tt.in)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Match() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestDriverSearchFor_MotorbikeSpeed(t *testing.T) {
	b := draftBooking()
	b.VehicleType = model.VehicleTypeMotorbike

	s := service.DriverSearchFor(b, fixedNow)

	if s.SpeedKMH != 25 || s.Pickup.Lat != b.PickupLat || s.Limit != 1 {
		t.Errorf("DriverSearchFor() = %+v, want motorbike speed 25, the pickup and limit 1", s)
	}
}

func TestCancel_Reasons(t *testing.T) {
	empty, unsafe, changed := "", "unsafe_situation", "passenger_changed_mind"
	tests := []struct {
		name   string
		reason *string
		want   model.CancelReason
	}{
		{name: "missing means changed mind", reason: nil, want: model.CancelReasonPassengerChangedMind},
		{name: "empty means changed mind", reason: &empty, want: model.CancelReasonPassengerChangedMind},
		{name: "changed mind", reason: &changed, want: model.CancelReasonPassengerChangedMind},
		{name: "unsafe situation", reason: &unsafe, want: model.CancelReasonUnsafeSituation},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeBookingStore{}
			clock := newTestClock()
			svc := service.NewBookingService(store, &fakeRoutes{}, clock.Clock())

			got, err := svc.Cancel(context.Background(), testPassengerID, testBookingID, tt.reason)

			if err != nil || got.Status != model.BookingStatusCancelled {
				t.Fatalf("Cancel() = %+v, %v; want cancelled, nil", got, err)
			}
			want := model.CancelRequest{BookingID: testBookingID, PassengerID: testPassengerID, Reason: tt.want, Now: clock.Now()}
			if *store.cancelReq != want {
				t.Errorf("store got %+v, want %+v", *store.cancelReq, want)
			}
		})
	}
}

func TestCancel_Errors(t *testing.T) {
	driverReason, unknown := string(model.CancelReasonPassengerNoShow), "bored"
	tests := []struct {
		name      string
		bookingID string
		reason    *string
		storeErr  error
		wantErr   error
		wantStore bool
	}{
		{name: "booking ID not a UUID", bookingID: "42", wantErr: model.ErrBookingNotFound},
		{name: "driver-only reason", bookingID: testBookingID, reason: &driverReason, wantErr: model.ErrInvalidInput},
		{name: "unknown reason", bookingID: testBookingID, reason: &unknown, wantErr: model.ErrInvalidInput},
		{name: "trip started", bookingID: testBookingID, storeErr: model.ErrCannotCancelInTrip,
			wantErr: model.ErrCannotCancelInTrip, wantStore: true},
		{name: "already ended", bookingID: testBookingID, storeErr: model.ErrInvalidStatus,
			wantErr: model.ErrInvalidStatus, wantStore: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeBookingStore{cancelErr: tt.storeErr}
			svc := service.NewBookingService(store, &fakeRoutes{}, newTestClock().Clock())

			_, err := svc.Cancel(context.Background(), testPassengerID, tt.bookingID, tt.reason)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Cancel() error = %v, want %v", err, tt.wantErr)
			}
			if asked := store.cancelReq != nil; asked != tt.wantStore {
				t.Errorf("store asked = %v, want %v", asked, tt.wantStore)
			}
		})
	}
}
