package dto

// PlaceSearchQuery is the query of GET /api/v1/places/search. The minimum length of Q is checked
// by the service, which answers QUERY_TOO_SHORT as the contract asks; the binding only caps it.
// The coordinate range is checked by the service too (one home, service.validCoordinates); the
// binding only requires both or neither. Lat and Lng are pointers so that 0 (a valid coordinate)
// is not taken as missing; the json tags name the fields in binding errors.
type PlaceSearchQuery struct {
	Q   string   `form:"q" json:"q" binding:"max=200"`
	Lat *float64 `form:"lat" json:"lat" binding:"required_with=Lng"`
	Lng *float64 `form:"lng" json:"lng" binding:"required_with=Lat"`
}

// PlaceSearchResponse is the 200 body of GET /api/v1/places/search.
type PlaceSearchResponse struct {
	Results []PlaceResponse `json:"results"`
}

// PlaceResponse is one search result.
type PlaceResponse struct {
	PlaceID string  `json:"place_id"`
	Name    string  `json:"name"`
	Address string  `json:"address"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
}

// PlaceEntrancesResponse is the 200 body of GET /api/v1/places/{place_id}/entrances.
// Entrances is empty, never null, when Fallback is true.
type PlaceEntrancesResponse struct {
	PlaceID   string             `json:"place_id"`
	Name      string             `json:"name"`
	Fallback  bool               `json:"fallback"`
	Entrances []EntranceResponse `json:"entrances"`
}

// EntranceResponse is one pickup entrance. The photo fields are left out when there is no photo.
type EntranceResponse struct {
	EntranceID       string  `json:"entrance_id"`
	Label            string  `json:"label"`
	Lat              float64 `json:"lat"`
	Lng              float64 `json:"lng"`
	PhotoURL         string  `json:"photo_url,omitempty"`
	PhotoAttribution string  `json:"photo_attribution,omitempty"`
}
