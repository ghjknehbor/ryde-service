package passenger

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/dto"
	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"
)

const (
	placesPath    = "/places"
	searchPath    = "/search"
	entrancesPath = "/:place_id/entrances"
	placeIDKey    = "place_id"
)

// PlacesUseCase is what PlacesController needs from the service layer.
type PlacesUseCase interface {
	Search(ctx context.Context, query string, bias *model.LatLng) ([]model.Place, error)
	Entrances(ctx context.Context, placeID string) (model.PlaceEntrances, error)
}

// PlacesController serves api_contract/passenger/passenger_places.yaml.
type PlacesController struct {
	places PlacesUseCase
	auth   middleware.AccessTokenAuthenticator
}

// NewPlacesController returns a controller whose routes need a passenger access token checked by auth.
func NewPlacesController(places PlacesUseCase, auth middleware.AccessTokenAuthenticator) *PlacesController {
	return &PlacesController{places: places, auth: auth}
}

// RegisterRoutes mounts /places on the given group (e.g. /api/v1), behind the access token.
func (ctrl *PlacesController) RegisterRoutes(rg *gin.RouterGroup) {
	places := rg.Group(placesPath, middleware.RequireAccessToken(ctrl.auth))
	places.GET(searchPath, ctrl.search)
	places.GET(entrancesPath, ctrl.entrances)
}

// search handles GET /places/search (step 1).
func (ctrl *PlacesController) search(c *gin.Context) {
	var query dto.PlaceSearchQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		httperror.WriteQueryBinding(c, err)
		return
	}
	var bias *model.LatLng
	if query.Lat != nil && query.Lng != nil {
		bias = &model.LatLng{Lat: *query.Lat, Lng: *query.Lng}
	}
	places, err := ctrl.places.Search(c.Request.Context(), query.Q, bias)
	if err != nil {
		writePlacesError(c, err)
		return
	}
	results := make([]dto.PlaceResponse, 0, len(places))
	for _, p := range places {
		results = append(results, dto.PlaceResponse{
			PlaceID: p.PlaceID, Name: p.Name, Address: p.Address, Lat: p.Location.Lat, Lng: p.Location.Lng,
		})
	}
	c.JSON(http.StatusOK, dto.PlaceSearchResponse{Results: results})
}

// entrances handles GET /places/:place_id/entrances (step 2).
func (ctrl *PlacesController) entrances(c *gin.Context) {
	place, err := ctrl.places.Entrances(c.Request.Context(), c.Param(placeIDKey))
	if err != nil {
		writePlacesError(c, err)
		return
	}
	entrances := make([]dto.EntranceResponse, 0, len(place.Entrances))
	for _, e := range place.Entrances {
		entrances = append(entrances, dto.EntranceResponse{
			EntranceID: e.ID, Label: e.Label, Lat: e.Location.Lat, Lng: e.Location.Lng,
			PhotoURL: e.PhotoURL, PhotoAttribution: e.PhotoAttribution,
		})
	}
	c.JSON(http.StatusOK, dto.PlaceEntrancesResponse{
		PlaceID: place.PlaceID, Name: place.Name, Fallback: place.Fallback, Entrances: entrances,
	})
}

// writePlacesError writes err like httperror.Write, except that MAPS_UNAVAILABLE is 502 here:
// the places contract lists 502, while POST /bookings answers 503 (plan T-12 D2, README G-8).
func writePlacesError(c *gin.Context, err error) {
	if errors.Is(err, model.ErrMapsUnavailable) {
		httperror.WriteWithStatus(c, err, http.StatusBadGateway)
		return
	}
	httperror.Write(c, err)
}
