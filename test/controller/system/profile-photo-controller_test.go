package system_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ryde-service/internal/controller/system"
	"ryde-service/internal/media"
	ct "ryde-service/test/controller/controllertest"
)

const photosBase = "http://localhost:8080/api/v1/media/profile-photos"

func newPhotoRouter(t *testing.T) (*gin.Engine, *media.LocalPhotoStore) {
	t.Helper()
	store, err := media.NewLocalPhotoStore(filepath.Join(t.TempDir(), "photos"), photosBase)
	if err != nil {
		t.Fatal(err)
	}
	router := ct.NewRouter()
	system.NewProfilePhotoController(store).RegisterRoutes(router.Group(ct.APIPrefix))
	return router, store
}

func TestProfilePhoto_ServesStoredPhoto(t *testing.T) {
	router, store := newPhotoRouter(t)
	link, err := store.Save([]byte("\xff\xd8jpeg"))
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(link, "http://localhost:8080")

	rec := ct.DoRequest(router, http.MethodGet, path, "")

	ct.AssertResponse(t, rec, http.StatusOK, "")
	if rec.Body.String() != "\xff\xd8jpeg" {
		t.Errorf("body = %q, want the stored file", rec.Body)
	}
	for header, want := range map[string]string{
		"Content-Type":           "image/jpeg",
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "public, max-age=31536000, immutable",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestProfilePhoto_UnknownOrForeignNamesAre404(t *testing.T) {
	router, _ := newPhotoRouter(t)

	for _, name := range []string{
		"0123456789abcdef0123456789abcdef.jpg", // well formed, never stored
		"secret.jpg",
		"%2e%2e",
	} {
		rec := ct.DoRequest(router, http.MethodGet, ct.APIPrefix+"/media/profile-photos/"+name, "")
		ct.AssertResponse(t, rec, http.StatusNotFound, `"NOT_FOUND"`)
	}

	// An escaped slash decodes into a path no route matches: Gin's own 404, and no file is read.
	rec := ct.DoRequest(router, http.MethodGet, ct.APIPrefix+"/media/profile-photos/..%2f..%2fgo.mod", "")
	ct.AssertResponse(t, rec, http.StatusNotFound, "")
	if strings.Contains(rec.Body.String(), "module ryde-service") {
		t.Error("a path outside the photo directory was served")
	}
}

func TestProfilePhoto_RemovedPhotoIs404(t *testing.T) {
	router, store := newPhotoRouter(t)
	link, _ := store.Save([]byte("x"))
	if err := store.Delete(link); err != nil {
		t.Fatal(err)
	}

	rec := ct.DoRequest(router, http.MethodGet, strings.TrimPrefix(link, "http://localhost:8080"), "")

	ct.AssertResponse(t, rec, http.StatusNotFound, `"NOT_FOUND"`)
}
