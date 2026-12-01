package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type FareSetting struct {
	ID            uuid.UUID      `db:"id"`
	VehicleType   VehicleType    `db:"vehicle_type"`
	BaseFare      int64          `db:"base_fare"`
	PerKM         int64          `db:"per_km"`
	PerMin        int64          `db:"per_min"`
	MinFare       int64          `db:"min_fare"`
	BookingFee    int64          `db:"booking_fee"`
	CancelFee     int64          `db:"cancel_fee"`
	CommissionPct pgtype.Numeric `db:"commission_pct"`
	ValidFrom     time.Time      `db:"valid_from"`
	ValidTo       *time.Time     `db:"valid_to"`
}

type Payment struct {
	ID         uuid.UUID      `db:"id"`
	BookingID  uuid.UUID      `db:"booking_id"`
	Gateway    PaymentGateway `db:"gateway"`
	GatewayRef *string        `db:"gateway_ref"`
	Method     *string        `db:"method"`
	Amount     int64          `db:"amount"`
	Status     PaymentStatus  `db:"status"`
	PaidAt     *time.Time     `db:"paid_at"`
	CreatedAt  time.Time      `db:"created_at"`
	UpdatedAt  time.Time      `db:"updated_at"`
}

type PaymentWebhookEvent struct {
	ID          uuid.UUID      `db:"id"`
	Gateway     PaymentGateway `db:"gateway"`
	EventID     string         `db:"event_id"`
	PaymentID   *uuid.UUID     `db:"payment_id"`
	PayloadHash string         `db:"payload_hash"`
	SignatureOK bool           `db:"signature_ok"`
	ReceivedAt  time.Time      `db:"received_at"`
	ProcessedAt *time.Time     `db:"processed_at"`
}

type Refund struct {
	ID         uuid.UUID    `db:"id"`
	PaymentID  uuid.UUID    `db:"payment_id"`
	Amount     int64        `db:"amount"`
	Reason     string       `db:"reason"`
	GatewayRef *string      `db:"gateway_ref"`
	Status     RefundStatus `db:"status"`
	CreatedAt  time.Time    `db:"created_at"`
	UpdatedAt  time.Time    `db:"updated_at"`
}

type Payout struct {
	ID               uuid.UUID    `db:"id"`
	BookingID        uuid.UUID    `db:"booking_id"`
	DriverID         uuid.UUID    `db:"driver_id"`
	GrossAmount      int64        `db:"gross_amount"`
	BookingFee       int64        `db:"booking_fee"`
	CommissionAmount int64        `db:"commission_amount"`
	NetAmount        int64        `db:"net_amount"`
	GatewayRef       *string      `db:"gateway_ref"`
	Status           PayoutStatus `db:"status"`
	Attempts         int16        `db:"attempts"`
	PaidAt           *time.Time   `db:"paid_at"`
	CreatedAt        time.Time    `db:"created_at"`
	UpdatedAt        time.Time    `db:"updated_at"`
}
