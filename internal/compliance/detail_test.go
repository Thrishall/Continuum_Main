package compliance

import (
	"testing"
	"time"

	"continuum/internal/domain"
)

func TestFailedRuleDetail(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, IST)
	rules := Evaluate(domain.Marketing, domain.Account{ContactOptOut: true}, domain.Loan{Disputed: true}, nil, now)
	want := map[string]string{
		"do_not_contact":       "borrower has opted out",
		"open_dispute":         "a dispute is open",
		"no_marketing_consent": "no marketing consent recorded",
	}
	for _, r := range rules {
		if w, ok := want[r.Name]; ok && (r.Passed || r.Detail != w) {
			t.Errorf("%s: passed=%v detail=%q, want %q", r.Name, r.Passed, r.Detail, w)
		}
	}
}
