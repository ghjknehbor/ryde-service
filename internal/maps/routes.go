// Package maps calls Google Maps Platform. Only the fields the service needs are requested
// (field masks), and the API key travels in a header, so it never shows up in URLs or logs.
package maps

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"ryde-service/internal/model"
)

const (
	// DefaultRoutesEndpoint is the Routes API computeRoutes method.
	DefaultRoutesEndpoint = "https://routes.googleapis.com/directions/v2:computeRoutes"

	apiKeyHeader    = "X-Goog-Api-Key"
	fieldMaskHeader = "X-Goog-FieldMask"
	routeFieldMask  = "routes.distanceMeters,routes.duration,routes.polyline.encodedPolyline"
	contentTypeJSON = "application/json"

	travelModeDrive     = "DRIVE"
	travelModeTwoWheels = "TWO_WHEELER"

	requestTimeout   = 5 * time.Second
	maxResponseBytes = 1 << 20 // a single route with polyline is far below this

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
	client := http.Client{Timeout: requestTimeout}
	if httpClient != nil {
		client = *httpClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &RoutesClient{apiKey: apiKey, endpoint: endpoint, http: &client}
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
	body, err := json.Marshal(computeRoutesRequest{
		Origin:      newWaypoint(origin),
		Destination: newWaypoint(destination),
		TravelMode:  travelMode(vehicleType),
	})
	if err != nil {
		return model.Route{}, fmt.Errorf("maps: encode route request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return model.Route{}, fmt.Errorf("maps: build route request: %w", err)
	}
	req.Header.Set("Content-Type", contentTypeJSON)
	req.Header.Set(apiKeyHeader, c.apiKey)
	req.Header.Set(fieldMaskHeader, routeFieldMask)

	resp, err := c.http.Do(req)
	if err != nil {
		return model.Route{}, fmt.Errorf("%w: %w", model.ErrMapsUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The body can echo request details; only the status is kept. Draining it lets the
		// connection be reused. A 3xx lands here too, since redirects are not followed.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
		return model.Route{}, fmt.Errorf("%w: routes api answered %d", model.ErrMapsUnavailable, resp.StatusCode)
	}

	var decoded computeRoutesResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&decoded); err != nil {
		return model.Route{}, fmt.Errorf("%w: decode routes answer: %w", model.ErrMapsUnavailable, err)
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
