package maps_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ryde-service/internal/maps"
)

const testAPIKey = "test-key"

// googleServer is a stub Google API: it answers every request with status and body and records
// the last request. The Routes and Places client tests share it.
type googleServer struct {
	status int
	body   string
	method string
	path   string // escaped, as sent
	query  string
	header http.Header
	req    map[string]any
}

// serve starts the stub and returns its base URL; it is closed when the test ends.
func (s *googleServer) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.method, s.path, s.query, s.header = r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Clone()
		s.req = nil
		_ = json.NewDecoder(r.Body).Decode(&s.req)
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// startRoutes returns a RoutesClient that calls the stub.
func (s *googleServer) startRoutes(t *testing.T) *maps.RoutesClient {
	t.Helper()
	srv := s.serve(t)
	return maps.NewRoutesClient(testAPIKey, srv.URL, srv.Client())
}

// startPlaces returns a PlacesClient whose three endpoints all call the stub.
func (s *googleServer) startPlaces(t *testing.T) *maps.PlacesClient {
	t.Helper()
	srv := s.serve(t)
	return maps.NewPlacesClient(testAPIKey, maps.PlacesEndpoints{
		TextSearch:   srv.URL + "/v1/places:searchText",
		PlaceDetails: srv.URL + "/v1/places/",
		Destinations: srv.URL + "/v4alpha/geocode/destinations",
	}, srv.Client())
}
