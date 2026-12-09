// Package profile holds the profile endpoints passenger and driver share: the photo upload and
// removal. Like controller/auth, it is mounted by each role's controller under its own prefix and
// token, which also writes the role's profile as the response.
package profile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/httperror"
	"ryde-service/internal/middleware"
	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	// PhotoPath is the photo route under a role's /me group.
	PhotoPath = "/photo"
	// PhotoBodyBytes is the body cap of a photo upload: the photo plus room for the multipart
	// envelope (boundaries and part headers).
	PhotoBodyBytes = model.MaxPhotoBytes + multipartOverheadBytes

	multipartOverheadBytes = 64 << 10
	photoField             = "photo"
	// multipartMemoryBytes keeps the whole capped upload in memory: no temporary files.
	multipartMemoryBytes = PhotoBodyBytes
)

// AccountUseCase is what the role profile controllers need to change the shared account fields
// and the photo; service.ProfileService, bound to the role, satisfies it.
type AccountUseCase interface {
	UpdateAccount(ctx context.Context, id string, in service.ProfileChangesInput) error
	SetPhoto(ctx context.Context, id string, upload io.Reader) error
	RemovePhoto(ctx context.Context, id string) error
}

// PhotoEndpoints serves PUT and DELETE <me>/photo. After a change it calls writeProfile, which
// answers with the role's whole profile.
type PhotoEndpoints struct {
	account      AccountUseCase
	writeProfile gin.HandlerFunc
}

// NewPhotoEndpoints returns the photo endpoints; writeProfile writes the 200 profile response.
func NewPhotoEndpoints(account AccountUseCase, writeProfile gin.HandlerFunc) *PhotoEndpoints {
	return &PhotoEndpoints{account: account, writeProfile: writeProfile}
}

// RegisterRoutes mounts PUT and DELETE /photo on the role's /me group, which carries the token check.
func (e *PhotoEndpoints) RegisterRoutes(me *gin.RouterGroup) {
	me.PUT(PhotoPath, e.upload)
	me.DELETE(PhotoPath, e.remove)
}

// upload handles PUT <me>/photo: a multipart body with the photo in the field "photo".
func (e *PhotoEndpoints) upload(c *gin.Context) {
	if err := c.Request.ParseMultipartForm(multipartMemoryBytes); err != nil {
		httperror.Write(c, uploadError(err))
		return
	}
	defer func() { _ = c.Request.MultipartForm.RemoveAll() }()
	file, _, err := c.Request.FormFile(photoField)
	if err != nil {
		httperror.Write(c, uploadError(err))
		return
	}
	defer file.Close()

	if err := e.account.SetPhoto(c.Request.Context(), middleware.UserID(c), file); err != nil {
		httperror.Write(c, err)
		return
	}
	e.writeProfile(c)
}

// remove handles DELETE <me>/photo.
func (e *PhotoEndpoints) remove(c *gin.Context) {
	if err := e.account.RemovePhoto(c.Request.Context(), middleware.UserID(c)); err != nil {
		httperror.Write(c, err)
		return
	}
	e.writeProfile(c)
}

// uploadError tells a body over the cap (413) from a body that is not a multipart form with a
// "photo" file (400).
func uploadError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return model.ErrPhotoTooLarge
	}
	return fmt.Errorf("%w: send the photo as multipart/form-data in the field %q", model.ErrPhotoInvalid, photoField)
}
