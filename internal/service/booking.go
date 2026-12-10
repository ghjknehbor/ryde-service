package service

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"ryde-service/internal/model"
)

// Booking rules from api_contract/passenger/passenger_booking.yaml and the Driver Availability API.
const (
	BookingTTL         = 15 * time.Minute // an unpaid booking expires this long after creation
	OfferTTL           = 60 * time.Second // a driver has this long to answer an offer
	LocationFreshFor   = 2 * time.Minute  // a driver location older than this is not used for matching
	MaxSearchRadiusKM  = 5                // search widens from 1 km up to this
	MinSearchRadiusKM  = 1                // first search radius
	NearbyDriversLimit = 10               // drivers listed for a manual pick

	maxPickupNoteChars = 200
	maxLatitude        = 90
	maxLongitude       = 180

	// Average city speeds for the ETA to the pickup (assumption A4, plan T-7).
	carSpeedKMH       = 20.0
	motorbikeSpeedKMH = 25.0
)

// passengerCancelReasons are the cancel_reason values a passenger may give; the others belong to drivers.
var passengerCancelReasons = []model.CancelReason{model.CancelReasonPassengerChangedMind, model.CancelReasonUnsafeSituation}

// BookingStore is what BookingService needs from the data layer. repository.BookingRepository satisfies it.
type BookingStore interface {
	CurrentFareSetting(ctx context.Context, vehicleType model.VehicleType, now time.Time) (model.FareSetting, error)
	CreateDraft(ctx context.Context, b model.Booking) (model.Booking, error)
	GetForPassenger(ctx context.Context, bookingID, passengerID string) (model.Booking, error)
	NearbyDrivers(ctx context.Context, s model.DriverSearch) ([]model.NearbyDriver, error)
	StartMatch(ctx context.Context, m model.MatchStart) (model.OfferPlaced, error)
	GetBookingDetail(ctx context.Context, bookingID, passengerID string) (model.BookingDetail, error)
	Cancel(ctx context.Context, req model.CancelRequest) (model.CancelResult, error)
}

// RoutePlanner calculates the route between two points. maps.RoutesClient satisfies it.
type RoutePlanner interface {
	ComputeRoute(ctx context.Context, origin, destination model.LatLng, vehicleType model.VehicleType) (model.Route, error)
}

// BookingPoint is a pickup or destination as the passenger chose it.
type BookingPoint struct {
	PlaceID *string
	Label   *string
	Lat     float64
	Lng     float64
	Note    *string // pickup only: hint for the driver
}

// CreateBookingInput is the data for a draft booking. The app never sends a price.
type CreateBookingInput struct {
	Pickup         BookingPoint
	Destination    BookingPoint
	VehicleType    model.VehicleType
	PassengerCount int
}

// DraftBooking is the stored draft plus the calculated route. The route's polyline is also stored
// as Booking.RoutePolyline, for the driver's GET /drivers/me/current-booking.
type DraftBooking struct {
	Booking model.Booking
	Route   model.Route
}

// NearbyDrivers is the manual-mode driver list and the radius it was found in.
type NearbyDrivers struct {
	RadiusKM int
	Drivers  []model.NearbyDriver
}

// MatchInput is how the passenger wants to find a driver.
type MatchInput struct {
	Mode     model.MatchMethod
	DriverID *string // required for manual
}

// Fare is the fare of a booking, whole rupiah. Base+Distance+Time+BookingFee = Total.
type Fare struct {
	Base       int64
	Distance   int64
	Time       int64
	BookingFee int64
	Total      int64
}

// BookingService implements the passenger booking use cases.
type BookingService struct {
	store  BookingStore
	routes RoutePlanner
	now    Clock
}

// NewBookingService returns a BookingService backed by the given store and route planner.
func NewBookingService(store BookingStore, routes RoutePlanner, now Clock) *BookingService {
	return &BookingService{store: store, routes: routes, now: clockOrDefault(now)}
}

// CreateDraft validates the input, calculates route and fare and stores a draft booking that
// expires after BookingTTL. It returns model.ErrInvalidInput, model.ErrTooManyPassengers,
// model.ErrNoRoute or model.ErrMapsUnavailable.
func (s *BookingService) CreateDraft(ctx context.Context, passengerID string, in CreateBookingInput) (DraftBooking, error) {
	if err := validateCreateBooking(in); err != nil {
		return DraftBooking{}, err
	}
	now := s.now()
	route, err := s.routes.ComputeRoute(ctx, model.LatLng{Lat: in.Pickup.Lat, Lng: in.Pickup.Lng},
		model.LatLng{Lat: in.Destination.Lat, Lng: in.Destination.Lng}, in.VehicleType)
	if err != nil {
		return DraftBooking{}, err
	}
	setting, err := s.store.CurrentFareSetting(ctx, in.VehicleType, now)
	if err != nil {
		return DraftBooking{}, err
	}
	fare := CalculateFare(setting, route)
	expiresAt := now.Add(BookingTTL)

	booking, err := s.store.CreateDraft(ctx, model.Booking{
		PassengerID:      passengerID,
		VehicleType:      in.VehicleType,
		PassengerCount:   in.PassengerCount,
		Status:           model.BookingStatusDraft,
		PickupPlaceID:    in.Pickup.PlaceID,
		PickupPointLabel: in.Pickup.Label,
		PickupLat:        in.Pickup.Lat,
		PickupLng:        in.Pickup.Lng,
		PickupNote:       in.Pickup.Note,
		DestPlaceID:      in.Destination.PlaceID,
		DestLabel:        in.Destination.Label,
		DestLat:          in.Destination.Lat,
		DestLng:          in.Destination.Lng,
		DistanceKM:       route.DistanceKM,
		DurationMin:      route.DurationMin,
		RoutePolyline:    routePolyline(route),
		FareSettingID:    setting.ID,
		FareBase:         fare.Base,
		FareDistance:     fare.Distance,
		FareTime:         fare.Time,
		BookingFee:       fare.BookingFee,
		FareTotal:        fare.Total,
		ExpiresAt:        &expiresAt,
		CreatedAt:        now,
	})
	if err != nil {
		return DraftBooking{}, err
	}
	return DraftBooking{Booking: booking, Route: route}, nil
}

// routePolyline is the route's encoded polyline to store, or nil when the maps provider sent none.
func routePolyline(route model.Route) *string {
	if route.Polyline == "" {
		return nil
	}
	return &route.Polyline
}

// CalculateFare applies a fare setting to a route:
// distance = round(per_km x km), time = per_min x minutes, ride = max(base+distance+time, min_fare),
// total = ride + booking fee. When the minimum fare applies, the top-up is added to Base so the
// parts still add up to Total.
func CalculateFare(setting model.FareSetting, route model.Route) Fare {
	fare := Fare{
		Base:       setting.BaseFare,
		Distance:   int64(math.Round(float64(setting.PerKM) * route.DistanceKM)),
		Time:       setting.PerMin * int64(route.DurationMin),
		BookingFee: setting.BookingFee,
	}
	if ride := fare.Base + fare.Distance + fare.Time; ride < setting.MinFare {
		fare.Base += setting.MinFare - ride
	}
	fare.Total = fare.Base + fare.Distance + fare.Time + fare.BookingFee
	return fare
}

// NearbyDrivers lists up to NearbyDriversLimit eligible drivers for a draft booking of the
// passenger, from the smallest whole-km radius (1 to 5) that holds any driver, shortest ETA first.
// No driver within 5 km gives radius 5 and an empty list.
func (s *BookingService) NearbyDrivers(ctx context.Context, passengerID, bookingID string) (NearbyDrivers, error) {
	now := s.now()
	booking, err := s.draftOf(ctx, passengerID, bookingID, now)
	if err != nil {
		return NearbyDrivers{}, err
	}
	search := DriverSearchFor(booking, now)
	search.Limit = NearbyDriversLimit
	candidates, err := s.store.NearbyDrivers(ctx, search)
	if err != nil {
		return NearbyDrivers{}, err
	}
	return WithinSmallestRadius(candidates), nil
}

// Match starts matching a draft booking and moves it to offering. Manual mode offers it to the
// picked driver only; automatic mode to the nearest eligible driver. It returns
// model.ErrDriverUnavailable when the manual pick is no longer eligible, and
// model.ErrNoDriverAvailable when automatic mode finds nobody (the booking is then no_driver).
func (s *BookingService) Match(ctx context.Context, passengerID, bookingID string, in MatchInput) (model.OfferPlaced, error) {
	if err := validateMatch(in); err != nil {
		return model.OfferPlaced{}, err
	}
	now := s.now()
	booking, err := s.draftOf(ctx, passengerID, bookingID, now)
	if err != nil {
		return model.OfferPlaced{}, err
	}
	search := DriverSearchFor(booking, now)
	if in.Mode == model.MatchMethodManual {
		search.DriverID = in.DriverID
	}
	return s.store.StartMatch(ctx, model.MatchStart{
		PassengerID:    passengerID,
		Method:         in.Mode,
		Search:         search,
		Now:            now,
		OfferExpiresAt: now.Add(OfferTTL),
	})
}

// BookingDetail returns the passenger's booking with its pending offer and the driver the passenger
// may see (visibleToPassenger). A booking ID that is not a UUID, an unknown booking and another
// passenger's booking all give model.ErrBookingNotFound.
func (s *BookingService) BookingDetail(ctx context.Context, passengerID, bookingID string) (model.BookingDetail, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.BookingDetail{}, err
	}
	detail, err := s.store.GetBookingDetail(ctx, bookingID, passengerID)
	if err != nil {
		return model.BookingDetail{}, err
	}
	return visibleToPassenger(detail), nil
}

// Cancel cancels the passenger's booking at any status before the trip starts. reason is optional:
// missing or empty means passenger_changed_mind; a passenger may only give the reasons in
// passengerCancelReasons. It returns model.ErrInvalidInput for another reason,
// model.ErrBookingNotFound, model.ErrCannotCancelInTrip and model.ErrInvalidStatus.
func (s *BookingService) Cancel(ctx context.Context, passengerID, bookingID string, reason *string) (model.CancelResult, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.CancelResult{}, err
	}
	cancelReason, err := passengerCancelReason(reason)
	if err != nil {
		return model.CancelResult{}, err
	}
	return s.store.Cancel(ctx, model.CancelRequest{
		BookingID:   bookingID,
		PassengerID: passengerID,
		Reason:      cancelReason,
		Now:         s.now(),
	})
}

func passengerCancelReason(reason *string) (model.CancelReason, error) {
	if reason == nil || *reason == "" {
		return model.CancelReasonPassengerChangedMind, nil
	}
	r := model.CancelReason(*reason)
	if !slices.Contains(passengerCancelReasons, r) {
		allowed := make([]string, len(passengerCancelReasons))
		for i, a := range passengerCancelReasons {
			allowed[i] = string(a)
		}
		return "", fmt.Errorf("%w: reason must be one of %s", model.ErrInvalidInput, strings.Join(allowed, ", "))
	}
	return r, nil
}

// visibleToPassenger removes what the passenger may not see yet: the driver (showsDriver) and,
// before assignment, the plate (showsPlate). It works on copies, never on the store's values.
func visibleToPassenger(d model.BookingDetail) model.BookingDetail {
	if d.Driver == nil {
		return d
	}
	if !showsDriver(d.Booking) {
		d.Driver = nil
		return d
	}
	if !showsPlate(d.Booking.Status) {
		driver := *d.Driver // copy, so the store's value is not changed
		driver.PlateNumber = nil
		d.Driver = &driver
	}
	return d
}

// showsDriver: in offering, only the driver the passenger picked (manual); from driver_accepted
// to completed, the accepted driver; otherwise nobody.
func showsDriver(b model.Booking) bool {
	switch b.Status {
	case model.BookingStatusOffering:
		return b.MatchMethod != nil && *b.MatchMethod == model.MatchMethodManual
	case model.BookingStatusDriverAccepted, model.BookingStatusAssigned, model.BookingStatusArrived,
		model.BookingStatusInTrip, model.BookingStatusCompleted:
		return true
	}
	return false
}

// showsPlate: the plate number is shown from assigned on (contract: null until assigned).
func showsPlate(status model.BookingStatus) bool {
	switch status {
	case model.BookingStatusAssigned, model.BookingStatusArrived, model.BookingStatusInTrip,
		model.BookingStatusCompleted:
		return true
	}
	return false
}

// draftOf returns the passenger's booking if it is a draft that has not expired. A booking ID
// that is not a UUID cannot exist, so it is reported as not found without a query. An expired
// draft is refused even while no job has set it to expired yet (README gap G-9).
func (s *BookingService) draftOf(ctx context.Context, passengerID, bookingID string, now time.Time) (model.Booking, error) {
	if err := checkBookingID(bookingID); err != nil {
		return model.Booking{}, err
	}
	booking, err := s.store.GetForPassenger(ctx, bookingID, passengerID)
	if err != nil {
		return model.Booking{}, err
	}
	if booking.Status != model.BookingStatusDraft || booking.Expired(now) {
		return model.Booking{}, model.ErrInvalidStatus
	}
	return booking, nil
}

// checkBookingID reports a booking ID that is not a UUID as model.ErrBookingNotFound: such a booking
// cannot exist, so the store is not asked.
func checkBookingID(bookingID string) error {
	if uuid.Validate(bookingID) != nil {
		return model.ErrBookingNotFound
	}
	return nil
}

// DriverSearchFor is the eligibility search for a booking at now, up to MaxSearchRadiusKM.
// Shared by the passenger's match and the offer expiry worker.
func DriverSearchFor(b model.Booking, now time.Time) model.DriverSearch {
	return model.DriverSearch{
		BookingID:      b.ID,
		VehicleType:    b.VehicleType,
		PassengerCount: b.PassengerCount,
		Pickup:         model.LatLng{Lat: b.PickupLat, Lng: b.PickupLng},
		MaxRadiusKM:    MaxSearchRadiusKM,
		SeenSince:      now.Add(-LocationFreshFor),
		SpeedKMH:       AverageSpeedKMH(b.VehicleType),
		Limit:          1,
	}
}

// AverageSpeedKMH is the assumed city speed of a vehicle type, for ETAs.
func AverageSpeedKMH(vehicleType model.VehicleType) float64 {
	if vehicleType == model.VehicleTypeMotorbike {
		return motorbikeSpeedKMH
	}
	return carSpeedKMH
}

// WithinSmallestRadius applies the 1 km widening to candidates sorted by distance: the radius
// is the smallest whole km (at least 1) that holds the nearest driver, and only drivers inside
// it are kept. No candidates gives the full radius and an empty list.
func WithinSmallestRadius(candidates []model.NearbyDriver) NearbyDrivers {
	if len(candidates) == 0 {
		return NearbyDrivers{RadiusKM: MaxSearchRadiusKM, Drivers: []model.NearbyDriver{}}
	}
	radius := min(max(int(math.Ceil(candidates[0].DistanceKM)), MinSearchRadiusKM), MaxSearchRadiusKM)
	kept := make([]model.NearbyDriver, 0, len(candidates))
	for _, d := range candidates {
		if d.DistanceKM <= float64(radius) {
			kept = append(kept, d)
		}
	}
	return NearbyDrivers{RadiusKM: radius, Drivers: kept}
}

func validateCreateBooking(in CreateBookingInput) error {
	maxSeats, ok := model.MaxSeats(in.VehicleType)
	if !ok {
		return fmt.Errorf("%w: vehicle_type must be car or motorbike", model.ErrInvalidInput)
	}
	if in.PassengerCount < 1 {
		return fmt.Errorf("%w: passenger_count must be at least 1", model.ErrInvalidInput)
	}
	if in.PassengerCount > maxSeats {
		return fmt.Errorf("%w: at most %d for %s", model.ErrTooManyPassengers, maxSeats, in.VehicleType)
	}
	if !validCoordinates(in.Pickup.Lat, in.Pickup.Lng) || !validCoordinates(in.Destination.Lat, in.Destination.Lng) {
		return errInvalidCoordinates()
	}
	if in.Pickup.Note != nil && utf8.RuneCountInString(*in.Pickup.Note) > maxPickupNoteChars {
		return fmt.Errorf("%w: pickup.note must be at most %d characters", model.ErrInvalidInput, maxPickupNoteChars)
	}
	return nil
}

// validCoordinates reports whether lat and lng are valid WGS84 degrees. Booking points and the
// place search bias share it.
func validCoordinates(lat, lng float64) bool {
	return math.Abs(lat) <= maxLatitude && math.Abs(lng) <= maxLongitude
}

// errInvalidCoordinates is the error for coordinates validCoordinates rejects.
func errInvalidCoordinates() error {
	return fmt.Errorf("%w: lat must be within ±%d and lng within ±%d", model.ErrInvalidInput, maxLatitude, maxLongitude)
}

func validateMatch(in MatchInput) error {
	switch in.Mode {
	case model.MatchMethodAutomatic:
		return nil
	case model.MatchMethodManual:
		if in.DriverID == nil || uuid.Validate(*in.DriverID) != nil {
			return fmt.Errorf("%w: driver_id is required for manual mode", model.ErrInvalidInput)
		}
		return nil
	}
	return fmt.Errorf("%w: mode must be manual or automatic", model.ErrInvalidInput)
}
