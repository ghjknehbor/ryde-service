package controllertest

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http/httptest"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/service"
)

// FakeAccount is a profile.AccountUseCase that records what the profile controllers pass on and
// answers with Err. Shared by the passenger and driver profile controller tests.
type FakeAccount struct {
	Err error

	Changes []service.ProfileChangesInput
	Photos  [][]byte
	Removed int
	UserIDs []string
}

// UpdateAccount records the changes.
func (f *FakeAccount) UpdateAccount(_ context.Context, id string, in service.ProfileChangesInput) error {
	f.UserIDs = append(f.UserIDs, id)
	f.Changes = append(f.Changes, in)
	return f.Err
}

// SetPhoto reads and records the upload.
func (f *FakeAccount) SetPhoto(_ context.Context, id string, upload io.Reader) error {
	f.UserIDs = append(f.UserIDs, id)
	photo, err := io.ReadAll(upload)
	if err != nil {
		return err
	}
	f.Photos = append(f.Photos, photo)
	return f.Err
}

// RemovePhoto counts the call.
func (f *FakeAccount) RemovePhoto(_ context.Context, id string) error {
	f.UserIDs = append(f.UserIDs, id)
	f.Removed++
	return f.Err
}

// DoUpload sends PUT path with a multipart body holding content in the form field field, and
// the valid access token.
func DoUpload(router *gin.Engine, path, field string, content []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile(field, "photo.jpg")
	_, _ = part.Write(content)
	_ = form.Close()
	req := httptest.NewRequest("PUT", path, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+ValidAccess)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
