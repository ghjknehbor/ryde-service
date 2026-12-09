// Package media handles uploaded profile photos: it checks and re-encodes them (photo.go) and
// keeps them on the local disk of the service (local_store.go).
package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png" // registers PNG with image.Decode; JPEG is registered by image/jpeg above
	"io"
	"net/http"

	"ryde-service/internal/model"
)

const (
	// jpegQuality keeps faces sharp at about a tenth of the size of a phone camera's file.
	jpegQuality = 85

	formatJPEG = "jpeg"
	formatPNG  = "png"
)

// NormalizePhoto reads an uploaded photo and returns it re-encoded as JPEG.
//
// Re-encoding keeps only the pixels: EXIF and other metadata (camera, GPS position) are dropped,
// and a file that only claims to be an image cannot be served back as anything else.
// The size is checked from the header before the pixels are decoded, so a small file that
// declares a huge image (a decompression bomb) is refused without allocating it.
//
// Errors: model.ErrPhotoTooLarge over model.MaxPhotoBytes (also when r stops at an
// http.MaxBytesReader limit); model.ErrPhotoInvalid for anything that is not a JPEG or PNG within
// model.MaxPhotoSidePx in both directions.
func NormalizePhoto(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, model.MaxPhotoBytes+1))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, model.ErrPhotoTooLarge
	}
	if err != nil {
		return nil, fmt.Errorf("media: read photo: %w", err)
	}
	if len(data) > model.MaxPhotoBytes {
		return nil, model.ErrPhotoTooLarge
	}

	header, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != formatJPEG && format != formatPNG) {
		return nil, model.ErrPhotoInvalid
	}
	if header.Width < 1 || header.Height < 1 ||
		header.Width > model.MaxPhotoSidePx || header.Height > model.MaxPhotoSidePx {
		return nil, model.ErrPhotoInvalid
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, model.ErrPhotoInvalid
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, onWhite(img), &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("media: encode photo: %w", err)
	}
	return out.Bytes(), nil
}

// onWhite paints img over a white background. JPEG has no transparency, and without this the
// transparent parts of a PNG would turn black.
func onWhite(img image.Image) image.Image {
	bounds := img.Bounds()
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, image.White, image.Point{}, draw.Src)
	draw.Draw(canvas, bounds, img, bounds.Min, draw.Over)
	return canvas
}
