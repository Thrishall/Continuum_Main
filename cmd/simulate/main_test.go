package main

import (
	"testing"
	"time"

	"continuum/internal/domain"
)

func TestMeasureDisputeStatus(t *testing.T) {
	raised := day0.Add(24 * time.Hour)
	resolved := day0.Add(48 * time.Hour)
	sent := day0.Add(72 * time.Hour)

	b := borrower{
		loan:    domain.Loan{ID: "L1"},
		account: domain.Account{ID: "A1"},
		events: []domain.Event{
			{Type: domain.EventDisputeRaised, At: raised},
			{Type: domain.EventDisputeResolved, At: resolved},
		},
	}

	sends := []send{
		{account: "A1", loan: "L1", text: "missed_reminder", at: sent},
	}

	got := measure([]borrower{b}, sends)

	if got.inDispute != 0 {
		t.Errorf("inDispute = %d, want 0 after dispute resolution", got.inDispute)
	}
}
