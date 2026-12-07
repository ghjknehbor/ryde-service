package passenger_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/passenger"
	"ryde-service/internal/model"
	ct "ryde-service/test/controller/controllertest"
)

const (
	placesPath   = ct.APIPrefix + "/places"
	searchURL    = placesPath + "/search"
	aeonPlaceID  = "ChIJ_example_aeon_bsd"
	entrancesURL = placesPath + "/" + aeonPlaceID + "/entrances"
)

// fakePlaces is a passenger.PlacesUseCase returning err, or the canned answers.
type fakePlaces struct {
	err       error
	places    []model.Place
	entrances model.PlaceEntrances

	calls   int
	query   string
	bias    *model.LatLng
	placeID string
}

func (f *fakePlaces) Search(_ context.Context, query string, bias *model.LatLng) ([]model.Place, error) {
	f.calls++
	f.query, f.bias = query, bias
	return f.places, f.err
}

func (f *fakePlaces) Entrances(_ context.Context, placeID string) (model.PlaceEntrances, error) {
	f.calls++
	f.placeID = placeID
	return f.entrances, f.err
}

func newPlacesRouter(uc passenger.PlacesUseCase) *gin.Engine {
	router := ct.NewRouter()
	passenger.NewPlacesController(uc, ct.FakeAuthenticator{}).RegisterRoutes(router.Group(ct.APIPrefix))
	return router
}

func TestSearchPlaces_OK(t *testing.T) {
	uc := &fakePlaces{places: []model.Place{{PlaceID: aeonPlaceID, Name: "AEON Mall BSD City",
		Address: "Jl. BSD Raya Utama, Tangerang", Location: model.LatLng{Lat: -6.30496, Lng: 106.64346}}}}

	rec := ct.DoRequestWithToken(newPlacesRouter(uc), http.MethodGet, searchURL+"?q=aeon+bsd&lat=-6.30212&lng=106.6419", "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"results":[{"place_id":"ChIJ_example_aeon_bsd","name":"AEON Mall BSD City",`+
		`"address":"Jl. BSD Raya Utama, Tangerang","lat":-6.30496,"lng":106.64346}]}`)
	if uc.query != "aeon bsd" || uc.bias == nil || *uc.bias != (model.LatLng{Lat: -6.30212, Lng: 106.6419}) {
		t.Errorf("use case got %q, %v; want the query and the position", uc.query, uc.bias)
	}
}

func TestSearchPlaces_NoPositionNoResults(t *testing.T) {
	uc := &fakePlaces{}

	rec := ct.DoRequestWithToken(newPlacesRouter(uc), http.MethodGet, searchURL+"?q=zz", "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"results":[]}`)
	if uc.bias != nil {
		t.Errorf("bias = %v, want nil without lat and lng", uc.bias)
	}
}

func TestPlaces_RequireAccessToken(t *testing.T) {
	for _, url := range []string{searchURL + "?q=aeon", entrancesURL} {
		uc := &fakePlaces{}

		rec := ct.DoRequestWithToken(newPlacesRouter(uc), http.MethodGet, url, "", "wrong-token")

		ct.AssertResponse(t, rec, http.StatusUnauthorized, `"code":"UNAUTHORIZED"`)
		if uc.calls != 0 {
			t.Errorf("%s: use case called without a valid token", url)
		}
	}
}

func TestSearchPlaces_QueryErrors(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		wantBody string
	}{
		{name: "lat without lng", query: "?q=aeon&lat=-6.3", wantBody: "lng fails required_with"},
		{name: "lng without lat", query: "?q=aeon&lng=106.6", wantBody: "lat fails required_with"},
		{name: "lat not a number", query: "?q=aeon&lat=north&lng=106.6", wantBody: "a query parameter has the wrong type"},
		{name: "query too long", query: "?q=" + strings.Repeat("a", 201), wantBody: "q fails max=200"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := &fakePlaces{}

			rec := ct.DoRequestWithToken(newPlacesRouter(uc), http.MethodGet, searchURL+tt.query, "", validAccess)

			ct.AssertResponse(t, rec, http.StatusBadRequest, `"code":"VALIDATION_ERROR"`)
			ct.AssertResponse(t, rec, http.StatusBadRequest, tt.wantBody)
			if uc.calls != 0 {
				t.Errorf("use case called %d times, want 0", uc.calls)
			}
		})
	}
}

// TestPlaces_ServiceErrors maps the use case errors of both endpoints to the contract responses.
// MAPS_UNAVAILABLE is 502 on the places routes (plan T-12 D2).
func TestPlaces_ServiceErrors(t *testing.T) {
	const searchQueryURL = searchURL + "?q=a"
	tests := []struct {
		name       string
		url        string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "search: query too short", url: searchQueryURL, err: model.ErrQueryTooShort,
			wantStatus: http.StatusBadRequest, wantCode: "QUERY_TOO_SHORT"},
		{name: "search: position out of range", url: searchQueryURL, err: model.ErrInvalidInput,
			wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "search: google down", url: searchQueryURL, err: model.ErrMapsUnavailable,
			wantStatus: http.StatusBadGateway, wantCode: "MAPS_UNAVAILABLE"},
		{name: "entrances: unknown place", url: entrancesURL, err: model.ErrPlaceNotFound,
			wantStatus: http.StatusNotFound, wantCode: "PLACE_NOT_FOUND"},
		{name: "entrances: google down", url: entrancesURL, err: model.ErrMapsUnavailable,
			wantStatus: http.StatusBadGateway, wantCode: "MAPS_UNAVAILABLE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := ct.DoRequestWithToken(newPlacesRouter(&fakePlaces{err: tt.err}), http.MethodGet, tt.url, "", validAccess)

			ct.AssertResponse(t, rec, tt.wantStatus, `"code":"`+tt.wantCode+`"`)
		})
	}
}

func TestPlaceEntrances_WithEntrances(t *testing.T) {
	uc := &fakePlaces{entrances: model.PlaceEntrances{PlaceID: aeonPlaceID, Name: "AEON Mall BSD City", Entrances: []model.Entrance{
		{ID: "ent_1", Label: "Main Lobby", Location: model.LatLng{Lat: -6.30455, Lng: 106.64372},
			PhotoURL: "https://maps.googleapis.com/maps/api/streetview?pano=p", PhotoAttribution: "Photo: Google"},
		{ID: "ent_2", Label: "Entrance 2", Location: model.LatLng{Lat: -6.30401, Lng: 106.64301}},
	}}}

	rec := ct.DoRequestWithToken(newPlacesRouter(uc), http.MethodGet, entrancesURL, "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"place_id":"ChIJ_example_aeon_bsd","name":"AEON Mall BSD City","fallback":false,`+
		`"entrances":[{"entrance_id":"ent_1","label":"Main Lobby","lat":-6.30455,"lng":106.64372,`+
		`"photo_url":"https://maps.googleapis.com/maps/api/streetview?pano=p","photo_attribution":"Photo: Google"},`+
		`{"entrance_id":"ent_2","label":"Entrance 2","lat":-6.30401,"lng":106.64301}]}`)
	if uc.placeID != aeonPlaceID {
		t.Errorf("use case got place %q, want the path place ID", uc.placeID)
	}
}

func TestPlaceEntrances_Fallback(t *testing.T) {
	uc := &fakePlaces{entrances: model.PlaceEntrances{PlaceID: "ChIJ_example_house", Name: "Jl. Kenanga 12", Fallback: true}}

	rec := ct.DoRequestWithToken(newPlacesRouter(uc), http.MethodGet, placesPath+"/ChIJ_example_house/entrances", "", validAccess)

	ct.AssertResponse(t, rec, http.StatusOK, `{"place_id":"ChIJ_example_house","name":"Jl. Kenanga 12","fallback":true,"entrances":[]}`)
}
