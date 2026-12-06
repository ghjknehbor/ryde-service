package maps_test

import (
	"encoding/base64"
	"errors"
	"net/url"
	"testing"

	"ryde-service/internal/maps"
	"ryde-service/internal/model"
)

// TestSign_GoogleExample checks the algorithm against the example in Google's
// "Digital signature" guide (Maps Static / Street View Static API).
func TestSign_GoogleExample(t *testing.T) {
	secret, err := base64.URLEncoding.DecodeString("vNIXE0xscrmjlyV-12Nj_BvUPaw=")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://maps.googleapis.com/maps/api/geocode/json?address=New+York&client=clientID")

	signed := maps.Sign(*u, secret)

	want := "https://maps.googleapis.com/maps/api/geocode/json?address=New+York&client=clientID&signature=chaRF2hTJKOScPr-RQCEhZbSzIE="
	if signed != want {
		t.Errorf("Sign() = %s, want %s", signed, want)
	}
}

func TestStreetViewSigner_URL(t *testing.T) {
	signer, err := maps.NewStreetViewSigner("sv-key", []byte("secret"), "")
	if err != nil {
		t.Fatal(err)
	}

	link := signer.URL(model.StreetViewThumbnail{Pano: "pano-1", WidthPx: 400, HeightPx: 300, HeadingDeg: 331.5, PitchDeg: -2, FOVDeg: 60})

	u, err := url.Parse(link)
	if err != nil {
		t.Fatalf("URL() = %q, not a URL: %v", link, err)
	}
	q := u.Query()
	if u.Scheme+"://"+u.Host+u.Path != maps.DefaultStreetViewEndpoint {
		t.Errorf("URL() = %s, want the Street View Static endpoint", link)
	}
	want := map[string]string{"size": "400x300", "pano": "pano-1", "heading": "331.5", "pitch": "-2", "fov": "60",
		"return_error_code": "true", "key": "sv-key"}
	for name, value := range want {
		if q.Get(name) != value {
			t.Errorf("%s = %q, want %q", name, q.Get(name), value)
		}
	}
	unsigned := *u
	q.Del("signature")
	unsigned.RawQuery = q.Encode()
	if maps.Sign(unsigned, []byte("secret")) != link {
		t.Errorf("URL() = %s, want the signature over the other parameters as the last parameter", link)
	}
}

func TestNewStreetViewSigner_NotConfigured(t *testing.T) {
	for _, tt := range []struct {
		name   string
		key    string
		secret []byte
	}{
		{name: "no key", secret: []byte("secret")},
		{name: "no secret", key: "sv-key"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := maps.NewStreetViewSigner(tt.key, tt.secret, "")

			if !errors.Is(err, maps.ErrStreetViewNotConfigured) {
				t.Errorf("NewStreetViewSigner() error = %v, want ErrStreetViewNotConfigured", err)
			}
		})
	}
}
