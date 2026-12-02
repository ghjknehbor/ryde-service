package service

import (
	"fmt"
	"regexp"
	"strings"

	"ryde-service/internal/model"
	"ryde-service/internal/security"
)

const (
	indonesiaPrefix      = "+62"
	indonesiaPrefixPlain = "62"
	localTrunkPrefix     = "0"
	minPasswordLength    = 8
	emailMarker          = "@"
)

var (
	// normalizedPhone is +62 followed by 8 to 13 digits.
	normalizedPhone = regexp.MustCompile(`^\+62[0-9]{8,13}$`)
	// phoneSeparators are characters people type inside phone numbers.
	phoneSeparators = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "")
)

// AccountInput is the data every new account needs, passenger or driver.
type AccountInput struct {
	Email          string
	Phone          string
	FullName       string
	Password       string
	ConsentVersion string
}

// validatedAccount is AccountInput after normalization, without the plain password.
type validatedAccount struct {
	Email          string
	Phone          string
	FullName       string
	ConsentVersion string
}

// validateAccount trims and normalizes the input and checks the password rules.
// It returns model.ErrInvalidInput for missing or malformed fields and model.ErrWeakPassword
// for a password that is too short or on the common-password list.
func validateAccount(in AccountInput) (validatedAccount, error) {
	out := validatedAccount{
		Email:          normalizeEmail(in.Email),
		FullName:       strings.TrimSpace(in.FullName),
		ConsentVersion: strings.TrimSpace(in.ConsentVersion),
	}
	if out.Email == "" || out.FullName == "" || out.ConsentVersion == "" {
		return validatedAccount{}, fmt.Errorf("%w: email, full name and consent version are required", model.ErrInvalidInput)
	}
	if err := validatePassword(in.Password); err != nil {
		return validatedAccount{}, err
	}
	phone, err := NormalizePhone(in.Phone)
	if err != nil {
		return validatedAccount{}, err
	}
	out.Phone = phone
	return out, nil
}

// validatePassword enforces the contract rule: at least 8 characters and not a common password.
func validatePassword(password string) error {
	if len(password) < minPasswordLength {
		return fmt.Errorf("%w: use at least %d characters", model.ErrWeakPassword, minPasswordLength)
	}
	if security.IsCommonPassword(password) {
		return fmt.Errorf("%w: this password is too common", model.ErrWeakPassword)
	}
	return nil
}

func normalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// NormalizePhone converts an Indonesian phone number to the stored +62 form.
// It accepts +62..., 62... and local 0... numbers, with spaces, dashes, dots or brackets.
// It returns model.ErrInvalidInput for anything else.
func NormalizePhone(raw string) (string, error) {
	phone := phoneSeparators.Replace(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(phone, indonesiaPrefix):
	case strings.HasPrefix(phone, indonesiaPrefixPlain):
		phone = "+" + phone
	case strings.HasPrefix(phone, localTrunkPrefix):
		phone = indonesiaPrefix + strings.TrimPrefix(phone, localTrunkPrefix)
	}
	if !normalizedPhone.MatchString(phone) {
		return "", fmt.Errorf("%w: phone must be an Indonesian number such as +628123456789", model.ErrInvalidInput)
	}
	return phone, nil
}
