package model_test

import (
	"testing"

	"ryde-service/internal/model"
)

func TestMidtransOutcome(t *testing.T) {
	tests := []struct {
		status, fraud string
		want          model.PaymentOutcome
	}{
		{"settlement", "", model.PaymentOutcomePaid},
		{"SETTLEMENT", "", model.PaymentOutcomePaid},
		{"PENDING", "accept", model.PaymentOutcomeNone},
		{"capture", "ACCEPT", model.PaymentOutcomePaid},
		{"capture", "accept", model.PaymentOutcomePaid},
		{"capture", "", model.PaymentOutcomePaid},
		{"capture", "challenge", model.PaymentOutcomeNone},
		{"capture", "deny", model.PaymentOutcomeNone},
		{"deny", "", model.PaymentOutcomeFailed},
		{"cancel", "", model.PaymentOutcomeFailed},
		{"failure", "", model.PaymentOutcomeFailed},
		{"expire", "", model.PaymentOutcomeExpired},
		{"pending", "", model.PaymentOutcomeNone},
		{"refund", "", model.PaymentOutcomeNone},
		{"partial_refund", "", model.PaymentOutcomeNone},
		{"something new", "", model.PaymentOutcomeNone},
	}
	for _, tt := range tests {
		t.Run(tt.status+"/"+tt.fraud, func(t *testing.T) {
			if got := model.MidtransOutcome(tt.status, tt.fraud); got != tt.want {
				t.Errorf("MidtransOutcome(%q, %q) = %s, want %s", tt.status, tt.fraud, got, tt.want)
			}
		})
	}
}

func TestParseGatewayAmount(t *testing.T) {
	tests := []struct {
		in     string
		want   int64
		wantOK bool
	}{
		{"55600.00", 55600, true},
		{"55600", 55600, true},
		{"55600.0", 0, false},
		{"0.00", 0, false},
		{"055600.00", 0, false},
		{"+55600.00", 0, false},
		{"55600.50", 0, false},
		{"55600.000", 0, false},
		{"-1.00", 0, false},
		{"abc", 0, false},
		{"", 0, false},
		{"1e5", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := model.ParseGatewayAmount(tt.in)

			if got != tt.want || ok != tt.wantOK {
				t.Errorf("ParseGatewayAmount(%q) = %d, %v; want %d, %v", tt.in, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestPaymentEventNote_NeedsAttention(t *testing.T) {
	for _, note := range []model.PaymentEventNote{model.NoteStaleOrderPaid, model.NoteAmountMismatch} {
		if !note.NeedsAttention() {
			t.Errorf("%q.NeedsAttention() = false, want true", note)
		}
	}
	for _, note := range []model.PaymentEventNote{model.NoteDuplicate, model.NoteAssigned, model.NoteRefundedClosed} {
		if note.NeedsAttention() {
			t.Errorf("%q.NeedsAttention() = true, want false", note)
		}
	}
}
