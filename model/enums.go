package model

type DriverStatus string

const (
	DriverStatusActive    DriverStatus = "active"
	DriverStatusSuspended DriverStatus = "suspended"
)

type VehicleType string

const (
	VehicleTypeCar       VehicleType = "car"
	VehicleTypeMotorbike VehicleType = "motorbike"
)

type MatchMethod string

const (
	MatchMethodAutomatic MatchMethod = "automatic"
	MatchMethodManual    MatchMethod = "manual"
)

type BookingStatus string

const (
	BookingStatusDraft     BookingStatus = "draft"
	BookingStatusPaid      BookingStatus = "paid"
	BookingStatusAssigned  BookingStatus = "assigned"
	BookingStatusArrived   BookingStatus = "arrived"
	BookingStatusInTrip    BookingStatus = "in_trip"
	BookingStatusCompleted BookingStatus = "completed"
	BookingStatusExpired   BookingStatus = "expired"
	BookingStatusNoDriver  BookingStatus = "no_driver"
	BookingStatusCancelled BookingStatus = "cancelled"
)

type ActorType string

const (
	ActorTypePassenger ActorType = "passenger"
	ActorTypeDriver    ActorType = "driver"
	ActorTypeSystem    ActorType = "system"
)

type PaymentGateway string

const (
	PaymentGatewayXendit   PaymentGateway = "xendit"
	PaymentGatewayMidtrans PaymentGateway = "midtrans"
)

type PaymentStatus string

const (
	PaymentStatusPending           PaymentStatus = "pending"
	PaymentStatusPaid              PaymentStatus = "paid"
	PaymentStatusFailed            PaymentStatus = "failed"
	PaymentStatusExpired           PaymentStatus = "expired"
	PaymentStatusRefunded          PaymentStatus = "refunded"
	PaymentStatusPartiallyRefunded PaymentStatus = "partially_refunded"
)

type PayoutStatus string

const (
	PayoutStatusPending    PayoutStatus = "pending"
	PayoutStatusProcessing PayoutStatus = "processing"
	PayoutStatusPaid       PayoutStatus = "paid"
	PayoutStatusFailed     PayoutStatus = "failed"
)

type RefundStatus string

const (
	RefundStatusPending   RefundStatus = "pending"
	RefundStatusSucceeded RefundStatus = "succeeded"
	RefundStatusFailed    RefundStatus = "failed"
)

type CancelReason string

const (
	CancelReasonPassengerChangedMind CancelReason = "passenger_changed_mind"
	CancelReasonDriverEmergency      CancelReason = "driver_emergency"
	CancelReasonVehicleProblem       CancelReason = "vehicle_problem"
	CancelReasonUnsafeSituation      CancelReason = "unsafe_situation"
	CancelReasonPassengerNoShow      CancelReason = "passenger_no_show"
)
