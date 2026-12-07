package maps

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"

	"ryde-service/internal/httpclient"
	"ryde-service/internal/model"
)

const (
	// DefaultTextSearchEndpoint is the Places API (New) Text Search method.
	DefaultTextSearchEndpoint = "https://places.googleapis.com/v1/places:searchText"
	// DefaultPlaceDetailsEndpoint is the Places API (New) Place Details base; the place ID is appended.
	DefaultPlaceDetailsEndpoint = "https://places.googleapis.com/v1/places/"
	// DefaultDestinationsEndpoint is the Geocoding API Search Destinations method. It is the
	// Experimental v4alpha channel, the only one that returns Street View thumbnails of entrances
	// (README gap G-22).
	DefaultDestinationsEndpoint = "https://geocode.googleapis.com/v4alpha/geocode/destinations"

	textSearchAPI   = "places text search"
	placeDetailsAPI = "places details"
	destinationsAPI = "geocoding destinations"

	textSearchFieldMask   = "places.id,places.displayName,places.formattedAddress,places.location"
	placeDetailsFieldMask = "displayName"
	destinationsFieldMask = "destinations.primary.displayName,destinations.entrances.displayName," +
		"destinations.entrances.location,destinations.entrances.tags,destinations.entrances.streetViewThumbnail"

	placeResourcePrefix = "places/"
	preferredTag        = "PREFERRED"

	// searchResultCount and searchBiasRadiusMeters are plan T-12 assumption A1.
	searchResultCount      = 10
	searchBiasRadiusMeters = 20000.0

	// maxStreetViewSizePx is the largest image side the Street View Static API serves.
	maxStreetViewSizePx = 640
)

// PlacesEndpoints are the Google URLs PlacesClient calls. Empty fields mean the defaults;
// tests pass httptest server URLs.
type PlacesEndpoints struct {
	TextSearch   string
	PlaceDetails string // base URL; the place ID is appended
	Destinations string
}

// PlacesClient searches places and their entrances with Google Places and Geocoding.
type PlacesClient struct {
	apiKey    string
	endpoints PlacesEndpoints
	http      *http.Client
}

// NewPlacesClient returns a client for the given API key, which needs Places API (New) and
// Geocoding API. A nil httpClient gets one with a 5 s timeout; redirects are never followed.
func NewPlacesClient(apiKey string, endpoints PlacesEndpoints, httpClient *http.Client) *PlacesClient {
	if endpoints.TextSearch == "" {
		endpoints.TextSearch = DefaultTextSearchEndpoint
	}
	if endpoints.PlaceDetails == "" {
		endpoints.PlaceDetails = DefaultPlaceDetailsEndpoint
	}
	if endpoints.Destinations == "" {
		endpoints.Destinations = DefaultDestinationsEndpoint
	}
	return &PlacesClient{apiKey: apiKey, endpoints: endpoints, http: httpclient.New(requestTimeout, httpClient)}
}

type localizedText struct {
	Text string `json:"text"`
}

type circle struct {
	Center latLng  `json:"center"`
	Radius float64 `json:"radius"`
}

type locationBias struct {
	Circle circle `json:"circle"`
}

type textSearchRequest struct {
	TextQuery    string        `json:"textQuery"`
	LocationBias *locationBias `json:"locationBias,omitempty"`
	LanguageCode string        `json:"languageCode"`
	RegionCode   string        `json:"regionCode"`
	PageSize     int           `json:"pageSize"`
}

type textSearchResponse struct {
	Places []struct {
		ID               string        `json:"id"`
		DisplayName      localizedText `json:"displayName"`
		FormattedAddress string        `json:"formattedAddress"`
		Location         latLng        `json:"location"`
	} `json:"places"`
}

// SearchText returns the places matching query, biased toward bias when it is not nil.
// Every failure wraps model.ErrMapsUnavailable.
func (c *PlacesClient) SearchText(ctx context.Context, query string, bias *model.LatLng) ([]model.Place, error) {
	req := textSearchRequest{TextQuery: query, LanguageCode: languageCode, RegionCode: regionCode, PageSize: searchResultCount}
	if bias != nil {
		req.LocationBias = &locationBias{Circle: circle{
			Center: latLng{Latitude: bias.Lat, Longitude: bias.Lng},
			Radius: searchBiasRadiusMeters,
		}}
	}
	var decoded textSearchResponse
	err := doGoogle(ctx, c.http, c.apiKey, googleCall{
		api: textSearchAPI, method: http.MethodPost, url: c.endpoints.TextSearch, fieldMask: textSearchFieldMask, body: req,
	}, &decoded)
	if err != nil {
		return nil, err
	}
	places := make([]model.Place, 0, len(decoded.Places))
	for _, p := range decoded.Places {
		places = append(places, model.Place{
			PlaceID:  p.ID,
			Name:     p.DisplayName.Text,
			Address:  p.FormattedAddress,
			Location: model.LatLng{Lat: p.Location.Latitude, Lng: p.Location.Longitude},
		})
	}
	return places, nil
}

type placeDetailsResponse struct {
	DisplayName localizedText `json:"displayName"`
}

// PlaceName returns the display name of a place. It returns model.ErrPlaceNotFound when Google
// does not know the ID (400 or 404) and an error wrapping model.ErrMapsUnavailable otherwise.
// The ID is path-escaped here as well, even though the service only passes checked IDs.
func (c *PlacesClient) PlaceName(ctx context.Context, placeID string) (string, error) {
	var decoded placeDetailsResponse
	err := doGoogle(ctx, c.http, c.apiKey, googleCall{
		api:       placeDetailsAPI,
		method:    http.MethodGet,
		url:       c.endpoints.PlaceDetails + url.PathEscape(placeID) + "?languageCode=" + languageCode + "&regionCode=" + regionCode,
		fieldMask: placeDetailsFieldMask,
	}, &decoded)
	if err != nil {
		return "", placeNotFoundOr(err)
	}
	return decoded.DisplayName.Text, nil
}

type destinationsRequest struct {
	Place        string `json:"place"`
	LanguageCode string `json:"languageCode"`
	RegionCode   string `json:"regionCode"`
}

type destinationsResponse struct {
	Destinations []struct {
		Primary struct {
			DisplayName localizedText `json:"displayName"`
		} `json:"primary"`
		Entrances []struct {
			DisplayName         localizedText        `json:"displayName"`
			Location            latLng               `json:"location"`
			Tags                []string             `json:"tags"`
			StreetViewThumbnail *streetViewThumbnail `json:"streetViewThumbnail"`
		} `json:"entrances"`
	} `json:"destinations"`
}

type streetViewThumbnail struct {
	Pano          string  `json:"pano"`
	WidthPx       int     `json:"widthPx"`
	HeightPx      int     `json:"heightPx"`
	HeadingDegree float64 `json:"headingDegree"`
	PitchDegree   float64 `json:"pitchDegree"`
	FOVDegree     float64 `json:"fovDegree"`
}

// Destination returns the name and entrances of a place, from the first destination Google
// returns. found is false when Google returns no destination for the place (an area, a city).
// It returns model.ErrPlaceNotFound when Google rejects the ID (400 or 404) and an error wrapping
// model.ErrMapsUnavailable otherwise.
func (c *PlacesClient) Destination(ctx context.Context, placeID string) (dest model.Destination, found bool, err error) {
	var decoded destinationsResponse
	err = doGoogle(ctx, c.http, c.apiKey, googleCall{
		api:       destinationsAPI,
		method:    http.MethodPost,
		url:       c.endpoints.Destinations,
		fieldMask: destinationsFieldMask,
		body:      destinationsRequest{Place: placeResourcePrefix + placeID, LanguageCode: languageCode, RegionCode: regionCode},
	}, &decoded)
	if err != nil {
		return model.Destination{}, false, placeNotFoundOr(err)
	}
	if len(decoded.Destinations) == 0 {
		return model.Destination{}, false, nil
	}
	first := decoded.Destinations[0]
	dest = model.Destination{Name: first.Primary.DisplayName.Text, Entrances: make([]model.GoogleEntrance, 0, len(first.Entrances))}
	for _, e := range first.Entrances {
		dest.Entrances = append(dest.Entrances, model.GoogleEntrance{
			DisplayName: e.DisplayName.Text,
			Location:    model.LatLng{Lat: e.Location.Latitude, Lng: e.Location.Longitude},
			Preferred:   slices.Contains(e.Tags, preferredTag),
			Thumbnail:   toThumbnail(e.StreetViewThumbnail),
		})
	}
	return dest, true, nil
}

// toThumbnail keeps a thumbnail only when it can become a working image link: it needs a
// panorama and a size of at least 1 px per side. A side above the API's 640 px limit is scaled
// down with the other side, so the picture keeps its shape.
func toThumbnail(t *streetViewThumbnail) *model.StreetViewThumbnail {
	if t == nil || t.Pano == "" || t.WidthPx < 1 || t.HeightPx < 1 {
		return nil
	}
	width, height := t.WidthPx, t.HeightPx
	if longest := max(width, height); longest > maxStreetViewSizePx {
		width = max(1, width*maxStreetViewSizePx/longest)
		height = max(1, height*maxStreetViewSizePx/longest)
	}
	return &model.StreetViewThumbnail{
		Pano: t.Pano, WidthPx: width, HeightPx: height,
		HeadingDeg: t.HeadingDegree, PitchDeg: t.PitchDegree, FOVDeg: t.FOVDegree,
	}
}

// placeNotFoundOr turns Google's answer for an unknown place ID into model.ErrPlaceNotFound and
// keeps every other error as it is. Google answers 404 for an unknown ID and 400 for a malformed
// one, but also 400 for a bad API key; a 400 that carries an ErrorInfo reason (API_KEY_INVALID and
// the like) is a setup problem, so it stays model.ErrMapsUnavailable and reaches the log.
// The bare sentinel is returned: its message goes to the app, which must not learn which Google
// API answered. A 400 read as "not found" is logged, so a request Google stopped accepting (for
// example after a v4alpha change, README G-22) shows up in the log instead of hiding as 404s.
func placeNotFoundOr(err error) error {
	var status *StatusError
	if !errors.As(err, &status) {
		return err
	}
	switch {
	case status.Status == http.StatusNotFound:
		return model.ErrPlaceNotFound
	case status.Status == http.StatusBadRequest && status.Reason == "":
		slog.Warn("google rejected a place id; answered as place not found", "api", status.API, "status", status.Status)
		return model.ErrPlaceNotFound
	default:
		return err
	}
}
