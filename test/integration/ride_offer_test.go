//go:build integration

// Integration tests for internal/repository/ride_offer.go: the driver's pending offer, accept and
// reject, against PostgreSQL (see repository_test.go for how to run them).
package integration_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"ryde-service/internal/model"
	"ryde-service/internal/repository"
	"ryde-service/internal/service"
)

// offeredBooking is a booking offered to one driver, with the repositories the tests need.
type offeredBooking struct {
	pool     *pgxpool.Pool
	bookings *repository.BookingRepository
	offers   *repository.RideOfferRepository
	booking  model.Booking
	offer    model.RideOffer
	driverID string
	pickup   model.LatLng
}

// offerBooking creates a draft and matches it with method at matchedAt to a new driver 1 km away.
func offerBooking(t *testing.T, method model.MatchMethod, matchedAt time.Time) offeredBooking {
	t.Helper()
	pool := newPool(t)
	bookings := repository.NewBookingRepository(pool)
	pickup := isolatedPickup()
	driverID := placeDriver(t, pool, kmNorth(pickup, 1), model.VehicleTypeCar, 4, time.Now())
	draft := newDraft(t, pool, bookings, pickup, 2)
	var picked *string
	if method == model.MatchMethodManual {
		picked = &driverID
	}
	placed, err := bookings.StartMatch(context.Background(), matchStart(draft, method, picked, matchedAt))
	if err != nil || placed.Offer.DriverID != driverID {
		t.Fatalf("StartMatch = %+v, %v; want an offer to %s", placed.Offer, err, driverID)
	}
	return offeredBooking{pool: pool, bookings: bookings, offers: repository.NewRideOfferRepository(pool),
		booking: placed.Booking, offer: placed.Offer, driverID: driverID, pickup: pickup}
}

func (o offeredBooking) reply(now time.Time) model.OfferReply {
	return model.OfferReply{OfferID: o.offer.ID, DriverID: o.driverID, Now: now}
}

type offerRow struct {
	status         model.OfferStatus
	answeredAt     *time.Time
	rejectReason   *string
	withdrawReason *string
}

func readOffer(t *testing.T, pool *pgxpool.Pool, offerID string) offerRow {
	t.Helper()
	const query = `SELECT status, answered_at, reject_reason, withdraw_reason FROM ride_offers WHERE id = $1`
	var r offerRow
	if err := pool.QueryRow(context.Background(), query, offerID).Scan(&r.status, &r.answeredAt, &r.rejectReason, &r.withdrawReason); err != nil {
		t.Fatalf("read offer: %v", err)
	}
	return r
}

// payBooking records a paid Midtrans payment of the booking's fare at at and returns its ID.
func payBooking(t *testing.T, pool *pgxpool.Pool, b model.Booking, at time.Time) string {
	t.Helper()
	const pay = `
		INSERT INTO payments (booking_id, gateway, gateway_ref, method, amount, status, paid_at)
		VALUES ($1, 'midtrans', $2, 'gopay', $3, 'paid', $4)
		RETURNING id`
	var paymentID string
	if err := pool.QueryRow(context.Background(), pay, b.ID, b.ID+"-1", b.FareTotal, at).Scan(&paymentID); err != nil {
		t.Fatalf("insert payment: %v", err)
	}
	return paymentID
}

func TestRideOfferRepository_CurrentOffer(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	ctx := context.Background()

	got, err := o.offers.CurrentOffer(ctx, o.driverID, now)

	if err != nil || got == nil {
		t.Fatalf("CurrentOffer = %+v, %v; want the pending offer", got, err)
	}
	if got.Offer.ID != o.offer.ID || got.Offer.Status != model.OfferStatusPending || got.Offer.ETAToPickupMin == nil {
		t.Errorf("offer = %+v, want pending offer %s with an ETA", got.Offer, o.offer.ID)
	}
	if got.Booking.ID != o.booking.ID || got.Booking.FareTotal != o.booking.FareTotal || got.Booking.PassengerCount != 2 ||
		*got.Booking.MatchMethod != model.MatchMethodAutomatic {
		t.Errorf("booking = %+v, want the offered booking", got.Booking)
	}
	if got.Passenger.FirstName() == "" {
		t.Errorf("passenger = %+v, want a name", got.Passenger)
	}

	for name, args := range map[string]struct {
		driverID string
		at       time.Time
	}{
		"another driver": {uuid.NewString(), now},
		"past its 60 s":  {o.driverID, o.offer.ExpiresAt},
		"long after":     {o.driverID, now.Add(service.OfferTTL + time.Second)},
	} {
		if none, err := o.offers.CurrentOffer(ctx, args.driverID, args.at); err != nil || none != nil {
			t.Errorf("%s: CurrentOffer = %+v, %v; want nil, nil", name, none, err)
		}
	}
}

func TestRideOfferRepository_AcceptUnpaidAwaitsPayment(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	acceptedAt := now.Add(10 * time.Second).Truncate(time.Microsecond) // PostgreSQL keeps microseconds

	answer, err := o.offers.AcceptOffer(context.Background(), o.reply(acceptedAt))

	if err != nil {
		t.Fatalf("AcceptOffer: %v", err)
	}
	wantDue := acceptedAt.Add(model.PaymentWindow)
	if answer.Status != model.OfferStatusAccepted || answer.DriverAvailability != model.DriverAvailabilityAwaitingPayment ||
		answer.BookingID != o.booking.ID || answer.PaymentDueBy == nil || !answer.PaymentDueBy.Equal(wantDue) {
		t.Errorf("answer = %+v, want accepted, awaiting_payment, due %v", answer, wantDue)
	}
	b := reload(t, o.bookings, o.booking)
	if b.Status != model.BookingStatusDriverAccepted || b.DriverID == nil || *b.DriverID != o.driverID ||
		b.DriverAcceptedAt == nil || b.PaymentDueBy == nil || !b.PaymentDueBy.Equal(wantDue) || b.VehicleID != nil {
		t.Errorf("booking = %+v, want driver_accepted by the driver, due %v, no vehicle yet", b, wantDue)
	}
	if a := driverAvailability(t, o.pool, o.driverID); a != model.DriverAvailabilityAwaitingPayment {
		t.Errorf("driver = %s, want awaiting_payment", a)
	}
	if r := readOffer(t, o.pool, o.offer.ID); r.status != model.OfferStatusAccepted || r.answeredAt == nil {
		t.Errorf("offer = %+v, want accepted with answered_at", r)
	}
	if s := lastEventStatus(t, o.pool, o.booking.ID); s != model.BookingStatusDriverAccepted {
		t.Errorf("last event = %s, want driver_accepted", s)
	}

	// The passenger can now pay: the booking is payable for the 3 minutes.
	if err := model.CheckPayable(b, acceptedAt.Add(time.Minute)); err != nil {
		t.Errorf("CheckPayable after accept = %v, want nil", err)
	}
	// The driver's status shows the booking waiting for payment.
	view, err := repository.NewDriverRepository(o.pool).GetDriverStatus(context.Background(), o.driverID)
	if err != nil || view.BookingID == nil || *view.BookingID != o.booking.ID || view.PaymentDueBy == nil {
		t.Errorf("driver status = %+v, %v; want the booking and its payment deadline", view, err)
	}
	if _, err := o.offers.AcceptOffer(context.Background(), o.reply(acceptedAt)); !errors.Is(err, model.ErrOfferAlreadyAnswered) {
		t.Errorf("second accept = %v, want ErrOfferAlreadyAnswered", err)
	}
}

func TestRideOfferRepository_AcceptPaidBookingAssignsIt(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	payBooking(t, o.pool, o.booking, now) // a late payment being re-matched

	answer, err := o.offers.AcceptOffer(context.Background(), o.reply(now.Add(time.Second)))

	if err != nil {
		t.Fatalf("AcceptOffer: %v", err)
	}
	if answer.DriverAvailability != model.DriverAvailabilityOnBooking || answer.PaymentDueBy != nil {
		t.Errorf("answer = %+v, want on_booking without payment_due_by", answer)
	}
	b := reload(t, o.bookings, o.booking)
	if b.Status != model.BookingStatusAssigned || b.AssignedAt == nil || b.VehicleID == nil || b.PaymentDueBy != nil ||
		b.DriverID == nil || *b.DriverID != o.driverID {
		t.Errorf("booking = %+v, want assigned to the driver with the vehicle, no payment_due_by", b)
	}
	if a := driverAvailability(t, o.pool, o.driverID); a != model.DriverAvailabilityOnBooking {
		t.Errorf("driver = %s, want on_booking", a)
	}
	if s := lastEventStatus(t, o.pool, o.booking.ID); s != model.BookingStatusAssigned {
		t.Errorf("last event = %s, want assigned", s)
	}
}

func TestRideOfferRepository_AnswerAfterTheSixtySecondsExpiresTheOffer(t *testing.T) {
	for name, answer := range map[string]func(*repository.RideOfferRepository, model.OfferReply) error{
		"accept": func(r *repository.RideOfferRepository, reply model.OfferReply) error {
			_, err := r.AcceptOffer(context.Background(), reply)
			return err
		},
		"reject": func(r *repository.RideOfferRepository, reply model.OfferReply) error {
			_, err := r.RejectOffer(context.Background(), reply)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			o := offerBooking(t, model.MatchMethodManual, now)

			err := answer(o.offers, o.reply(o.offer.ExpiresAt.Add(time.Second)))

			if !errors.Is(err, model.ErrOfferExpired) {
				t.Fatalf("answer after 60 s = %v, want ErrOfferExpired", err)
			}
			// Committed, as the offer worker would have done it.
			if r := readOffer(t, o.pool, o.offer.ID); r.status != model.OfferStatusExpired || r.answeredAt != nil {
				t.Errorf("offer = %+v, want expired and unanswered", r)
			}
			if a := driverAvailability(t, o.pool, o.driverID); a != model.DriverAvailabilityAvailable {
				t.Errorf("driver = %s, want available", a)
			}
			b := reload(t, o.bookings, o.booking)
			if b.Status != model.BookingStatusDraft || *b.MatchLastResult != model.MatchResultDriverNoResponse {
				t.Errorf("booking = %s/%v, want draft with driver_no_response", b.Status, b.MatchLastResult)
			}
			if err := answer(o.offers, o.reply(time.Now())); !errors.Is(err, model.ErrOfferExpired) {
				t.Errorf("answer again = %v, want ErrOfferExpired", err)
			}
		})
	}
}

func TestRideOfferRepository_AcceptWhenTheBookingExpiredWithdrawsTheOffer(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	if _, err := o.pool.Exec(context.Background(), `UPDATE bookings SET expires_at = $2 WHERE id = $1`, o.booking.ID, now); err != nil {
		t.Fatalf("expire booking: %v", err)
	}

	_, err := o.offers.AcceptOffer(context.Background(), o.reply(now.Add(time.Second)))

	if !errors.Is(err, model.ErrOfferWithdrawn) {
		t.Fatalf("AcceptOffer = %v, want ErrOfferWithdrawn", err)
	}
	r := readOffer(t, o.pool, o.offer.ID)
	if r.status != model.OfferStatusWithdrawn || r.withdrawReason == nil || *r.withdrawReason != "booking_expired" {
		t.Errorf("offer = %+v, want withdrawn with booking_expired", r)
	}
	if a := driverAvailability(t, o.pool, o.driverID); a != model.DriverAvailabilityAvailable {
		t.Errorf("driver = %s, want available", a)
	}
	if b := reload(t, o.bookings, o.booking); b.Status != model.BookingStatusOffering || b.DriverID != nil {
		t.Errorf("booking = %s, driver %v; want unchanged offering without a driver", b.Status, b.DriverID)
	}
}

func TestRideOfferRepository_AnswerRefusals(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	ctx := context.Background()

	for name, reply := range map[string]model.OfferReply{
		"another driver's offer": {OfferID: o.offer.ID, DriverID: uuid.NewString(), Now: now},
		"unknown offer":          {OfferID: uuid.NewString(), DriverID: o.driverID, Now: now},
	} {
		if _, err := o.offers.AcceptOffer(ctx, reply); !errors.Is(err, model.ErrOfferNotFound) {
			t.Errorf("%s: AcceptOffer = %v, want ErrOfferNotFound", name, err)
		}
		if _, err := o.offers.RejectOffer(ctx, reply); !errors.Is(err, model.ErrOfferNotFound) {
			t.Errorf("%s: RejectOffer = %v, want ErrOfferNotFound", name, err)
		}
	}
	if r := readOffer(t, o.pool, o.offer.ID); r.status != model.OfferStatusPending {
		t.Errorf("offer = %s after refusals, want still pending", r.status)
	}

	// The passenger cancels: the offer is withdrawn.
	if _, err := o.bookings.Cancel(ctx, cancelRequest(o.booking, now)); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := o.offers.AcceptOffer(ctx, o.reply(now)); !errors.Is(err, model.ErrOfferWithdrawn) {
		t.Errorf("accept withdrawn = %v, want ErrOfferWithdrawn", err)
	}
	if _, err := o.offers.RejectOffer(ctx, o.reply(now)); !errors.Is(err, model.ErrOfferWithdrawn) {
		t.Errorf("reject withdrawn = %v, want ErrOfferWithdrawn", err)
	}
}

func TestRideOfferRepository_RejectManualGoesBackToDraft(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodManual, now)
	reason := "too_far"
	reply := o.reply(now.Add(5 * time.Second))
	reply.Reason = &reason

	answer, err := o.offers.RejectOffer(context.Background(), reply)

	if err != nil || answer.Status != model.OfferStatusRejected || answer.DriverAvailability != model.DriverAvailabilityAvailable {
		t.Fatalf("RejectOffer = %+v, %v; want rejected, driver available", answer, err)
	}
	r := readOffer(t, o.pool, o.offer.ID)
	if r.status != model.OfferStatusRejected || r.answeredAt == nil || r.rejectReason == nil || *r.rejectReason != reason {
		t.Errorf("offer = %+v, want rejected with the reason", r)
	}
	if a := driverAvailability(t, o.pool, o.driverID); a != model.DriverAvailabilityAvailable {
		t.Errorf("driver = %s, want available", a)
	}
	b := reload(t, o.bookings, o.booking)
	if b.Status != model.BookingStatusDraft || *b.MatchLastResult != model.MatchResultDriverRejected {
		t.Errorf("booking = %s/%v, want draft with driver_rejected", b.Status, b.MatchLastResult)
	}
	if s := lastEventStatus(t, o.pool, o.booking.ID); s != model.BookingStatusDraft {
		t.Errorf("last event = %s, want draft", s)
	}
}

func TestRideOfferRepository_RejectAutomaticOffersTheNextDriver(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	next := placeDriver(t, o.pool, kmNorth(o.pickup, 2), model.VehicleTypeCar, 4, now)
	rejectedAt := now.Add(5 * time.Second)

	if _, err := o.offers.RejectOffer(context.Background(), o.reply(rejectedAt)); err != nil {
		t.Fatalf("RejectOffer: %v", err)
	}

	if b := reload(t, o.bookings, o.booking); b.Status != model.BookingStatusOffering || b.MatchLastResult != nil {
		t.Errorf("booking = %s/%v, want still offering", b.Status, b.MatchLastResult)
	}
	if !containsBooking(t, o.bookings, o.booking.ID) {
		t.Fatal("rejected automatic booking is not among the stalled bookings")
	}
	b := reload(t, o.bookings, o.booking)
	placed, err := o.bookings.OfferNextDriver(context.Background(), service.DriverSearchFor(b, rejectedAt), rejectedAt,
		rejectedAt.Add(service.OfferTTL))
	if err != nil || placed.Offer.DriverID != next {
		t.Errorf("OfferNextDriver = %+v, %v; want an offer to the next driver, never the one who rejected", placed.Offer, err)
	}
}

func TestRideOfferRepository_ParallelAcceptAndRejectStoreOne(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodManual, now)
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { _, errs[0] = o.offers.AcceptOffer(ctx, o.reply(now)) })
	wg.Go(func() { _, errs[1] = o.offers.RejectOffer(ctx, o.reply(now)) })
	wg.Wait()

	succeeded := 0
	for _, err := range errs {
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, model.ErrOfferAlreadyAnswered):
			t.Errorf("loser = %v, want ErrOfferAlreadyAnswered", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("answers stored = %d (%v), want exactly 1", succeeded, errs)
	}
	r := readOffer(t, o.pool, o.offer.ID)
	b := reload(t, o.bookings, o.booking)
	a := driverAvailability(t, o.pool, o.driverID)
	switch r.status {
	case model.OfferStatusAccepted:
		if b.Status != model.BookingStatusDriverAccepted || a != model.DriverAvailabilityAwaitingPayment {
			t.Errorf("accepted, but booking %s and driver %s", b.Status, a)
		}
	case model.OfferStatusRejected:
		if b.Status != model.BookingStatusDraft || a != model.DriverAvailabilityAvailable {
			t.Errorf("rejected, but booking %s and driver %s", b.Status, a)
		}
	default:
		t.Errorf("offer = %s, want accepted or rejected", r.status)
	}
}

func TestRideOfferRepository_SuspendedDriverCannotAccept(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	if _, err := o.pool.Exec(context.Background(), `UPDATE drivers SET status = 'suspended' WHERE id = $1`, o.driverID); err != nil {
		t.Fatalf("suspend driver: %v", err)
	}

	_, err := o.offers.AcceptOffer(context.Background(), o.reply(now.Add(time.Second)))

	if !errors.Is(err, model.ErrDriverSuspended) {
		t.Fatalf("AcceptOffer = %v, want ErrDriverSuspended", err)
	}
	if r := readOffer(t, o.pool, o.offer.ID); r.status != model.OfferStatusPending {
		t.Errorf("offer = %s, want still pending until it runs out", r.status)
	}
	if b := reload(t, o.bookings, o.booking); b.Status != model.BookingStatusOffering || b.DriverID != nil {
		t.Errorf("booking = %s, driver %v; want unchanged offering", b.Status, b.DriverID)
	}
}

func TestRideOfferRepository_AcceptByADriverNotOfferedChangesNothing(t *testing.T) {
	now := time.Now()
	o := offerBooking(t, model.MatchMethodAutomatic, now)
	setDriverAvailability(t, o.pool, o.driverID, model.DriverAvailabilityAvailable) // broken data

	_, err := o.offers.AcceptOffer(context.Background(), o.reply(now.Add(time.Second)))

	if err == nil {
		t.Fatal("AcceptOffer = nil, want an error for a driver who is not offered")
	}
	if r := readOffer(t, o.pool, o.offer.ID); r.status != model.OfferStatusPending {
		t.Errorf("offer = %s, want still pending", r.status)
	}
	if b := reload(t, o.bookings, o.booking); b.Status != model.BookingStatusOffering || b.DriverID != nil {
		t.Errorf("booking = %s, driver %v; want unchanged offering", b.Status, b.DriverID)
	}
}
