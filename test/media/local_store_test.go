package media_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ryde-service/internal/media"
	"ryde-service/internal/model"
)

const baseURL = "https://api.example/api/v1/media/profile-photos"

var issuedLink = regexp.MustCompile(`^` + regexp.QuoteMeta(baseURL) + `/[0-9a-f]{32}\.jpg$`)

func newStore(t *testing.T) (*media.LocalPhotoStore, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "photos") // missing: the store creates it
	store, err := media.NewLocalPhotoStore(dir, baseURL+"/")
	if err != nil {
		t.Fatalf("NewLocalPhotoStore: %v", err)
	}
	return store, dir
}

func TestLocalPhotoStore_SaveServeDelete(t *testing.T) {
	store, dir := newStore(t)

	link, err := store.Save([]byte("jpeg bytes"))
	if err != nil || !issuedLink.MatchString(link) {
		t.Fatalf("Save = %q, %v; want a link under the base URL with a random .jpg name", link, err)
	}
	name := link[strings.LastIndex(link, "/")+1:]

	path, err := store.Path(name)
	if err != nil || filepath.Dir(path) != dir {
		t.Fatalf("Path = %q, %v; want a file in %s", path, err, dir)
	}
	if got, _ := os.ReadFile(path); string(got) != "jpeg bytes" {
		t.Errorf("file = %q", got)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".upload-*")); len(leftovers) != 0 {
		t.Errorf("temporary files left: %v", leftovers)
	}

	if err := store.Delete(link); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Path(name); !errors.Is(err, model.ErrPhotoNotFound) {
		t.Errorf("Path after delete: %v, want ErrPhotoNotFound", err)
	}
	if err := store.Delete(link); err != nil {
		t.Errorf("second Delete: %v, want nil (already gone)", err)
	}
}

func TestLocalPhotoStore_NamesAreUnique(t *testing.T) {
	store, _ := newStore(t)
	first, _ := store.Save([]byte("a"))
	second, _ := store.Save([]byte("a"))
	if first == second {
		t.Errorf("two saves gave the same link %s", first)
	}
}

func TestLocalPhotoStore_PathRefusesForeignNames(t *testing.T) {
	store, dir := newStore(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "secret.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{
		"../secret.jpg",
		"..%2fsecret.jpg",
		"secret.jpg",
		"0123456789abcdef0123456789ABCDEF.jpg", // upper case is never issued
		"0123456789abcdef0123456789abcdef.png",
		"0123456789abcdef0123456789abcdef.jpg/",
		"",
	} {
		if _, err := store.Path(name); !errors.Is(err, model.ErrPhotoNotFound) {
			t.Errorf("Path(%q) = %v, want ErrPhotoNotFound", name, err)
		}
	}
}

// TestLocalPhotoStore_DeleteIgnoresForeignLinks: a link the store did not issue never removes a file.
func TestLocalPhotoStore_DeleteIgnoresForeignLinks(t *testing.T) {
	store, dir := newStore(t)
	link, _ := store.Save([]byte("keep"))
	name := link[strings.LastIndex(link, "/")+1:]

	for _, foreign := range []string{
		"https://other.example/api/v1/media/profile-photos/" + name,
		baseURL + "/../photos/" + name,
		baseURL + "/" + name + "?x=1",
		"",
	} {
		if err := store.Delete(foreign); err != nil {
			t.Errorf("Delete(%q) = %v", foreign, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Errorf("file removed by a foreign link: %v", err)
	}
}
