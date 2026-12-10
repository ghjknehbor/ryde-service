package model

import (
	"math"
	"strings"
	"time"
)

// Geometry shared by the driver search SQL (repository eligibleDriversQuery) and Go code, so both
// compute distances and ETAs the same way.
const (
	EarthRadiusKM  = 6371.0 // mean earth radius, for the haversine distance
	MinutesPerHour = 60.0
)

// LatLng is a point on the map in WGS84 degrees.
type LatLng struct {
	Lat float64
	Lng float64
}

// DistanceKM is the haversine great-circle distance between a and b in km, the formula of
// eligibleDriversQuery.
func DistanceKM(a, b LatLng) float64 {
	dLat := radians(b.Lat-a.Lat) / 2
	dLng := radians(b.Lng-a.Lng) / 2
	h := math.Pow(math.Sin(dLat), 2) + math.Cos(radians(a.Lat))*math.Cos(radians(b.Lat))*math.Pow(math.Sin(dLng), 2)
	return 2 * EarthRadiusKM * math.Asin(math.Sqrt(h))
}

// ETAMinutes is the driving time for km at speedKMH in whole minutes, rounded up and at least 1,
// the rule of eligibleDriversQuery (GREATEST(1, CEIL(km / speed * 60))).
func ETAMinutes(km, speedKMH float64) int {
	return max(1, int(math.Ceil(km/speedKMH*MinutesPerHour)))
}

func radians(degrees float64) float64 {
	return degrees * math.Pi / 180
}

// Route is the driving route between two points, as calculated by the maps provider.
type Route struct {
	DistanceKM  float64 // rounded to 2 decimals, like bookings.distance_km
	DurationMin int
	Polyline    string // encoded polyline; kept as Booking.RoutePolyline for the driver
}

// DriverSearch selects the drivers eligible for one booking: account active, availability
// available, location fresh, matching vehicle type with enough seats, within MaxRadiusKM of the
// pickup, and never offered this booking before. Results are ordered by distance (shortest ETA first).
type DriverSearch struct {
	BookingID      string
	VehicleType    VehicleType
	PassengerCount int
	Pickup         LatLng
	MaxRadiusKM    float64
	SeenSince      time.Time // drivers whose last location update is older are skipped
	SpeedKMH       float64   // average speed used for the ETA
	DriverID       *string   // set to look at this one driver only (manual pick)
	Limit          int
}

// NearbyDriver is an eligible driver as the passenger sees them before assignment:
// no plate number and no exact position.
type NearbyDriver struct {
	ID              string
	FullName        string
	RatingAvg       *float64
	ProfilePhotoURL *string
	VehicleID       string
	VehicleMake     string
	VehicleModel    string
	VehicleColour   string
	DistanceKM      float64
	ETAMin          int
}

// FirstName is the only part of the name shown to passengers.
func (d NearbyDriver) FirstName() string {
	return firstName(d.FullName)
}

func firstName(fullName string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(fullName), " ")
	return first
}

// MatchStart is a passenger's request to start matching a draft booking.
type MatchStart struct {
	PassengerID    string
	Method         MatchMethod
	Search         DriverSearch // DriverID set for manual, nil for automatic
	Now            time.Time
	OfferExpiresAt time.Time
}

// OfferPlaced is the result of sending a booking to a driver: the booking after the change,
// the new pending offer and the driver who got it.
type OfferPlaced struct {
	Booking Booking
	Offer   RideOffer
	Driver  NearbyDriver
}
