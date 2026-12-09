package system

import (
	"github.com/gin-gonic/gin"

	"ryde-service/internal/httperror"
	"ryde-service/internal/media"
)

const (
	photoFileNameKey  = "file_name"
	photoFileNamePath = media.PhotoRoute + "/:" + photoFileNameKey

	headerCacheControl   = "Cache-Control"
	headerContentOptions = "X-Content-Type-Options"
	// A photo's link changes with every upload and its file never changes, so it may be cached
	// for a year. A removed photo still lives in caches until then (README gap G-50).
	photoCacheControl = "public, max-age=31536000, immutable"
	noSniff           = "nosniff"
)

// PhotoFiles finds the file of a profile photo; media.LocalPhotoStore satisfies it.
type PhotoFiles interface {
	Path(name string) (string, error)
}

// ProfilePhotoController serves the public profile photo links of passengers and drivers
// (GET /media/profile-photos/{file_name}, passenger_profile.yaml). No token: image loaders in the
// apps send none, and a link cannot be guessed (README A3).
type ProfilePhotoController struct {
	files PhotoFiles
}

// NewProfilePhotoController returns a controller serving the photos of files.
func NewProfilePhotoController(files PhotoFiles) *ProfilePhotoController {
	return &ProfilePhotoController{files: files}
}

// RegisterRoutes mounts GET /media/profile-photos/:file_name on the given group (e.g. /api/v1).
func (ctrl *ProfilePhotoController) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET(photoFileNamePath, ctrl.photo)
}

// photo sends the JPEG, or 404 NOT_FOUND for an unknown or malformed name.
func (ctrl *ProfilePhotoController) photo(c *gin.Context) {
	path, err := ctrl.files.Path(c.Param(photoFileNameKey))
	if err != nil {
		httperror.Write(c, err)
		return
	}
	c.Header(headerCacheControl, photoCacheControl)
	c.Header(headerContentOptions, noSniff)
	c.File(path) // the .jpg extension sets Content-Type image/jpeg
}
