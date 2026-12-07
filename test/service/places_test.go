package service_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const placeID = "ChIJ_example_aeon_bsd"

// fakePlaceFinder is a service.PlaceFinder with canned answers that records what it was asked.
type fakePlaceFinder struct {
	places    []model.Place
	dest      model.Destination
	destFound bool
	name      string
	err       error // returned by every call
	nameErr   error // returned by PlaceName only

	searchCalls int
	destCalls   int
	nameCalls   int
	query       string
	bias        *model.LatLng
}

func (f *fakePlaceFinder) SearchText(_ context.Context, query string, bias *model.LatLng) ([]model.Place, error) {
	f.searchCalls++
	f.query, f.bias = query, bias
	return f.places, f.err
}

func (f *fakePlaceFinder) PlaceName(context.Context, string) (string, error) {
	f.nameCalls++
	if f.nameErr != nil {
		return "", f.nameErr
	}
	return f.name, f.err
}

func (f *fakePlaceFinder) Destination(context.Context, string) (model.Destination, bool, error) {
	f.destCalls++
	return f.dest, f.destFound, f.err
}

// fakePhotoLinker returns "photo:<pano>" for every thumbnail.
type fakePhotoLinker struct{}

func (fakePhotoLinker) URL(t model.StreetViewThumbnail) string { return "photo:" + t.Pano }

func TestPlaceSearch_PassesTrimmedQueryAndBias(t *testing.T) {
	want := []model.Place{{PlaceID: placeID, Name: "AEON Mall BSD City"}}
	finder := &fakePlaceFinder{places: want}
	bias := &model.LatLng{Lat: -6.30212, Lng: 106.6419}

	got, err := service.NewPlaceService(finder, nil).Search(context.Background(), "  aeon bsd ", bias)

	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Search() = %v, %v; want the finder's places", got, err)
	}
	if finder.query != "aeon bsd" || finder.bias != bias {
		t.Errorf("finder got %q, %v; want the trimmed query and the bias", finder.query, finder.bias)
	}
}

func TestPlaceSearch_QueryTooShort(t *testing.T) {
	for _, query := range []string{"", "a", "   a  ", "é"} {
		t.Run(query, func(t *testing.T) {
			finder := &fakePlaceFinder{}

			_, err := service.NewPlaceService(finder, nil).Search(context.Background(), query, nil)

			if !errors.Is(err, model.ErrQueryTooShort) || finder.searchCalls != 0 {
				t.Errorf("Search(%q) error = %v, Google calls %d; want ErrQueryTooShort and no call", query, err, finder.searchCalls)
			}
		})
	}
}

func TestPlaceSearch_TwoCharactersCountedAsRunes(t *testing.T) {
	finder := &fakePlaceFinder{}

	_, err := service.NewPlaceService(finder, nil).Search(context.Background(), "日本", nil)

	if err != nil || finder.searchCalls != 1 {
		t.Errorf("Search() error = %v, calls %d; want two multi-byte characters accepted", err, finder.searchCalls)
	}
}

func TestPlaceSearch_InvalidBias(t *testing.T) {
	for _, bias := range []model.LatLng{{Lat: 90.1, Lng: 0}, {Lat: -91, Lng: 0}, {Lat: 0, Lng: 180.5}, {Lat: 0, Lng: -181}} {
		finder := &fakePlaceFinder{}

		_, err := service.NewPlaceService(finder, nil).Search(context.Background(), "aeon", &bias)

		if !errors.Is(err, model.ErrInvalidInput) || finder.searchCalls != 0 {
			t.Errorf("Search(bias %+v) error = %v, calls %d; want ErrInvalidInput and no call", bias, err, finder.searchCalls)
		}
	}
}

func TestPlaceSearch_GoogleError(t *testing.T) {
	finder := &fakePlaceFinder{err: model.ErrMapsUnavailable}

	_, err := service.NewPlaceService(finder, nil).Search(context.Background(), "aeon", nil)

	if !errors.Is(err, model.ErrMapsUnavailable) {
		t.Errorf("Search() error = %v, want ErrMapsUnavailable", err)
	}
}

func TestPlaceEntrances_OrdersLabelsAndLinksPhotos(t *testing.T) {
	thumb := &model.StreetViewThumbnail{Pano: "pano-lobby"}
	finder := &fakePlaceFinder{destFound: true, dest: model.Destination{Name: "AEON Mall BSD City", Entrances: []model.GoogleEntrance{
		{Location: model.LatLng{Lat: 1, Lng: 1}},
		{DisplayName: "Main Lobby", Location: model.LatLng{Lat: 2, Lng: 2}, Preferred: true, Thumbnail: thumb},
		{DisplayName: "Jl. BSD Raya Utama", Location: model.LatLng{Lat: 3, Lng: 3}},
	}}}

	got, err := service.NewPlaceService(finder, fakePhotoLinker{}).Entrances(context.Background(), placeID)

	if err != nil {
		t.Fatalf("Entrances() error = %v", err)
	}
	want := model.PlaceEntrances{PlaceID: placeID, Name: "AEON Mall BSD City", Fallback: false, Entrances: []model.Entrance{
		{ID: "ent_1", Label: "Main Lobby", Location: model.LatLng{Lat: 2, Lng: 2}, PhotoURL: "photo:pano-lobby", PhotoAttribution: "Photo: Google"},
		{ID: "ent_2", Label: "Entrance 2", Location: model.LatLng{Lat: 1, Lng: 1}},
		{ID: "ent_3", Label: "Jl. BSD Raya Utama", Location: model.LatLng{Lat: 3, Lng: 3}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Entrances() =\n%+v\nwant preferred first, Google's order otherwise, labels by position, photo only with a thumbnail:\n%+v", got, want)
	}
	if finder.nameCalls != 0 {
		t.Errorf("PlaceName called %d times, want 0 when Google returned a destination", finder.nameCalls)
	}
}

func TestPlaceEntrances_NoPhotoWithoutLinker(t *testing.T) {
	finder := &fakePlaceFinder{destFound: true, dest: model.Destination{Name: "AEON", Entrances: []model.GoogleEntrance{
		{DisplayName: "Main Lobby", Thumbnail: &model.StreetViewThumbnail{Pano: "pano"}},
	}}}

	got, err := service.NewPlaceService(finder, nil).Entrances(context.Background(), placeID)

	if err != nil || got.Entrances[0].PhotoURL != "" || got.Entrances[0].PhotoAttribution != "" {
		t.Errorf("Entrances() = %+v, %v; want no photo fields when Street View is not configured", got, err)
	}
}

func TestPlaceEntrances_FallbackWhenNoEntrances(t *testing.T) {
	finder := &fakePlaceFinder{destFound: true, dest: model.Destination{Name: "Jl. Kenanga 12"}}

	got, err := service.NewPlaceService(finder, nil).Entrances(context.Background(), placeID)

	if err != nil || !got.Fallback || got.Name != "Jl. Kenanga 12" || got.Entrances == nil || len(got.Entrances) != 0 {
		t.Errorf("Entrances() = %+v, %v; want fallback with the name and an empty, non-nil list", got, err)
	}
}

func TestPlaceEntrances_NoDestinationLooksUpName(t *testing.T) {
	finder := &fakePlaceFinder{destFound: false, name: "BSD City"}

	got, err := service.NewPlaceService(finder, nil).Entrances(context.Background(), placeID)

	if err != nil || !got.Fallback || got.Name != "BSD City" || got.PlaceID != placeID || finder.nameCalls != 1 {
		t.Errorf("Entrances() = %+v, %v, name lookups %d; want fallback with the looked-up name", got, err, finder.nameCalls)
	}
}

func TestPlaceEntrances_Errors(t *testing.T) {
	tests := []struct {
		name    string
		finder  *fakePlaceFinder
		wantErr error
	}{
		{name: "destination unknown", finder: &fakePlaceFinder{err: model.ErrPlaceNotFound}, wantErr: model.ErrPlaceNotFound},
		{name: "destination google down", finder: &fakePlaceFinder{err: model.ErrMapsUnavailable}, wantErr: model.ErrMapsUnavailable},
		{name: "name lookup unknown", finder: &fakePlaceFinder{nameErr: model.ErrPlaceNotFound}, wantErr: model.ErrPlaceNotFound},
		{name: "name lookup google down", finder: &fakePlaceFinder{nameErr: model.ErrMapsUnavailable}, wantErr: model.ErrMapsUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := service.NewPlaceService(tt.finder, nil).Entrances(context.Background(), placeID)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Entrances() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestPlaceEntrances_MalformedIDNeverReachesGoogle(t *testing.T) {
	for _, id := range []string{"", "ChIJ/../x", "a b", "ChIJ?x=1", string(make([]byte, 256))} {
		finder := &fakePlaceFinder{}

		_, err := service.NewPlaceService(finder, nil).Entrances(context.Background(), id)

		if !errors.Is(err, model.ErrPlaceNotFound) || finder.destCalls+finder.nameCalls != 0 {
			t.Errorf("Entrances(%q) error = %v, Google calls %d; want ErrPlaceNotFound and no call", id, err, finder.destCalls+finder.nameCalls)
		}
	}
}
