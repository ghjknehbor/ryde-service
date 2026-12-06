package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"ryde-service/internal/model"
	"ryde-service/internal/service"
)

// fakeRefundStore is an in-memory service.RefundStore that records the results.
type fakeRefundStore struct {
	jobs      []model.RefundJob
	listErr   error
	recordErr error
	results   map[string]bool // refund ID -> succeeded
}

func (f *fakeRefundStore) PendingRefunds(context.Context, int) ([]model.RefundJob, error) {
	return f.jobs, f.listErr
}

func (f *fakeRefundStore) RecordRefundResult(_ context.Context, refundID string, succeeded bool, _ time.Time) error {
	if f.results == nil {
		f.results = map[string]bool{}
	}
	f.results[refundID] = succeeded
	return f.recordErr
}

// fakeRefundGateway answers each refund ID with a canned error (nil = accepted) and records the requests.
type fakeRefundGateway struct {
	errs map[string]error
	sent []model.RefundRequest
}

func (f *fakeRefundGateway) DirectRefund(_ context.Context, in model.RefundRequest) error {
	f.sent = append(f.sent, in)
	return f.errs[in.RefundKey]
}

func TestRefundWorker_Sweep(t *testing.T) {
	store := &fakeRefundStore{jobs: []model.RefundJob{
		{RefundID: "r-ok", OrderID: "o-1", Amount: 50600, Reason: model.RefundReasonPassengerCancel},
		{RefundID: "r-rejected", OrderID: "o-2", Amount: 55600, Reason: model.RefundReasonNoDriver},
		{RefundID: "r-later", OrderID: "o-3", Amount: 55600, Reason: model.RefundReasonBookingClosed},
	}}
	gateway := &fakeRefundGateway{errs: map[string]error{
		"r-rejected": fmt.Errorf("%w: 412 cannot modify", model.ErrRefundRejected),
		"r-later":    fmt.Errorf("%w: refund api answered 503", model.ErrGatewayUnavailable),
	}}
	worker := service.NewRefundWorker(store, gateway, newTestClock().Clock())

	worker.Sweep(context.Background())

	want := map[string]bool{"r-ok": true, "r-rejected": false}
	if fmt.Sprint(store.results) != fmt.Sprint(want) {
		t.Errorf("recorded = %v, want %v (r-later left pending for the next sweep)", store.results, want)
	}
	first := model.RefundRequest{OrderID: "o-1", RefundKey: "r-ok", Amount: 50600, Reason: model.RefundReasonPassengerCancel}
	if len(gateway.sent) != 3 || gateway.sent[0] != first {
		t.Errorf("sent = %+v, want 3 requests, the first %+v (refund ID as refund key)", gateway.sent, first)
	}
}

func TestRefundWorker_SweepSurvivesStoreErrors(t *testing.T) {
	t.Run("listing fails", func(t *testing.T) {
		gateway := &fakeRefundGateway{}
		worker := service.NewRefundWorker(&fakeRefundStore{listErr: errors.New("db down")}, gateway, newTestClock().Clock())

		worker.Sweep(context.Background())

		if len(gateway.sent) != 0 {
			t.Errorf("sent %d refunds, want none", len(gateway.sent))
		}
	})
	t.Run("recording fails", func(t *testing.T) {
		store := &fakeRefundStore{jobs: []model.RefundJob{{RefundID: "r-1"}, {RefundID: "r-2"}}, recordErr: errors.New("db down")}
		gateway := &fakeRefundGateway{}
		worker := service.NewRefundWorker(store, gateway, newTestClock().Clock())

		worker.Sweep(context.Background())

		if len(gateway.sent) != 2 {
			t.Errorf("sent %d refunds, want both (one failed record does not stop the sweep)", len(gateway.sent))
		}
	})
}

func TestRefundWorker_RunStopsOnCancel(t *testing.T) {
	worker := service.NewRefundWorker(&fakeRefundStore{}, &fakeRefundGateway{}, newTestClock().Clock())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		worker.Run(ctx)
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
