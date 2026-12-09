package media_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ryde-service/internal/media"
	"ryde-service/internal/model"
)

// exifMarker starts the APP1 segment that carries EXIF data, GPS position included.
const exifMarker = "Exif\x00\x00"

func TestNormalizePhoto_StripsEXIFFromJPEG(t *testing.T) {
	photo := withEXIF(t, encodeJPEG(t, solid(40, 30, color.RGBA{R: 200, A: 255})))
	if !bytes.Contains(photo, []byte(exifMarker)) {
		t.Fatal("test photo has no EXIF segment")
	}

	out, err := media.NormalizePhoto(bytes.NewReader(photo))

	if err != nil {
		t.Fatalf("NormalizePhoto: %v", err)
	}
	if bytes.Contains(out, []byte(exifMarker)) {
		t.Error("output still carries the EXIF segment")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "jpeg" || cfg.Width != 40 || cfg.Height != 30 {
		t.Errorf("output = %s %dx%d, %v; want a 40x30 jpeg", format, cfg.Width, cfg.Height, err)
	}
}

func TestNormalizePhoto_PNGBecomesJPEGOnWhite(t *testing.T) {
	transparent := image.NewNRGBA(image.Rect(0, 0, 10, 10)) // every pixel fully transparent
	var in bytes.Buffer
	if err := png.Encode(&in, transparent); err != nil {
		t.Fatal(err)
	}

	out, err := media.NormalizePhoto(&in)

	if err != nil {
		t.Fatalf("NormalizePhoto: %v", err)
	}
	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil || format != "jpeg" {
		t.Fatalf("output format = %s, %v; want jpeg", format, err)
	}
	r, g, b, _ := img.At(5, 5).RGBA()
	if r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Errorf("transparent pixel became (%d,%d,%d), want white", r>>8, g>>8, b>>8)
	}
}

func TestNormalizePhoto_RefusesBadInput(t *testing.T) {
	var gifBytes bytes.Buffer
	if err := gif.Encode(&gifBytes, solid(4, 4, color.RGBA{B: 255, A: 255}), nil); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		photo []byte
		want  error
	}{
		{name: "not an image", photo: []byte("<html>hello</html>"), want: model.ErrPhotoInvalid},
		{name: "empty", photo: nil, want: model.ErrPhotoInvalid},
		{name: "gif", photo: gifBytes.Bytes(), want: model.ErrPhotoInvalid},
		{name: "too wide", photo: encodePNG(t, solid(model.MaxPhotoSidePx+1, 1, color.Black)), want: model.ErrPhotoInvalid},
		{name: "too high", photo: encodePNG(t, solid(1, model.MaxPhotoSidePx+1, color.Black)), want: model.ErrPhotoInvalid},
		{name: "damaged jpeg", photo: encodeJPEG(t, solid(40, 30, color.Black))[:60], want: model.ErrPhotoInvalid},
		{name: "over 5 MiB", photo: bytes.Repeat([]byte{0}, model.MaxPhotoBytes+1), want: model.ErrPhotoTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := media.NormalizePhoto(bytes.NewReader(tt.photo))

			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestNormalizePhoto_MaxPixelsAccepted(t *testing.T) {
	photo := encodePNG(t, solid(model.MaxPhotoSidePx, 1, color.Black))

	if _, err := media.NormalizePhoto(bytes.NewReader(photo)); err != nil {
		t.Errorf("a %d px wide photo: %v, want accepted", model.MaxPhotoSidePx, err)
	}
}

// TestNormalizePhoto_BodyCapIsTooLarge: the router's body cap stops the read early; that is a
// photo that is too large, not a server error.
func TestNormalizePhoto_BodyCapIsTooLarge(t *testing.T) {
	capped := http.MaxBytesReader(httptest.NewRecorder(), io.NopCloser(strings.NewReader(strings.Repeat("x", 100))), 10)

	_, err := media.NormalizePhoto(capped)

	if !errors.Is(err, model.ErrPhotoTooLarge) {
		t.Errorf("err = %v, want ErrPhotoTooLarge", err)
	}
}

func solid(w, h int, c color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	return img
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withEXIF puts an APP1 (EXIF) segment right after the JPEG start marker, as cameras do.
func withEXIF(t *testing.T, jpg []byte) []byte {
	t.Helper()
	payload := []byte(exifMarker + "GPS -6.2000 106.8166")
	length := len(payload) + 2 // the length field counts itself
	segment := append([]byte{0xFF, 0xE1, byte(length >> 8), byte(length)}, payload...)
	out := append([]byte{}, jpg[:2]...) // SOI
	out = append(out, segment...)
	return append(out, jpg[2:]...)
}
