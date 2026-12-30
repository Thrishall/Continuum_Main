package compliance

import (
	"testing"
	"time"

	"continuum/internal/domain"
)

func TestCheck(t *testing.T) {
	noon := time.Date(2027, 1, 5, 12, 0, 0, 0, IST)
	a := domain.Account{ID: "A1"}
	sent := []domain.Message{{AccountID: "A1", Status: "sent", Kind: domain.Collection, At: noon.Add(-time.Hour)}}
	cases := []struct {
		name string
		kind domain.Kind
		h    []domain.Message
		now  time.Time
		want string
	}{
		{"allowed", domain.Collection, nil, noon, ""},
		{"night", domain.Collection, nil, noon.Add(10 * time.Hour), "outside_contact_hours"},
		{"cap", domain.Collection, sent, noon, "daily_cap"},
		{"receipt ignores cap", domain.Receipt, sent, noon, ""},
		{"marketing needs consent", domain.Marketing, nil, noon, "no_marketing_consent"},
	}
	for _, c := range cases {
		if got := Check(c.kind, a, domain.Loan{}, c.h, c.now); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
