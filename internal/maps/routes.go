// Package maps calls Google Maps Platform (Routes, Places, Geocoding destinations) and builds
// Street View image links. Only the fields the service needs are requested (field masks), and
// the API key travels in a header, so it never shows up in URLs or logs. The one exception is the
// Street View image link handed to the app, which carries its own restricted key and a signature.
package maps

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"time"

	"ryde-service/internal/httpclient"
	"ryde-service/internal/model"
)

const (
	// DefaultRoutesEndpoint is the Routes API computeRoutes method.
	DefaultRoutesEndpoint = "https://routes.googleapis.com/directions/v2:computeRoutes"

	routeFieldMask = "routes.distanceMeters,routes.duration,routes.polyline.encodedPolyline"
	routesAPI      = "routes api"

	travelModeDrive     = "DRIVE"
	travelModeTwoWheels = "TWO_WHEELER"

	metersPerKM      = 1000.0
	secondsPerMinute = 60.0
	kmDecimals       = 100.0 // bookings.distance_km is NUMERIC(7,2)
)

// RoutesClient calculates driving routes with the Google Routes API.
type RoutesClient struct {
	apiKey   string
	endpoint string
	http     *http.Client
}

// NewRoutesClient returns a client for the given API key. An empty endpoint means
// DefaultRoutesEndpoint; a nil httpClient gets one with a 5 s timeout. Tests pass an
// httptest server URL as endpoint. Redirects are never followed, on any client: Go forwards
// custom headers such as the API key to the redirect target.
func NewRoutesClient(apiKey, endpoint string, httpClient *http.Client) *RoutesClient {
	if endpoint == "" {
		endpoint = DefaultRoutesEndpoint
	}
	return &RoutesClient{apiKey: apiKey, endpoint: endpoint, http: httpclient.New(requestTimeout, httpClient)}
}

type latLng struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type waypoint struct {
	Location struct {
		LatLng latLng `json:"latLng"`
	} `json:"location"`
}

type computeRoutesRequest struct {
	Origin      waypoint `json:"origin"`
	Destination waypoint `json:"destination"`
	TravelMode  string   `json:"travelMode"`
}

type computeRoutesResponse struct {
	Routes []struct {
		DistanceMeters int    `json:"distanceMeters"`
		Duration       string `json:"duration"` // e.g. "1680s"
		Polyline       struct {
			EncodedPolyline string `json:"encodedPolyline"`
		} `json:"polyline"`
	} `json:"routes"`
}

// ComputeRoute returns the route from origin to destination for the vehicle type.
// It returns model.ErrNoRoute when Google finds no route, and an error wrapping
// model.ErrMapsUnavailable when Google cannot be reached or answers with an error.
func (c *RoutesClient) ComputeRoute(ctx context.Context, origin, destination model.LatLng, vehicleType model.VehicleType) (model.Route, error) {
	var decoded computeRoutesResponse
	err := doGoogle(ctx, c.http, c.apiKey, googleCall{
		api:       routesAPI,
		method:    http.MethodPost,
		url:       c.endpoint,
		fieldMask: routeFieldMask,
		body: computeRoutesRequest{
			Origin:      newWaypoint(origin),
			Destination: newWaypoint(destination),
			TravelMode:  travelMode(vehicleType),
		},
	}, &decoded)
	if err != nil {
		return model.Route{}, err
	}
	if len(decoded.Routes) == 0 {
		return model.Route{}, model.ErrNoRoute
	}
	return toRoute(decoded.Routes[0].DistanceMeters, decoded.Routes[0].Duration, decoded.Routes[0].Polyline.EncodedPolyline)
}

func newWaypoint(p model.LatLng) waypoint {
	var w waypoint
	w.Location.LatLng = latLng{Latitude: p.Lat, Longitude: p.Lng}
	return w
}

func travelMode(vehicleType model.VehicleType) string {
	if vehicleType == model.VehicleTypeMotorbike {
		return travelModeTwoWheels
	}
	return travelModeDrive
}

// toRoute converts Google's meters and "<seconds>s" duration. Minutes are rounded up, so the
// time fare never undercounts; a route always takes at least one minute.
func toRoute(meters int, duration, polyline string) (model.Route, error) {
	d, err := time.ParseDuration(duration)
	if err != nil {
		return model.Route{}, fmt.Errorf("%w: unexpected route duration %q", model.ErrMapsUnavailable, duration)
	}
	return model.Route{
		DistanceKM:  math.Round(float64(meters)/metersPerKM*kmDecimals) / kmDecimals,
		DurationMin: max(1, int(math.Ceil(d.Seconds()/secondsPerMinute))),
		Polyline:    polyline,
	}, nil
}
