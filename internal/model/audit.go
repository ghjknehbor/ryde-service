package model

import (
	"net/netip"
	"time"
)

// AuditLog is one security- or money-relevant action (table audit_logs).
type AuditLog struct {
	ID         int64
	ActorType  ActorType
	ActorID    *string
	Action     string // e.g. payment.paid, refund.created, auth.locked
	TargetType *string
	TargetID   *string
	IPAddress  *netip.Addr // inet; pgx scans it directly
	CreatedAt  time.Time
}
