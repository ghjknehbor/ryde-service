package model_test

import (
	"os"
	"regexp"
	"slices"
	"testing"

	"ryde-service/internal/model"
)

// schemaPath is the migration that defines every enum, relative to this test's package directory.
const schemaPath = "../../migrations/0001_init_schema.sql"

var (
	createEnum  = regexp.MustCompile(`(?s)CREATE TYPE (\w+) AS ENUM \((.*?)\);`)
	quotedValue = regexp.MustCompile(`'([^']*)'`)
)

// goEnums lists every Go enum with its values in declaration order, keyed by the PostgreSQL type name.
var goEnums = map[string][]string{
	"driver_status": values(model.DriverStatusActive, model.DriverStatusSuspended),
	"vehicle_type":  values(model.VehicleTypeCar, model.VehicleTypeMotorbike),
	"driver_availability": values(model.DriverAvailabilityOffline, model.DriverAvailabilityAvailable,
		model.DriverAvailabilityOffered, model.DriverAvailabilityAwaitingPayment, model.DriverAvailabilityOnBooking),
	"match_method": values(model.MatchMethodAutomatic, model.MatchMethodManual),
	"match_result": values(model.MatchResultDriverRejected, model.MatchResultDriverNoResponse,
		model.MatchResultDriverCancelled, model.MatchResultPaymentTimeout),
	"offer_status": values(model.OfferStatusPending, model.OfferStatusAccepted, model.OfferStatusRejected,
		model.OfferStatusExpired, model.OfferStatusWithdrawn),
	"booking_status": values(model.BookingStatusDraft, model.BookingStatusOffering, model.BookingStatusDriverAccepted,
		model.BookingStatusAssigned, model.BookingStatusArrived, model.BookingStatusInTrip, model.BookingStatusCompleted,
		model.BookingStatusExpired, model.BookingStatusNoDriver, model.BookingStatusCancelled),
	"actor_type":      values(model.ActorTypePassenger, model.ActorTypeDriver, model.ActorTypeSystem),
	"payment_gateway": values(model.PaymentGatewayXendit, model.PaymentGatewayMidtrans),
	"payment_status": values(model.PaymentStatusPending, model.PaymentStatusPaid, model.PaymentStatusFailed,
		model.PaymentStatusExpired, model.PaymentStatusRefunded, model.PaymentStatusPartiallyRefunded),
	"payout_status": values(model.PayoutStatusPending, model.PayoutStatusProcessing, model.PayoutStatusPaid,
		model.PayoutStatusFailed),
	"refund_status": values(model.RefundStatusPending, model.RefundStatusSucceeded, model.RefundStatusFailed),
	"cancel_reason": values(model.CancelReasonPassengerChangedMind, model.CancelReasonDriverEmergency,
		model.CancelReasonVehicleProblem, model.CancelReasonUnsafeSituation, model.CancelReasonPassengerNoShow),
}

func values[T ~string](vs ...T) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = string(v)
	}
	return out
}

// sqlEnums reads every CREATE TYPE ... AS ENUM from the migration.
func sqlEnums(t *testing.T) map[string][]string {
	t.Helper()
	sql, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema %s: %v", schemaPath, err)
	}
	enums := map[string][]string{}
	for _, m := range createEnum.FindAllStringSubmatch(string(sql), -1) {
		var vals []string
		for _, q := range quotedValue.FindAllStringSubmatch(m[2], -1) {
			vals = append(vals, q[1])
		}
		enums[m[1]] = vals
	}
	return enums
}

// The Go enums are hand-written copies of the PostgreSQL enums; this catches drift between them.
func TestEnums_MatchSchema(t *testing.T) {
	sql := sqlEnums(t)

	for name, want := range sql {
		got, ok := goEnums[name]
		if !ok {
			t.Errorf("enum %s is in the schema but has no Go type", name)
			continue
		}
		if !slices.Equal(got, want) {
			t.Errorf("enum %s: Go = %v, schema = %v", name, got, want)
		}
	}
	for name := range goEnums {
		if _, ok := sql[name]; !ok {
			t.Errorf("Go enum %s has no CREATE TYPE in the schema", name)
		}
	}
}
