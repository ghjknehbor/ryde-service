package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"ryde-service/internal/model"
)

const (
	// RefundSweepInterval is how often the worker sends pending refunds to the gateway. A refund that
	// failed for a passing reason (network, gateway 5xx) is tried again on the next sweep.
	RefundSweepInterval = 30 * time.Second
	// refundSweepBatch caps the gateway calls of one sweep.
	refundSweepBatch = 50
)

// RefundStore is what RefundWorker needs from the data layer. repository.PaymentRepository satisfies it.
type RefundStore interface {
	PendingRefunds(ctx context.Context, limit int) ([]model.RefundJob, error)
	RecordRefundResult(ctx context.Context, refundID string, succeeded bool, now time.Time) error
}

// RefundGateway sends refunds. payment.MidtransClient satisfies it.
type RefundGateway interface {
	DirectRefund(ctx context.Context, in model.RefundRequest) error
}

// RefundWorker sends the pending refunds that cancellations and late payments recorded (plan D5).
// Cancel and the webhook only write the refund row, so a gateway outage never fails them. The worker
// runs inside the service process; the refund ID is the gateway's refund key, so several instances
// may run it at once without refunding twice.
type RefundWorker struct {
	store    RefundStore
	gateway  RefundGateway
	now      Clock
	interval time.Duration
}

// NewRefundWorker returns a worker that sweeps every RefundSweepInterval.
func NewRefundWorker(store RefundStore, gateway RefundGateway, now Clock) *RefundWorker {
	return &RefundWorker{store: store, gateway: gateway, now: clockOrDefault(now), interval: RefundSweepInterval}
}

// Run sweeps until ctx is cancelled. Errors are logged and the next tick tries again.
func (w *RefundWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.Sweep(ctx)
		}
	}
}

// Sweep sends each pending refund once:
//   - accepted by the gateway: succeeded;
//   - refused for good (model.ErrRefundRejected): failed, logged as an error for a refund by hand;
//   - any other failure: left pending for the next sweep.
//
// Run calls it on every tick; tests call it directly.
func (w *RefundWorker) Sweep(ctx context.Context) {
	jobs, err := w.store.PendingRefunds(ctx, refundSweepBatch)
	if err != nil {
		slog.ErrorContext(ctx, "refund worker: list pending refunds", "error", err)
		return
	}
	for _, job := range jobs {
		err := w.gateway.DirectRefund(ctx, model.RefundRequest{OrderID: job.OrderID, RefundKey: job.RefundID,
			Amount: job.Amount, Reason: job.Reason})
		switch {
		case err == nil:
			w.record(ctx, job, true)
		case errors.Is(err, model.ErrRefundRejected):
			slog.ErrorContext(ctx, "refund worker: refund rejected, refund by hand", "refund_id", job.RefundID,
				"order_id", job.OrderID, "amount", job.Amount, "error", err)
			w.record(ctx, job, false)
		default:
			slog.WarnContext(ctx, "refund worker: refund not sent, retrying next sweep", "refund_id", job.RefundID,
				"error", err)
		}
	}
}

func (w *RefundWorker) record(ctx context.Context, job model.RefundJob, succeeded bool) {
	if err := w.store.RecordRefundResult(ctx, job.RefundID, succeeded, w.now()); err != nil {
		// The gateway has the refund; recording it again on the next sweep is safe (same refund key).
		slog.ErrorContext(ctx, "refund worker: record result", "refund_id", job.RefundID, "succeeded", succeeded, "error", err)
	}
}
