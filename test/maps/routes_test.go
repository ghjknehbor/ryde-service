package maps_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ryde-service/internal/maps"
	"ryde-service/internal/model"
)

var (
	pickup      = model.LatLng{Lat: -6.30455, Lng: 106.64372}
	destination = model.LatLng{Lat: -6.30121, Lng: 106.6536}
)

func TestComputeRoute_OK(t *testing.T) {
	s := &googleServer{status: http.StatusOK,
		body: `{"routes":[{"distanceMeters":12404,"duration":"1651s","polyline":{"encodedPolyline":"rfme@cwpjS"}}]}`}
	client := s.startRoutes(t)

	route, err := client.ComputeRoute(context.Background(), pickup, destination, model.VehicleTypeCar)

	if err != nil {
		t.Fatalf("ComputeRoute() error = %v", err)
	}
	want := model.Route{DistanceKM: 12.4, DurationMin: 28, Polyline: "rfme@cwpjS"}
	if route != want {
		t.Errorf("ComputeRoute() = %+v, want %+v (km rounded to 2 decimals, minutes rounded up)", route, want)
	}
	if s.header.Get("X-Goog-Api-Key") != testAPIKey || !strings.Contains(s.header.Get("X-Goog-FieldMask"), "routes.distanceMeters") {
		t.Errorf("headers = %v, want the key and the field mask", s.header)
	}
	if s.req["travelMode"] != "DRIVE" {
		t.Errorf("travelMode = %v, want DRIVE for a car", s.req["travelMode"])
	}
}

func TestComputeRoute_MotorbikeUsesTwoWheeler(t *testing.T) {
	s := &googleServer{status: http.StatusOK, body: `{"routes":[{"distanceMeters":10,"duration":"5s"}]}`}
	client := s.startRoutes(t)

	route, err := client.ComputeRoute(context.Background(), pickup, destination, model.VehicleTypeMotorbike)

	if err != nil || s.req["travelMode"] != "TWO_WHEELER" || route.DurationMin != 1 {
		t.Errorf("ComputeRoute() = %+v, %v, travelMode %v; want TWO_WHEELER and at least 1 minute", route, err, s.req["travelMode"])
	}
}

func TestComputeRoute_Errors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{name: "no route", status: http.StatusOK, body: `{}`, wantErr: model.ErrNoRoute},
		{name: "server error", status: http.StatusInternalServerError, body: `{"error":{}}`, wantErr: model.ErrMapsUnavailable},
		{name: "key rejected", status: http.StatusForbidden, body: `{"error":{}}`, wantErr: model.ErrMapsUnavailable},
		{name: "not json", status: http.StatusOK, body: `<html>`, wantErr: model.ErrMapsUnavailable},
		{name: "bad duration", status: http.StatusOK, body: `{"routes":[{"distanceMeters":10,"duration":"soon"}]}`,
			wantErr: model.ErrMapsUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := (&googleServer{status: tt.status, body: tt.body}).startRoutes(t)

			_, err := client.ComputeRoute(context.Background(), pickup, destination, model.VehicleTypeCar)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("ComputeRoute() error = %v, want %v", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), testAPIKey) {
				t.Errorf("error %q leaks the API key", err)
			}
		})
	}
}

func TestComputeRoute_DoesNotFollowRedirects(t *testing.T) {
	keySeenElsewhere := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		keySeenElsewhere = r.Header.Get("X-Goog-Api-Key") != ""
	}))
	t.Cleanup(elsewhere.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirecting.Close)
	client := maps.NewRoutesClient(testAPIKey, redirecting.URL, redirecting.Client())

	_, err := client.ComputeRoute(context.Background(), pickup, destination, model.VehicleTypeCar)

	if !errors.Is(err, model.ErrMapsUnavailable) || keySeenElsewhere {
		t.Errorf("ComputeRoute() error = %v, key forwarded = %v; want ErrMapsUnavailable and no forwarding", err, keySeenElsewhere)
	}
}

func TestComputeRoute_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	client := maps.NewRoutesClient(testAPIKey, url, nil)

	_, err := client.ComputeRoute(context.Background(), pickup, destination, model.VehicleTypeCar)

	if !errors.Is(err, model.ErrMapsUnavailable) || strings.Contains(err.Error(), testAPIKey) {
		t.Errorf("ComputeRoute() error = %v, want ErrMapsUnavailable without the key", err)
	}
}
