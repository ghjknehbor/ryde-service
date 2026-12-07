//go:build integration

// Integration tests for BookingRepository.GetBookingDetail (see repository_test.go for how to run
// them). They check the driver loading shared with tracking (bookingDriverColumns, scanBookingDriver).
package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
)

func TestBookingRepository_GetBookingDetailWithPendingOffer(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	pickup := isolatedPickup()
	now := time.Now()
	driverID := placeDriver(t, pool, kmNorth(pickup, 0.5), model.VehicleTypeCar, 4, now)
	draft := newDraft(t, pool, repo, pickup, 1)
	placed, err := repo.StartMatch(ctx, matchStart(draft, model.MatchMethodManual, &driverID, now))
	if err != nil {
		t.Fatalf("StartMatch: %v", err)
	}

	detail, err := repo.GetBookingDetail(ctx, draft.ID, draft.PassengerID)

	if err != nil {
		t.Fatalf("GetBookingDetail: %v", err)
	}
	if detail.Booking.Status != model.BookingStatusOffering || detail.PendingOffer == nil || detail.PendingOffer.ID != placed.Offer.ID {
		t.Fatalf("detail = %+v, want offering with the pending offer", detail)
	}
	d := detail.Driver
	if d == nil || d.ID != driverID || d.FirstName() != "Andi" || d.VehicleMake == "" || d.PlateNumber == nil {
		t.Fatalf("driver = %+v, want the offered driver with vehicle and plate", d)
	}
	if d.ETAMin == nil || *d.ETAMin != placed.Driver.ETAMin {
		t.Errorf("driver ETA = %v, want the offer ETA %d", d.ETAMin, placed.Driver.ETAMin)
	}
}

func TestBookingRepository_GetBookingDetailAssignedAndNotFound(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	ctx := context.Background()
	now := time.Now()
	b, driverID := assignedBookingWithDriver(t, pool, isolatedPickup(), now)

	detail, err := repo.GetBookingDetail(ctx, b.ID, b.PassengerID)

	if err != nil || detail.PendingOffer != nil || detail.Driver == nil || detail.Driver.ID != driverID {
		t.Fatalf("detail = %+v, %v; want the assigned driver and no pending offer", detail, err)
	}
	if detail.Driver.ETAMin != nil {
		t.Errorf("ETA = %d, want nil (no offer row for this driver)", *detail.Driver.ETAMin)
	}

	stranger := newPassenger(t, pool)
	if _, err := repo.GetBookingDetail(ctx, b.ID, stranger.ID); !errors.Is(err, model.ErrBookingNotFound) {
		t.Errorf("another passenger: err = %v, want ErrBookingNotFound", err)
	}
}

func TestBookingRepository_GetBookingDetailOfDraft(t *testing.T) {
	pool := newPool(t)
	repo := repository.NewBookingRepository(pool)
	draft := newDraft(t, pool, repo, isolatedPickup(), 1)

	detail, err := repo.GetBookingDetail(context.Background(), draft.ID, draft.PassengerID)

	if err != nil || detail.Booking.Status != model.BookingStatusDraft || detail.PendingOffer != nil || detail.Driver != nil {
		t.Errorf("detail = %+v, %v; want the draft without offer and driver", detail, err)
	}
}
