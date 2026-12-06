package maps

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"ryde-service/internal/model"
)

const (
	// DefaultStreetViewEndpoint is the Street View Static API image method.
	DefaultStreetViewEndpoint = "https://maps.googleapis.com/maps/api/streetview"

	signatureParam = "signature"
	degreesFormat  = 'f'
	degreesBits    = 64
	anyPrecision   = -1
)

// ErrStreetViewNotConfigured is returned by NewStreetViewSigner without a key or secret.
var ErrStreetViewNotConfigured = errors.New("maps: street view key and signing secret are required")

// StreetViewSigner builds signed Street View Static API image links. The link is loaded by the
// app, so it carries a key of its own (restricted to the Street View Static API) and a
// signature: a leaked link opens only that one image, and changing any parameter breaks it.
type StreetViewSigner struct {
	apiKey   string
	secret   []byte // URL signing secret, already decoded from its URL-safe base64 form
	endpoint *url.URL
}

// NewStreetViewSigner returns a signer for the given key and decoded signing secret. An empty
// endpoint means DefaultStreetViewEndpoint; tests pass their own.
func NewStreetViewSigner(apiKey string, secret []byte, endpoint string) (*StreetViewSigner, error) {
	if apiKey == "" || len(secret) == 0 {
		return nil, ErrStreetViewNotConfigured
	}
	if endpoint == "" {
		endpoint = DefaultStreetViewEndpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("maps: street view endpoint: %w", err)
	}
	return &StreetViewSigner{apiKey: apiKey, secret: secret, endpoint: parsed}, nil
}

// URL returns the signed image link of the thumbnail. return_error_code makes Google answer 404
// instead of a grey placeholder when the panorama is gone, so the app can hide the photo.
func (s *StreetViewSigner) URL(t model.StreetViewThumbnail) string {
	query := url.Values{}
	query.Set("size", strconv.Itoa(t.WidthPx)+"x"+strconv.Itoa(t.HeightPx))
	query.Set("pano", t.Pano)
	query.Set("heading", formatDegrees(t.HeadingDeg))
	query.Set("pitch", formatDegrees(t.PitchDeg))
	query.Set("fov", formatDegrees(t.FOVDeg))
	query.Set("return_error_code", "true")
	query.Set("key", s.apiKey)

	u := *s.endpoint
	u.RawQuery = query.Encode()
	return Sign(u, s.secret)
}

// Sign appends Google's URL signature to u: HMAC-SHA1 with the decoded secret over the path and
// query, encoded as URL-safe base64. Exported so the algorithm can be checked against Google's
// published example.
func Sign(u url.URL, secret []byte) string {
	mac := hmac.New(sha1.New, secret)
	mac.Write([]byte(u.EscapedPath() + "?" + u.RawQuery))
	signature := base64.URLEncoding.EncodeToString(mac.Sum(nil))
	return u.String() + "&" + signatureParam + "=" + signature
}

func formatDegrees(deg float64) string {
	return strconv.FormatFloat(deg, degreesFormat, anyPrecision, degreesBits)
}
