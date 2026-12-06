package service

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"ryde-service/internal/model"
)

const (
	// MinPlaceQueryLength is the shortest search text, in characters (passenger_places.yaml).
	MinPlaceQueryLength = 2

	entranceIDPrefix    = "ent_"
	entranceLabelPrefix = "Entrance "
	// streetViewAttribution is shown under every entrance photo: Street View imagery is Google's
	// (plan T-12 A6).
	streetViewAttribution = "Photo: Google"
)

// placeIDPattern is the shape of a Google place ID. Anything else is answered as not found
// without calling Google, and the ID is safe to put into a URL path (plan T-12 A4).
var placeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

// PlaceFinder searches places and their entrances. maps.PlacesClient satisfies it.
type PlaceFinder interface {
	SearchText(ctx context.Context, query string, bias *model.LatLng) ([]model.Place, error)
	PlaceName(ctx context.Context, placeID string) (string, error)
	Destination(ctx context.Context, placeID string) (dest model.Destination, found bool, err error)
}

// EntrancePhotoLinker turns a Street View thumbnail into an image link for the app.
// maps.StreetViewSigner satisfies it.
type EntrancePhotoLinker interface {
	URL(t model.StreetViewThumbnail) string
}

// PlaceService implements the passenger place search and pickup entrances.
type PlaceService struct {
	finder PlaceFinder
	photos EntrancePhotoLinker
}

// NewPlaceService returns a PlaceService. photos may be nil: entrances then come without photos.
func NewPlaceService(finder PlaceFinder, photos EntrancePhotoLinker) *PlaceService {
	return &PlaceService{finder: finder, photos: photos}
}

// Search returns the places matching query, biased toward bias when it is not nil. It returns
// model.ErrQueryTooShort for fewer than MinPlaceQueryLength characters (after trimming),
// model.ErrInvalidInput for a bias outside the valid coordinates and an error wrapping
// model.ErrMapsUnavailable when Google fails.
func (s *PlaceService) Search(ctx context.Context, query string, bias *model.LatLng) ([]model.Place, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < MinPlaceQueryLength {
		return nil, model.ErrQueryTooShort
	}
	if bias != nil && !validCoordinates(bias.Lat, bias.Lng) {
		return nil, errInvalidCoordinates()
	}
	return s.finder.SearchText(ctx, query, bias)
}

// Entrances returns the pickup entrances of a place, preferred entrances first. When Google
// knows no entrance, Fallback is true and the list is empty; when Google has no destination at
// all for the place, its name comes from a separate lookup. It returns model.ErrPlaceNotFound
// for an ID that is malformed or unknown to Google and an error wrapping
// model.ErrMapsUnavailable when Google fails.
func (s *PlaceService) Entrances(ctx context.Context, placeID string) (model.PlaceEntrances, error) {
	if !placeIDPattern.MatchString(placeID) {
		return model.PlaceEntrances{}, model.ErrPlaceNotFound
	}
	dest, found, err := s.finder.Destination(ctx, placeID)
	if err != nil {
		return model.PlaceEntrances{}, err
	}
	if !found {
		name, err := s.finder.PlaceName(ctx, placeID)
		if err != nil {
			return model.PlaceEntrances{}, err
		}
		dest = model.Destination{Name: name}
	}
	entrances := s.toEntrances(dest.Entrances)
	return model.PlaceEntrances{PlaceID: placeID, Name: dest.Name, Fallback: len(entrances) == 0, Entrances: entrances}, nil
}

// toEntrances orders Google's entrances (PREFERRED first, otherwise Google's order) and gives
// each an ID and a label by that order (plan T-12 A5). The IDs are only valid for this answer.
func (s *PlaceService) toEntrances(google []model.GoogleEntrance) []model.Entrance {
	ordered := slices.Clone(google)
	slices.SortStableFunc(ordered, func(a, b model.GoogleEntrance) int {
		return boolRank(b.Preferred) - boolRank(a.Preferred)
	})
	entrances := make([]model.Entrance, 0, len(ordered))
	for i, g := range ordered {
		number := strconv.Itoa(i + 1)
		e := model.Entrance{ID: entranceIDPrefix + number, Label: g.DisplayName, Location: g.Location}
		if e.Label == "" {
			e.Label = entranceLabelPrefix + number
		}
		if s.photos != nil && g.Thumbnail != nil {
			e.PhotoURL = s.photos.URL(*g.Thumbnail)
			e.PhotoAttribution = streetViewAttribution
		}
		entrances = append(entrances, e)
	}
	return entrances
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}
