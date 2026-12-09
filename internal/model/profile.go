package model

// Profile photo limits (contracts passenger_profile.yaml and driver_profile.yaml).
const (
	MaxPhotoBytes  = 5 << 20 // 5 MiB upload
	MaxPhotoSidePx = 4000    // width and height; bounds the memory a decode can take
)

// AccountChanges are the profile fields to change on a passenger or driver account, already
// validated and normalized. A nil field keeps its stored value.
type AccountChanges struct {
	FullName         *string
	Email            *string // lower case
	Phone            *string // normalized +62
	PasswordHash     *string // Argon2id; setting it also revokes every refresh token
	LicenceNumberEnc *string // AES-GCM ciphertext; drivers only
}

// Empty reports whether no field is set.
func (c AccountChanges) Empty() bool {
	return c.FullName == nil && c.Email == nil && c.Phone == nil && c.PasswordHash == nil &&
		c.LicenceNumberEnc == nil
}

// DriverBusy reports whether the driver is promised to a passenger: an offer to answer, an accepted
// booking waiting for payment, or a booking in progress. The passenger was already shown the
// vehicle, so it must not change in these states.
func (a DriverAvailability) DriverBusy() bool {
	switch a {
	case DriverAvailabilityOffered, DriverAvailabilityAwaitingPayment, DriverAvailabilityOnBooking:
		return true
	}
	return false
}
