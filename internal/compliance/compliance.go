// Package compliance has the final say on whether a message may be sent.
// The caps are sample values and the rules cover only part of the regulation:
// confirm both with a compliance team.
package compliance

import (
	"fmt"
	"time"

	"continuum/internal/domain"
)

var IST = time.FixedZone("IST", 5*3600+1800)

const (
	StartHour = 8
	EndHour   = 19
	DailyCap  = 1
	WeeklyCap = 3
)

// Evaluate runs every rule that applies, so the result can be explained.
func Evaluate(kind domain.Kind, a domain.Account, l domain.Loan, history []domain.Message, now time.Time) []domain.Rule {
	var out []domain.Rule
	add := func(name string, ok bool, detail string) {
		out = append(out, domain.Rule{Name: name, Passed: ok, Detail: detail})
	}
	optedOut := a.ContactOptOut || l.DoNotContact
	add("do_not_contact", !optedOut, pick(optedOut, "borrower has opted out", "borrower has not opted out"))
	if kind == domain.Receipt {
		return out
	}
	if kind != domain.Service {
		add("open_dispute", !l.Disputed, pick(l.Disputed, "a dispute is open", "no dispute is open"))
	}
	if kind == domain.Marketing {
		add("no_marketing_consent", a.MarketingConsent, pick(a.MarketingConsent, "marketing consent recorded", "no marketing consent recorded"))
	}
	h := now.In(IST).Hour()
	add("outside_contact_hours", h >= StartHour && h < EndHour, fmt.Sprintf("hour %02d, window %02d-%02d IST", h, StartHour, EndHour))
	day, week := 0, 0
	for _, m := range history {
		if m.AccountID != a.ID || m.Status != domain.Sent || m.Kind == domain.Receipt {
			continue
		}
		age := now.Sub(m.At)
		if age < 24*time.Hour {
			day++
		}
		if age < 7*24*time.Hour {
			week++
		}
	}
	add("daily_cap", day < DailyCap, fmt.Sprintf("%d of %d in 24 hours", day, DailyCap))
	add("weekly_cap", week < WeeklyCap, fmt.Sprintf("%d of %d in 7 days", week, WeeklyCap))
	return out
}

// pick keeps each rule's detail true whether it passed or failed.
func pick(cond bool, yes, no string) string {
	if cond {
		return yes
	}
	return no
}

// Blocked returns the first failed rule, or "".
func Blocked(rules []domain.Rule) string {
	for _, r := range rules {
		if !r.Passed {
			return r.Name
		}
	}
	return ""
}

// Check returns "" if the message is allowed, or the reason it is blocked.
func Check(kind domain.Kind, a domain.Account, l domain.Loan, history []domain.Message, now time.Time) string {
	return Blocked(Evaluate(kind, a, l, history, now))
}
