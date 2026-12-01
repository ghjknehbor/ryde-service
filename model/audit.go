package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type AuditLog struct {
	ID         int64            `db:"id"`
	ActorType  ActorType        `db:"actor_type"`
	ActorID    *uuid.UUID       `db:"actor_id"`
	Action     string           `db:"action"`
	TargetType *string          `db:"target_type"`
	TargetID   *uuid.UUID       `db:"target_id"`
	IPAddress  pgtype.InetCodec `db:"ip_address"`
	CreatedAt  time.Time        `db:"created_at"`
}
