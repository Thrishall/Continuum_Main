package engine

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"continuum/internal/compliance"
	"continuum/internal/domain"
)

// DefaultRule is the ID of the built-in rule. It can be edited or switched off, not deleted.
const DefaultRule = "default"

const (
	preDueMin   = 3  // a loan is "due soon" this close to its due date, with or without a rule
	maxDays     = 15 // furthest a reminder can be from the due date
	maxPerRule  = 5
	maxRules    = 100
	maxSelected = 1000
)

func describe(days int) string {
	switch days {
	case 0:
		return "on the due date"
	case 1:
		return "1 day before the due date"
	}
	return fmt.Sprintf("%d days before the due date", days)
}

// rulesFor returns the enabled rules for a loan. Rules made for that loan
// replace the all-loans rules, so a borrower is not reminded twice.
func (e *Engine) rulesFor(loan string) []domain.ReminderRule {
	var all, own []domain.ReminderRule
	for _, r := range e.d.Rules {
		switch {
		case !r.Enabled:
		case len(r.LoanIDs) == 0:
			all = append(all, r)
		case slices.Contains(r.LoanIDs, loan):
			own = append(own, r)
		}
	}
	if len(own) > 0 {
		return own
	}
	return all
}

// preDueDays is how early a loan moves to "due soon".
func (e *Engine) preDueDays(loan string) int {
	n := preDueMin
	for _, r := range e.rulesFor(loan) {
		n = max(n, r.DaysBefore[0])
	}
	return n
}

// reminder finds the rule day that applies now: the closest one already reached.
// A day that was skipped, for example while blocked, is caught up on later.
func (e *Engine) reminder(l domain.Loan) (rule domain.ReminderRule, days int, ok bool) {
	left := daysLeft(l.DueDate, e.at(l.ID))
	if left < 0 {
		return
	}
	for _, r := range e.rulesFor(l.ID) {
		for _, d := range r.DaysBefore {
			if d >= left && (!ok || d < days) {
				rule, days, ok = r, d, true
			}
		}
	}
	return
}

// nextReminder is the next calendar day on which a rule will contact the borrower.
func (e *Engine) nextReminder(l domain.Loan) (at time.Time, rule string) {
	if l.DoNotContact || l.Disputed {
		return
	}
	switch l.State {
	case domain.Live, domain.PreDue, domain.Cured:
	default:
		return
	}
	left, best := daysLeft(l.DueDate, e.at(l.ID)), -1
	for _, r := range e.rulesFor(l.ID) {
		for _, d := range r.DaysBefore {
			// Today counts only until today's reminder has gone out.
			if d > left || d <= best || (d == left && e.reminded(l, d)) {
				continue
			}
			best, rule = d, r.Name
		}
	}
	if best < 0 {
		return time.Time{}, ""
	}
	return l.DueDate.AddDate(0, 0, -best), rule
}

func (e *Engine) reminded(l domain.Loan, days int) bool {
	suffix := fmt.Sprintf("|%s|%dd", l.DueDate.In(compliance.IST).Format(time.DateOnly), days)
	return slices.ContainsFunc(e.d.Messages, func(m domain.Message) bool {
		return m.LoanID == l.ID && m.Status == domain.Sent && strings.HasSuffix(m.Key, suffix)
	})
}

func (e *Engine) checkRule(r domain.ReminderRule) (domain.ReminderRule, error) {
	bad := func(msg string) (domain.ReminderRule, error) { return r, fmt.Errorf("%w: %s", ErrInvalid, msg) }
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len([]rune(r.Name)) > 60 {
		return bad("give the rule a name of up to 60 characters")
	}
	r.DaysBefore = slices.Clone(r.DaysBefore)
	slices.Sort(r.DaysBefore)
	r.DaysBefore = slices.Compact(r.DaysBefore)
	slices.Reverse(r.DaysBefore)
	n := len(r.DaysBefore)
	if n == 0 || n > maxPerRule {
		return bad(fmt.Sprintf("choose 1 to %d reminder days", maxPerRule))
	}
	if r.DaysBefore[0] > maxDays || r.DaysBefore[n-1] < 0 {
		return bad(fmt.Sprintf("reminder days must be from 0 to %d before the due date", maxDays))
	}
	r.LoanIDs = append([]string{}, r.LoanIDs...)
	slices.Sort(r.LoanIDs)
	r.LoanIDs = slices.Compact(r.LoanIDs)
	if len(r.LoanIDs) > maxSelected {
		return bad("too many loans")
	}
	for _, id := range r.LoanIDs {
		if _, ok := e.loans[id]; !ok {
			return r, fmt.Errorf("%w: %s", ErrUnknownLoan, id)
		}
	}
	return r, nil
}

// SaveRule creates a rule when id is empty and replaces it otherwise.
func (e *Engine) SaveRule(id string, r domain.ReminderRule, actor string) (domain.ReminderRule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.checkRule(r)
	if err != nil {
		return r, err
	}
	i, verb := -1, "created"
	if id != "" {
		verb = "updated"
		if i = slices.IndexFunc(e.d.Rules, func(x domain.ReminderRule) bool { return x.ID == id }); i < 0 {
			return r, ErrUnknownRule
		}
		if id == DefaultRule && len(r.LoanIDs) > 0 {
			return r, fmt.Errorf("%w: the default rule always covers every loan", ErrInvalid)
		}
		r.ID, r.CreatedBy = id, e.d.Rules[i].CreatedBy
	} else {
		if len(e.d.Rules) >= maxRules {
			return r, fmt.Errorf("%w: at most %d rules", ErrInvalid, maxRules)
		}
		r.ID, r.CreatedBy = rand.Text()[:10], actor
	}
	r.UpdatedAt = e.now()
	err = e.tx(func() error {
		if i < 0 {
			e.d.Rules = append(e.d.Rules, r)
		} else {
			e.d.Rules[i] = r
		}
		scope := "every loan"
		if n := len(r.LoanIDs); n > 0 {
			scope = fmt.Sprintf("%d selected loan(s)", n)
		}
		e.log("", actor, "reminder rule %q %s: days before due %v, %s, %s", r.Name, verb, r.DaysBefore, scope, map[bool]string{true: "on", false: "off"}[r.Enabled])
		return nil
	})
	return r, err
}

func (e *Engine) DeleteRule(id, actor string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if id == DefaultRule {
		return fmt.Errorf("%w: the default rule can be switched off but not deleted", ErrInvalid)
	}
	i := slices.IndexFunc(e.d.Rules, func(x domain.ReminderRule) bool { return x.ID == id })
	if i < 0 {
		return ErrUnknownRule
	}
	return e.tx(func() error {
		e.log("", actor, "reminder rule %q deleted", e.d.Rules[i].Name)
		e.d.Rules = slices.Delete(e.d.Rules, i, i+1)
		return nil
	})
}
