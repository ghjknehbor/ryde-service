package model_test

import (
	"testing"

	"ryde-service/internal/model"
)

func TestDriverAvailability_DriverBusy(t *testing.T) {
	want := map[model.DriverAvailability]bool{
		model.DriverAvailabilityOffline:         false,
		model.DriverAvailabilityAvailable:       false,
		model.DriverAvailabilityOffered:         true,
		model.DriverAvailabilityAwaitingPayment: true,
		model.DriverAvailabilityOnBooking:       true,
	}
	for availability, busy := range want {
		if got := availability.DriverBusy(); got != busy {
			t.Errorf("%s.DriverBusy() = %v, want %v", availability, got, busy)
		}
	}
}

func TestAccountChanges_Empty(t *testing.T) {
	value := "x"
	if !(model.AccountChanges{}).Empty() {
		t.Error("no field set: not empty")
	}
	for name, changes := range map[string]model.AccountChanges{
		"name":     {FullName: &value},
		"email":    {Email: &value},
		"phone":    {Phone: &value},
		"password": {PasswordHash: &value},
		"licence":  {LicenceNumberEnc: &value},
	} {
		if changes.Empty() {
			t.Errorf("%s set: empty", name)
		}
	}
}
