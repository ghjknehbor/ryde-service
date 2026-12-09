package service_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

const (
	profileAccountID = "acc-1"
	oldPhoto         = "https://api.example/photos/old.jpg"
	savedPhoto       = "https://api.example/photos/new.jpg"
)

// fakeProfileStore records what ProfileService stores and returns canned errors.
type fakeProfileStore struct {
	updateErr error
	photoErr  error
	current   *string // the photo link SetPhoto replaces

	updates []model.AccountChanges
	photos  []*string
	at      time.Time
}

func (f *fakeProfileStore) UpdateAccount(_ context.Context, _ string, c model.AccountChanges, at time.Time) error {
	f.updates = append(f.updates, c)
	f.at = at
	return f.updateErr
}

func (f *fakeProfileStore) SetPhoto(_ context.Context, _ string, link *string, _ time.Time) (*string, error) {
	if f.photoErr != nil {
		return nil, f.photoErr
	}
	f.photos = append(f.photos, link)
	previous := f.current
	f.current = link
	return previous, nil
}

// fakePhotoStorage records saved and deleted links.
type fakePhotoStorage struct {
	saveErr   error
	deleteErr error
	saved     [][]byte
	deleted   []string
}

func (f *fakePhotoStorage) Save(photo []byte) (string, error) {
	if f.saveErr != nil {
		return "", f.saveErr
	}
	f.saved = append(f.saved, photo)
	return savedPhoto, nil
}

func (f *fakePhotoStorage) Delete(link string) error {
	f.deleted = append(f.deleted, link)
	return f.deleteErr
}

func newProfileService(store *fakeProfileStore, photos *fakePhotoStorage) *service.ProfileService {
	return service.NewProfileService(store, fakeHasher{}, fakeCipher{}, photos, newTestClock().Clock())
}

func str(s string) *string { return &s }

func pngPhoto(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestProfile_UpdateAccountNormalizes(t *testing.T) {
	store := &fakeProfileStore{}

	err := newProfileService(store, &fakePhotoStorage{}).UpdateAccount(context.Background(), profileAccountID, service.ProfileChangesInput{
		FullName: str("  Rina Wijaya "), Email: str(" Rina@Example.COM "), Phone: str("0812-3456-789"),
		Password: str("n3w-secret-pass"), LicenceNumber: str(" 1234-5678 "),
	})

	if err != nil {
		t.Fatalf("UpdateAccount: %v", err)
	}
	if len(store.updates) != 1 {
		t.Fatalf("store called %d times, want 1", len(store.updates))
	}
	c := store.updates[0]
	if *c.FullName != "Rina Wijaya" || *c.Email != "rina@example.com" || *c.Phone != "+628123456789" ||
		*c.PasswordHash != fakeHash+"n3w-secret-pass" || *c.LicenceNumberEnc != "enc:1234-5678" {
		t.Errorf("changes = name %q email %q phone %q hash %q licence %q", *c.FullName, *c.Email, *c.Phone,
			*c.PasswordHash, *c.LicenceNumberEnc)
	}
	if !store.at.Equal(fixedNow) {
		t.Errorf("at = %v, want the clock's %v", store.at, fixedNow)
	}
}

func TestProfile_UpdateAccountLeavesUnsentFieldsNil(t *testing.T) {
	store := &fakeProfileStore{}

	err := newProfileService(store, &fakePhotoStorage{}).UpdateAccount(context.Background(), profileAccountID,
		service.ProfileChangesInput{FullName: str("Rina")})

	if err != nil || len(store.updates) != 1 {
		t.Fatalf("UpdateAccount = %v, %d store calls", err, len(store.updates))
	}
	c := store.updates[0]
	if c.Email != nil || c.Phone != nil || c.PasswordHash != nil || c.LicenceNumberEnc != nil {
		t.Errorf("changes = %+v; only the name is set", c)
	}
}

func TestProfile_UpdateAccountRefusals(t *testing.T) {
	tests := []struct {
		name string
		in   service.ProfileChangesInput
		want error
	}{
		{name: "nothing", in: service.ProfileChangesInput{}, want: model.ErrNothingToApply},
		{name: "blank name", in: service.ProfileChangesInput{FullName: str("   ")}, want: model.ErrInvalidInput},
		{name: "blank email", in: service.ProfileChangesInput{Email: str(" ")}, want: model.ErrInvalidInput},
		{name: "foreign phone", in: service.ProfileChangesInput{Phone: str("+15551234567")}, want: model.ErrInvalidInput},
		{name: "short password", in: service.ProfileChangesInput{Password: str("short")}, want: model.ErrWeakPassword},
		{name: "common password", in: service.ProfileChangesInput{Password: str("qwertyuiop")}, want: model.ErrWeakPassword},
		{name: "blank licence", in: service.ProfileChangesInput{LicenceNumber: str(" ")}, want: model.ErrInvalidInput},
		{name: "valid name, blank email", in: service.ProfileChangesInput{FullName: str("Rina"), Email: str("")}, want: model.ErrInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeProfileStore{}

			err := newProfileService(store, &fakePhotoStorage{}).UpdateAccount(context.Background(), profileAccountID, tt.in)

			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if len(store.updates) != 0 {
				t.Error("store called for refused input")
			}
		})
	}
}

func TestProfile_UpdateAccountStoreErrors(t *testing.T) {
	tests := []struct {
		name     string
		storeErr error
		want     error
	}{
		{name: "email taken", storeErr: model.ErrEmailTaken, want: model.ErrEmailTaken},
		{name: "phone taken", storeErr: model.ErrPhoneTaken, want: model.ErrPhoneTaken},
		{name: "account gone", storeErr: model.ErrAccountNotFound, want: model.ErrUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeProfileStore{updateErr: tt.storeErr}

			err := newProfileService(store, &fakePhotoStorage{}).UpdateAccount(context.Background(), profileAccountID,
				service.ProfileChangesInput{Email: str("a@example.com")})

			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestProfile_SetPhotoReplacesAndDeletesOld(t *testing.T) {
	store := &fakeProfileStore{current: str(oldPhoto)}
	photos := &fakePhotoStorage{}

	err := newProfileService(store, photos).SetPhoto(context.Background(), profileAccountID, bytes.NewReader(pngPhoto(t)))

	if err != nil {
		t.Fatalf("SetPhoto: %v", err)
	}
	if len(photos.saved) != 1 || !bytes.HasPrefix(photos.saved[0], []byte{0xFF, 0xD8}) {
		t.Errorf("saved %d files; want one JPEG (re-encoded)", len(photos.saved))
	}
	if store.current == nil || *store.current != savedPhoto {
		t.Errorf("stored link = %v, want %s", store.current, savedPhoto)
	}
	if len(photos.deleted) != 1 || photos.deleted[0] != oldPhoto {
		t.Errorf("deleted = %v, want the old photo", photos.deleted)
	}
}

func TestProfile_SetPhotoRefusesBadPhotoBeforeStoring(t *testing.T) {
	store := &fakeProfileStore{}
	photos := &fakePhotoStorage{}

	err := newProfileService(store, photos).SetPhoto(context.Background(), profileAccountID, strings.NewReader("not an image"))

	if !errors.Is(err, model.ErrPhotoInvalid) {
		t.Errorf("err = %v, want ErrPhotoInvalid", err)
	}
	if len(photos.saved) != 0 || len(store.photos) != 0 {
		t.Error("a refused photo was saved or linked")
	}
}

// TestProfile_SetPhotoRemovesFileWhenStoreFails: a file no account links to is removed at once.
func TestProfile_SetPhotoRemovesFileWhenStoreFails(t *testing.T) {
	store := &fakeProfileStore{photoErr: model.ErrAccountNotFound}
	photos := &fakePhotoStorage{}

	err := newProfileService(store, photos).SetPhoto(context.Background(), profileAccountID, bytes.NewReader(pngPhoto(t)))

	if !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("err = %v, want ErrUnauthorized", err)
	}
	if len(photos.deleted) != 1 || photos.deleted[0] != savedPhoto {
		t.Errorf("deleted = %v, want the new, unlinked photo", photos.deleted)
	}
}

func TestProfile_SetPhotoSaveFails(t *testing.T) {
	store := &fakeProfileStore{}
	diskFull := errors.New("disk full")

	err := newProfileService(store, &fakePhotoStorage{saveErr: diskFull}).SetPhoto(context.Background(), profileAccountID,
		bytes.NewReader(pngPhoto(t)))

	if !errors.Is(err, diskFull) || len(store.photos) != 0 {
		t.Errorf("err = %v, %d links stored; want the save error and nothing stored", err, len(store.photos))
	}
}

// TestProfile_OldFileDeleteFailureDoesNotFail: the new photo is stored; a file left behind is
// logged, not reported to the user.
func TestProfile_OldFileDeleteFailureDoesNotFail(t *testing.T) {
	store := &fakeProfileStore{current: str(oldPhoto)}
	photos := &fakePhotoStorage{deleteErr: errors.New("permission denied")}

	if err := newProfileService(store, photos).SetPhoto(context.Background(), profileAccountID, bytes.NewReader(pngPhoto(t))); err != nil {
		t.Errorf("SetPhoto = %v, want nil", err)
	}
}

func TestProfile_RemovePhoto(t *testing.T) {
	store := &fakeProfileStore{current: str(oldPhoto)}
	photos := &fakePhotoStorage{}
	svc := newProfileService(store, photos)

	if err := svc.RemovePhoto(context.Background(), profileAccountID); err != nil {
		t.Fatalf("RemovePhoto: %v", err)
	}
	if store.current != nil || len(photos.deleted) != 1 || photos.deleted[0] != oldPhoto {
		t.Errorf("link = %v, deleted = %v; want no link and the old file deleted", store.current, photos.deleted)
	}

	if err := svc.RemovePhoto(context.Background(), profileAccountID); err != nil {
		t.Fatalf("second RemovePhoto: %v", err)
	}
	if len(photos.deleted) != 1 {
		t.Errorf("deleted = %v; removing without a photo deletes nothing", photos.deleted)
	}

	gone := newProfileService(&fakeProfileStore{photoErr: model.ErrAccountNotFound}, photos)
	if err := gone.RemovePhoto(context.Background(), profileAccountID); !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("account gone: %v, want ErrUnauthorized", err)
	}
}

func TestPassengerProfile_AccountGoneIsUnauthorized(t *testing.T) {
	store := newStoreWithExisting()
	svc := service.NewPassengerService(store, fakeHasher{}, fakeSetupIssuer{}, nil)

	if p, err := svc.Profile(context.Background(), "existing"); err != nil || p.Email != existingEmail {
		t.Errorf("Profile(existing) = %+v, %v", p, err)
	}
	if _, err := svc.Profile(context.Background(), "gone"); !errors.Is(err, model.ErrUnauthorized) {
		t.Errorf("Profile(gone) = %v, want ErrUnauthorized", err)
	}
}
