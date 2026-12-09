package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"ryde-service/internal/media"
	"ryde-service/internal/model"
)

// ProfileStore is what ProfileService needs from the data layer; repository.ProfileRepository,
// bound to one role, satisfies it.
type ProfileStore interface {
	UpdateAccount(ctx context.Context, id string, changes model.AccountChanges, at time.Time) error
	SetPhoto(ctx context.Context, id string, link *string, at time.Time) (*string, error)
}

// PhotoStorage keeps the photo files and gives out their public links; media.LocalPhotoStore
// satisfies it.
type PhotoStorage interface {
	Save(photo []byte) (string, error)
	Delete(link string) error
}

// ProfileChangesInput is a profile change as the client sent it. A nil field is not changed.
// LicenceNumber is for drivers only; the passenger controller never sets it.
type ProfileChangesInput struct {
	FullName      *string
	Email         *string
	Phone         *string
	Password      *string
	LicenceNumber *string
}

// ProfileService changes the account fields and the photo of one role's accounts. Passenger and
// driver share these rules; what each role reads back differs (PassengerService.Profile,
// DriverProfileService.Profile).
type ProfileService struct {
	store  ProfileStore
	hasher PasswordHasher
	cipher FieldEncrypter
	photos PhotoStorage
	now    Clock
}

// NewProfileService returns a ProfileService; store decides the role.
func NewProfileService(store ProfileStore, hasher PasswordHasher, cipher FieldEncrypter, photos PhotoStorage, now Clock) *ProfileService {
	return &ProfileService{store: store, hasher: hasher, cipher: cipher, photos: photos, now: clockOrDefault(now)}
}

// UpdateAccount validates and stores the fields that are set. Email, phone and password follow the
// rules of registration. A new password ends every session: the store revokes all refresh tokens
// in the same transaction (README A1). No current password or code is asked for (README D2).
// Errors: model.ErrInvalidInput (model.ErrNothingToApply without any field), model.ErrWeakPassword,
// model.ErrEmailTaken, model.ErrPhoneTaken, model.ErrUnauthorized when the account is gone.
func (s *ProfileService) UpdateAccount(ctx context.Context, id string, in ProfileChangesInput) error {
	changes, err := s.validateChanges(in)
	if err != nil {
		return err
	}
	return accountGone(s.store.UpdateAccount(ctx, id, changes, s.now()))
}

// SetPhoto checks and re-encodes the uploaded photo (media.NormalizePhoto), stores it under a new
// link and removes the file it replaces.
// Errors: model.ErrPhotoInvalid, model.ErrPhotoTooLarge, model.ErrUnauthorized.
func (s *ProfileService) SetPhoto(ctx context.Context, id string, upload io.Reader) error {
	photo, err := media.NormalizePhoto(upload)
	if err != nil {
		return err
	}
	link, err := s.photos.Save(photo)
	if err != nil {
		return err
	}
	previous, err := s.store.SetPhoto(ctx, id, &link, s.now())
	if err != nil {
		s.deletePhoto(ctx, &link) // not linked to any account
		return accountGone(err)
	}
	s.deletePhoto(ctx, previous)
	return nil
}

// RemovePhoto clears the photo and removes its file. Without a photo it changes nothing.
// Errors: model.ErrUnauthorized.
func (s *ProfileService) RemovePhoto(ctx context.Context, id string) error {
	previous, err := s.store.SetPhoto(ctx, id, nil, s.now())
	if err != nil {
		return accountGone(err)
	}
	s.deletePhoto(ctx, previous)
	return nil
}

// deletePhoto removes a photo file that no account links to anymore. The profile change is already
// stored, so a failure here does not fail the request: the file is left behind and logged
// (README gap G-48).
func (s *ProfileService) deletePhoto(ctx context.Context, link *string) {
	if link == nil {
		return
	}
	if err := s.photos.Delete(*link); err != nil {
		slog.WarnContext(ctx, "profile photo file left behind", "error", err)
	}
}

func (s *ProfileService) validateChanges(in ProfileChangesInput) (model.AccountChanges, error) {
	var changes model.AccountChanges
	if in.FullName != nil {
		name := strings.TrimSpace(*in.FullName)
		if name == "" {
			return model.AccountChanges{}, fmt.Errorf("%w: full name must not be empty", model.ErrInvalidInput)
		}
		changes.FullName = &name
	}
	if in.Email != nil {
		email := normalizeEmail(*in.Email)
		if email == "" {
			return model.AccountChanges{}, fmt.Errorf("%w: email must not be empty", model.ErrInvalidInput)
		}
		changes.Email = &email
	}
	if in.Phone != nil {
		phone, err := NormalizePhone(*in.Phone)
		if err != nil {
			return model.AccountChanges{}, err
		}
		changes.Phone = &phone
	}
	if in.Password != nil {
		hash, err := s.hashPassword(*in.Password)
		if err != nil {
			return model.AccountChanges{}, err
		}
		changes.PasswordHash = &hash
	}
	if in.LicenceNumber != nil {
		licenceEnc, err := encryptLicence(s.cipher, *in.LicenceNumber)
		if err != nil {
			return model.AccountChanges{}, err
		}
		changes.LicenceNumberEnc = &licenceEnc
	}
	if changes.Empty() {
		return model.AccountChanges{}, model.ErrNothingToApply
	}
	return changes, nil
}

func (s *ProfileService) hashPassword(password string) (string, error) {
	if err := validatePassword(password); err != nil {
		return "", err
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return "", fmt.Errorf("service: hash password: %w", err)
	}
	return hash, nil
}

// accountGone turns a missing account into model.ErrUnauthorized: the access token is valid but
// its account was deleted, so the token no longer stands for anyone.
func accountGone(err error) error {
	if errors.Is(err, model.ErrAccountNotFound) || errors.Is(err, model.ErrPassengerNotFound) {
		return model.ErrUnauthorized
	}
	return err
}
