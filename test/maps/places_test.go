package maps_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ryde-service/internal/maps"
	"ryde-service/internal/model"
)

const testPlaceID = "ChIJ_example_aeon_bsd"

func TestSearchText_OK(t *testing.T) {
	s := &googleServer{status: http.StatusOK, body: `{"places":[{"id":"` + testPlaceID + `",` +
		`"displayName":{"text":"AEON Mall BSD City","languageCode":"id"},` +
		`"formattedAddress":"Jl. BSD Raya Utama, Tangerang","location":{"latitude":-6.30496,"longitude":106.64346}}]}`}
	client := s.startPlaces(t)

	places, err := client.SearchText(context.Background(), "aeon bsd", &model.LatLng{Lat: -6.30212, Lng: 106.6419})

	if err != nil {
		t.Fatalf("SearchText() error = %v", err)
	}
	want := []model.Place{{PlaceID: testPlaceID, Name: "AEON Mall BSD City", Address: "Jl. BSD Raya Utama, Tangerang",
		Location: model.LatLng{Lat: -6.30496, Lng: 106.64346}}}
	if !reflect.DeepEqual(places, want) {
		t.Errorf("SearchText() = %+v, want %+v", places, want)
	}
	if s.method != http.MethodPost || s.header.Get("X-Goog-Api-Key") != testAPIKey ||
		s.header.Get("X-Goog-FieldMask") != "places.id,places.displayName,places.formattedAddress,places.location" {
		t.Errorf("request %s, headers %v; want POST with the key and the search field mask", s.method, s.header)
	}
	if s.req["textQuery"] != "aeon bsd" || s.req["languageCode"] != "id" || s.req["regionCode"] != "ID" || s.req["pageSize"] != 10.0 {
		t.Errorf("body = %v, want textQuery, languageCode id, regionCode ID, pageSize 10", s.req)
	}
	bias, _ := s.req["locationBias"].(map[string]any)
	circle, _ := bias["circle"].(map[string]any)
	center, _ := circle["center"].(map[string]any)
	if circle["radius"] != 20000.0 || center["latitude"] != -6.30212 || center["longitude"] != 106.6419 {
		t.Errorf("locationBias = %v, want a 20 km circle around the passenger", s.req["locationBias"])
	}
}

func TestSearchText_NoBiasAndNoResults(t *testing.T) {
	s := &googleServer{status: http.StatusOK, body: `{}`}
	client := s.startPlaces(t)

	places, err := client.SearchText(context.Background(), "zz", nil)

	if err != nil || places == nil || len(places) != 0 {
		t.Errorf("SearchText() = %v, %v; want an empty, non-nil list", places, err)
	}
	if _, ok := s.req["locationBias"]; ok {
		t.Errorf("body = %v, want no locationBias without a position", s.req)
	}
}

func TestSearchText_Errors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{name: "server error", status: http.StatusInternalServerError, body: `{"error":{}}`},
		{name: "bad request", status: http.StatusBadRequest, body: `{"error":{}}`},
		{name: "not json", status: http.StatusOK, body: `<html>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := (&googleServer{status: tt.status, body: tt.body}).startPlaces(t)

			_, err := client.SearchText(context.Background(), "aeon", nil)

			if !errors.Is(err, model.ErrMapsUnavailable) || strings.Contains(err.Error(), testAPIKey) {
				t.Errorf("SearchText() error = %v, want ErrMapsUnavailable without the key", err)
			}
		})
	}
}

func TestPlaceName_OK(t *testing.T) {
	s := &googleServer{status: http.StatusOK, body: `{"displayName":{"text":"Jl. Kenanga 12"}}`}
	client := s.startPlaces(t)

	name, err := client.PlaceName(context.Background(), testPlaceID)

	if err != nil || name != "Jl. Kenanga 12" {
		t.Errorf("PlaceName() = %q, %v; want the display name", name, err)
	}
	if s.method != http.MethodGet || s.path != "/v1/places/"+testPlaceID ||
		s.query != "languageCode=id&regionCode=ID" || s.header.Get("X-Goog-FieldMask") != "displayName" {
		t.Errorf("request %s %s?%s mask %q; want GET of the place with language, region and the name mask",
			s.method, s.path, s.query, s.header.Get("X-Goog-FieldMask"))
	}
}

func TestDestination_OK(t *testing.T) {
	s := &googleServer{status: http.StatusOK, body: `{"destinations":[
		{"primary":{"displayName":{"text":"AEON Mall BSD City"}},
		 "entrances":[
		  {"location":{"latitude":-6.30401,"longitude":106.64301},"tags":["TAG_UNSPECIFIED"]},
		  {"displayName":{"text":"Main Lobby"},"location":{"latitude":-6.30455,"longitude":106.64372},"tags":["PREFERRED"],
		   "streetViewThumbnail":{"pano":"pano-1","widthPx":400,"heightPx":300,"headingDegree":331.5,"pitchDegree":2,"fovDegree":60}}]},
		{"primary":{"displayName":{"text":"Second"}}}]}`}
	client := s.startPlaces(t)

	dest, found, err := client.Destination(context.Background(), testPlaceID)

	if err != nil || !found {
		t.Fatalf("Destination() found %v, error %v; want found", found, err)
	}
	want := model.Destination{Name: "AEON Mall BSD City", Entrances: []model.GoogleEntrance{
		{Location: model.LatLng{Lat: -6.30401, Lng: 106.64301}},
		{DisplayName: "Main Lobby", Location: model.LatLng{Lat: -6.30455, Lng: 106.64372}, Preferred: true,
			Thumbnail: &model.StreetViewThumbnail{Pano: "pano-1", WidthPx: 400, HeightPx: 300, HeadingDeg: 331.5, PitchDeg: 2, FOVDeg: 60}},
	}}
	if !reflect.DeepEqual(dest, want) {
		t.Errorf("Destination() = %+v, want %+v (the first destination only)", dest, want)
	}
	if s.method != http.MethodPost || s.path != "/v4alpha/geocode/destinations" ||
		!strings.Contains(s.header.Get("X-Goog-FieldMask"), "destinations.entrances.streetViewThumbnail") {
		t.Errorf("request %s %s mask %q; want POST to destinations with the thumbnail in the mask",
			s.method, s.path, s.header.Get("X-Goog-FieldMask"))
	}
	if s.req["place"] != "places/"+testPlaceID || s.req["languageCode"] != "id" || s.req["regionCode"] != "ID" {
		t.Errorf("body = %v, want the place resource name, language and region", s.req)
	}
}

func TestPlaceName_EscapesID(t *testing.T) {
	s := &googleServer{status: http.StatusOK, body: `{}`}
	client := s.startPlaces(t)

	_, _ = client.PlaceName(context.Background(), "x/../y?z")

	if s.path != "/v1/places/x%2F..%2Fy%3Fz" || s.query != "languageCode=id&regionCode=ID" {
		t.Errorf("request %s?%s, want the ID as one escaped path segment", s.path, s.query)
	}
}

// TestDestination_ThumbnailSize keeps only thumbnails that make a working Street View link.
func TestDestination_ThumbnailSize(t *testing.T) {
	tests := []struct {
		name       string
		size       string
		wantWidth  int
		wantHeight int
		wantPhoto  bool
	}{
		{name: "within the limit", size: `"widthPx":400,"heightPx":300`, wantWidth: 400, wantHeight: 300, wantPhoto: true},
		{name: "too large, scaled keeping the shape", size: `"widthPx":1280,"heightPx":960`, wantWidth: 640, wantHeight: 480, wantPhoto: true},
		{name: "zero width", size: `"widthPx":0,"heightPx":300`},
		{name: "size missing", size: `"fovDegree":60`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := (&googleServer{status: http.StatusOK, body: `{"destinations":[{"entrances":[` +
				`{"location":{"latitude":1,"longitude":1},"streetViewThumbnail":{"pano":"p",` + tt.size + `}}]}]}`}).startPlaces(t)

			dest, _, err := client.Destination(context.Background(), testPlaceID)

			if err != nil || len(dest.Entrances) != 1 {
				t.Fatalf("Destination() = %+v, %v; want one entrance", dest, err)
			}
			thumb := dest.Entrances[0].Thumbnail
			if (thumb != nil) != tt.wantPhoto {
				t.Fatalf("Thumbnail = %+v, want present %v", thumb, tt.wantPhoto)
			}
			if thumb != nil && (thumb.WidthPx != tt.wantWidth || thumb.HeightPx != tt.wantHeight) {
				t.Errorf("size = %dx%d, want %dx%d", thumb.WidthPx, thumb.HeightPx, tt.wantWidth, tt.wantHeight)
			}
		})
	}
}

func TestDestination_NoDestination(t *testing.T) {
	client := (&googleServer{status: http.StatusOK, body: `{}`}).startPlaces(t)

	_, found, err := client.Destination(context.Background(), testPlaceID)

	if err != nil || found {
		t.Errorf("Destination() found %v, error %v; want not found without error", found, err)
	}
}

// TestPlaceCalls_Errors covers how both place-ID calls read Google's errors: an unknown or
// malformed ID is PLACE_NOT_FOUND, a rejected key or an outage is MAPS_UNAVAILABLE.
func TestPlaceCalls_Errors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{name: "unknown id", status: http.StatusNotFound, body: `{"error":{"status":"NOT_FOUND"}}`, wantErr: model.ErrPlaceNotFound},
		{name: "malformed id", status: http.StatusBadRequest, body: `{"error":{"status":"INVALID_ARGUMENT"}}`, wantErr: model.ErrPlaceNotFound},
		{name: "bad api key", status: http.StatusBadRequest,
			body:    `{"error":{"status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`,
			wantErr: model.ErrMapsUnavailable},
		{name: "key not allowed", status: http.StatusForbidden, body: `{"error":{}}`, wantErr: model.ErrMapsUnavailable},
		{name: "server error", status: http.StatusInternalServerError, body: `oops`, wantErr: model.ErrMapsUnavailable},
		{name: "not json", status: http.StatusOK, body: `<html>`, wantErr: model.ErrMapsUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := (&googleServer{status: tt.status, body: tt.body}).startPlaces(t)

			_, nameErr := client.PlaceName(context.Background(), testPlaceID)
			_, _, destErr := client.Destination(context.Background(), testPlaceID)

			for call, err := range map[string]error{"PlaceName": nameErr, "Destination": destErr} {
				if !errors.Is(err, tt.wantErr) || strings.Contains(err.Error(), testAPIKey) {
					t.Errorf("%s() error = %v, want %v without the key", call, err, tt.wantErr)
				}
				// The not-found message goes to the app as it is: it must not name the Google API.
				if tt.wantErr == model.ErrPlaceNotFound && err.Error() != model.ErrPlaceNotFound.Error() {
					t.Errorf("%s() error = %q, want the bare %q", call, err, model.ErrPlaceNotFound)
				}
			}
		})
	}
}

func TestPlacesClient_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	client := maps.NewPlacesClient(testAPIKey, maps.PlacesEndpoints{TextSearch: url, PlaceDetails: url + "/", Destinations: url}, nil)

	_, searchErr := client.SearchText(context.Background(), "aeon", nil)
	_, _, destErr := client.Destination(context.Background(), testPlaceID)

	if !errors.Is(searchErr, model.ErrMapsUnavailable) || !errors.Is(destErr, model.ErrMapsUnavailable) {
		t.Errorf("errors = %v, %v; want ErrMapsUnavailable", searchErr, destErr)
	}
}
