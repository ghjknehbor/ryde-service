package media

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"ryde-service/internal/model"
)

const (
	// PhotoRoute is where the service serves the photos, under the API prefix; the link of a photo
	// is the public base URL + "/api/v1" + PhotoRoute + "/" + file name.
	PhotoRoute = "/media/profile-photos"

	photoNameBytes = 16 // 128 random bits: a link cannot be guessed
	photoExt       = ".jpg"
	tempPattern    = ".upload-*"

	dirPerm  fs.FileMode = 0o750
	filePerm fs.FileMode = 0o640
)

// photoName is the only file name the store writes or serves: 32 lower-case hex digits and .jpg.
// Anything else (dots, slashes, other names) is never a path into the photo directory.
var photoName = regexp.MustCompile(`^[0-9a-f]{32}\.jpg$`)

// LocalPhotoStore keeps profile photos as files in one directory (README decision D1): in Docker
// the ryde-photos volume, with `go run` a folder on the local disk. It works for a single instance
// only: a second instance would not see the files of the first (README gap G-48).
type LocalPhotoStore struct {
	dir     string
	baseURL string // public link prefix, without a trailing slash
}

// NewLocalPhotoStore returns a store writing to dir (created when missing) whose links start
// with photoBaseURL, e.g. "https://api.ryde.example/api/v1/media/profile-photos".
func NewLocalPhotoStore(dir, photoBaseURL string) (*LocalPhotoStore, error) {
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("media: create photo directory: %w", err)
	}
	return &LocalPhotoStore{dir: dir, baseURL: strings.TrimRight(photoBaseURL, "/")}, nil
}

// Save writes a photo under a new random name and returns its public link. The file is written
// to a temporary name first and renamed, so a half-written photo is never served.
func (s *LocalPhotoStore) Save(photo []byte) (string, error) {
	raw := make([]byte, photoNameBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("media: generate photo name: %w", err)
	}
	name := hex.EncodeToString(raw) + photoExt

	tmp, err := os.CreateTemp(s.dir, tempPattern)
	if err != nil {
		return "", fmt.Errorf("media: create photo file: %w", err)
	}
	tmpPath := tmp.Name()
	_, writeErr := tmp.Write(photo)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr, os.Chmod(tmpPath, filePerm)); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("media: write photo: %w", err)
	}
	if err := os.Rename(tmpPath, filepath.Join(s.dir, name)); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("media: store photo: %w", err)
	}
	return s.baseURL + "/" + name, nil
}

// Delete removes the photo behind link. A link this store did not issue (another host, a photo
// set before uploads existed) and a file that is already gone are ignored: there is nothing of
// ours to remove.
func (s *LocalPhotoStore) Delete(link string) error {
	name, ok := strings.CutPrefix(link, s.baseURL+"/")
	if !ok || !photoName.MatchString(name) {
		return nil
	}
	if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("media: delete photo: %w", err)
	}
	return nil
}

// Path returns the file path of the photo with this file name, or model.ErrPhotoNotFound for a
// name the store never issues (which also stops path traversal) or a missing file.
func (s *LocalPhotoStore) Path(name string) (string, error) {
	if !photoName.MatchString(name) {
		return "", model.ErrPhotoNotFound
	}
	path := filepath.Join(s.dir, name)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", model.ErrPhotoNotFound
	}
	if err != nil {
		return "", fmt.Errorf("media: open photo: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", model.ErrPhotoNotFound
	}
	return path, nil
}
