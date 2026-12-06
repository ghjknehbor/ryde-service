package model

// Place is a search result from Google Places: what the app needs to fill the pickup or
// destination field. Nothing here is stored.
type Place struct {
	PlaceID  string // Google place ID
	Name     string
	Address  string
	Location LatLng
}

// Destination is what Google knows about how to arrive at a place: its name and its entrances.
type Destination struct {
	Name      string
	Entrances []GoogleEntrance
}

// GoogleEntrance is one entrance as Google returns it, before the service orders and labels it.
type GoogleEntrance struct {
	DisplayName string // often empty: Google names only some entrances
	Location    LatLng
	Preferred   bool                 // Google's PREFERRED tag: likely gives physical access to the place
	Thumbnail   *StreetViewThumbnail // nil when Google has no Street View image of the entrance
}

// StreetViewThumbnail is the Street View view of an entrance: which panorama, which direction
// and the suggested image size. Panorama IDs change over time, so it is never stored.
type StreetViewThumbnail struct {
	Pano       string
	WidthPx    int
	HeightPx   int
	HeadingDeg float64
	PitchDeg   float64
	FOVDeg     float64
}

// PlaceEntrances is the answer of the entrances use case. Fallback is true when no entrance is
// known: the app then asks the passenger to drop a pin and add a note.
type PlaceEntrances struct {
	PlaceID   string
	Name      string
	Fallback  bool
	Entrances []Entrance
}

// Entrance is a pickup entrance as the app shows it. PhotoURL and PhotoAttribution are empty
// when there is no photo; the photo link is built fresh on each call.
type Entrance struct {
	ID               string // ent_1, ent_2 … in display order; only valid for this answer
	Label            string
	Location         LatLng
	PhotoURL         string
	PhotoAttribution string
}
