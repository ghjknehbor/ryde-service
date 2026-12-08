package model

import "slices"

// The Go side of every PostgreSQL enum in migrations/0001_init_schema.sql.
// test/model/enums_test.go checks that each list matches its CREATE TYPE exactly.

// DriverStatus is the driver's account status (enum driver_status). Not the offer state: see DriverAvailability.
type DriverStatus string

// Driver account statuses. Suspension is set directly in the database.
const (
	DriverStatusActive    DriverStatus = "active"
	DriverStatusSuspended DriverStatus = "suspended"
)

// VehicleType is the kind of vehicle (enum vehicle_type).
type VehicleType string

// Vehicle types.
const (
	VehicleTypeCar       VehicleType = "car"
	VehicleTypeMotorbike VehicleType = "motorbike"
)

// DriverAvailability is the driver's offer state (enum driver_availability), sent as driver_status by the API.
type DriverAvailability string

// Driver offer states, in the order a driver moves through them.
const (
	DriverAvailabilityOffline         DriverAvailability = "offline"          // not receiving offers
	DriverAvailabilityAvailable       DriverAvailability = "available"        // online and idle
	DriverAvailabilityOffered         DriverAvailability = "offered"          // one pending offer, 60 s to answer
	DriverAvailabilityAwaitingPayment DriverAvailability = "awaiting_payment" // accepted; passenger has 3 min to pay
	DriverAvailabilityOnBooking       DriverAvailability = "on_booking"       // paid booking, until the trip ends
)

// MatchMethod is how a booking finds its driver (enum match_method).
type MatchMethod string

// Match methods.
const (
	MatchMethodAutomatic MatchMethod = "automatic" // offered to one driver at a time, shortest ETA first
	MatchMethodManual    MatchMethod = "manual"    // offered only to the driver the passenger picked
)

// MatchResult is why a booking went back to draft (enum match_result).
type MatchResult string

// Match results.
const (
	MatchResultDriverRejected   MatchResult = "driver_rejected"
	MatchResultDriverNoResponse MatchResult = "driver_no_response"
	MatchResultDriverCancelled  MatchResult = "driver_cancelled"
	MatchResultPaymentTimeout   MatchResult = "payment_timeout"
)

// OfferStatus is the state of one ride offer (enum offer_status).
type OfferStatus string

// Offer statuses.
const (
	OfferStatusPending   OfferStatus = "pending"
	OfferStatusAccepted  OfferStatus = "accepted"
	OfferStatusRejected  OfferStatus = "rejected"
	OfferStatusExpired   OfferStatus = "expired"   // no answer within 60 s
	OfferStatusWithdrawn OfferStatus = "withdrawn" // passenger cancelled or the booking expired first
)

// BookingStatus is the state of a booking (enum booking_status). It changes only on the server.
type BookingStatus string

// Booking statuses: draft → offering → driver_accepted → assigned → arrived → in_trip → completed,
// plus the end states expired, no_driver and cancelled.
const (
	BookingStatusDraft          BookingStatus = "draft"
	BookingStatusOffering       BookingStatus = "offering"
	BookingStatusDriverAccepted BookingStatus = "driver_accepted"
	BookingStatusAssigned       BookingStatus = "assigned" // payment confirmed by the gateway webhook
	BookingStatusArrived        BookingStatus = "arrived"
	BookingStatusInTrip         BookingStatus = "in_trip"
	BookingStatusCompleted      BookingStatus = "completed"
	BookingStatusExpired        BookingStatus = "expired"
	BookingStatusNoDriver       BookingStatus = "no_driver"
	BookingStatusCancelled      BookingStatus = "cancelled"
)

// bookingStatuses lists every BookingStatus, in the order of enum booking_status.
var bookingStatuses = []BookingStatus{
	BookingStatusDraft, BookingStatusOffering, BookingStatusDriverAccepted, BookingStatusAssigned,
	BookingStatusArrived, BookingStatusInTrip, BookingStatusCompleted, BookingStatusExpired,
	BookingStatusNoDriver, BookingStatusCancelled,
}

// Valid reports whether s is one of the booking statuses of enum booking_status.
func (s BookingStatus) Valid() bool {
	return slices.Contains(bookingStatuses, s)
}

// ActorType is who caused an event (enum actor_type). Lower case in the database,
// unlike Role, which is the JWT claim.
type ActorType string

// Actor types.
const (
	ActorTypePassenger ActorType = "passenger"
	ActorTypeDriver    ActorType = "driver"
	ActorTypeSystem    ActorType = "system"
)

// PaymentGateway is the payment provider (enum payment_gateway).
type PaymentGateway string

// Payment gateways.
const (
	PaymentGatewayXendit   PaymentGateway = "xendit"
	PaymentGatewayMidtrans PaymentGateway = "midtrans"
)

// PaymentStatus is the state of a payment (enum payment_status).
type PaymentStatus string

// Payment statuses.
const (
	PaymentStatusPending           PaymentStatus = "pending"
	PaymentStatusPaid              PaymentStatus = "paid"
	PaymentStatusFailed            PaymentStatus = "failed"
	PaymentStatusExpired           PaymentStatus = "expired"
	PaymentStatusRefunded          PaymentStatus = "refunded"
	PaymentStatusPartiallyRefunded PaymentStatus = "partially_refunded"
)

// PayoutStatus is the state of a driver payout (enum payout_status).
type PayoutStatus string

// Payout statuses.
const (
	PayoutStatusPending    PayoutStatus = "pending"
	PayoutStatusProcessing PayoutStatus = "processing"
	PayoutStatusPaid       PayoutStatus = "paid"
	PayoutStatusFailed     PayoutStatus = "failed"
)

// RefundStatus is the state of a refund (enum refund_status).
type RefundStatus string

// Refund statuses.
const (
	RefundStatusPending   RefundStatus = "pending"
	RefundStatusSucceeded RefundStatus = "succeeded"
	RefundStatusFailed    RefundStatus = "failed"
)

// CancelReason is why a booking was cancelled (enum cancel_reason).
type CancelReason string

// Cancel reasons.
const (
	CancelReasonPassengerChangedMind CancelReason = "passenger_changed_mind"
	CancelReasonDriverEmergency      CancelReason = "driver_emergency"
	CancelReasonVehicleProblem       CancelReason = "vehicle_problem"
	CancelReasonUnsafeSituation      CancelReason = "unsafe_situation"
	CancelReasonPassengerNoShow      CancelReason = "passenger_no_show"
)
