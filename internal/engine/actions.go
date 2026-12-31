package engine

import (
	"fmt"
	"slices"

	"continuum/internal/domain"
)

// Actions that can run on selected loans or on every loan.
const (
	ActRun       = "run"
	ActNextDay   = "next_day"
	ActStatement = "statement"
)

// Result says what an action did for one loan.
type Result struct {
	LoanID  string `json:"loan_id"`
	Outcome string `json:"outcome"` // sent, blocked, pending, failed, cancelled, already_sent, on_hold or nothing_due
	Detail  string `json:"detail"`
}

// Act runs one action. An empty list means every loan.
func (e *Engine) Act(action string, ids []string, actor string) ([]Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(ids) > maxSelected {
		return nil, fmt.Errorf("%w: select at most %d loans", ErrInvalid, maxSelected)
	}
	var only map[string]bool
	if len(ids) > 0 {
		only = map[string]bool{}
		for _, id := range ids {
			if _, ok := e.loans[id]; !ok {
				return nil, fmt.Errorf("%w: %s", ErrUnknownLoan, id)
			}
			only[id] = true
		}
	}
	mark := len(e.d.Decisions)
	already := map[string]bool{}
	var err error
	switch action {
	case ActRun:
		err = e.cycle(only)
	case ActNextDay:
		if err = e.nextDay(only, actor); err == nil {
			err = e.cycle(only)
		}
	case ActStatement:
		err = e.statements(only, already)
	default:
		err = fmt.Errorf("%w: unknown action", ErrInvalid)
	}
	if err != nil {
		return nil, err
	}
	return e.results(only, mark, already), nil
}

// nextDay moves the shared demo clock, or only the selected loans' dates.
func (e *Engine) nextDay(only map[string]bool, actor string) error {
	if !e.demo {
		return fmt.Errorf("%w: the clock can only be moved in demo mode", ErrInvalid)
	}
	return e.tx(func() error {
		if only == nil {
			e.d.Now = e.d.Now.AddDate(0, 0, 1)
			return nil
		}
		for i := range e.d.Loans {
			if id := e.d.Loans[i].ID; only[id] {
				e.d.Loans[i].DaysAhead++
				e.log(id, actor, "demo date moved to %s for this loan only", e.at(id).Format("2 Jan 2006"))
			}
		}
		return nil
	})
}

// statements queues this year's statement notice, once per loan.
func (e *Engine) statements(only, already map[string]bool) error {
	err := e.tx(func() error {
		for _, l := range e.d.Loans {
			if only != nil && !only[l.ID] {
				continue
			}
			_, a, ok := e.find(l.ID)
			if !ok {
				continue
			}
			key := fmt.Sprintf("statement|%s|%d", l.ID, e.at(l.ID).Year())
			already[l.ID] = slices.ContainsFunc(e.d.Messages, func(m domain.Message) bool { return m.Key == key && m.Status == domain.Sent })
			e.queue(l, a, domain.Service, "statement", key, "Your loan statement is ready.", "")
		}
		return nil
	})
	if err == nil {
		e.dispatch(only)
	}
	return err
}

func (e *Engine) results(only map[string]bool, mark int, already map[string]bool) []Result {
	newest := map[string]domain.Decision{}
	for _, d := range e.d.Decisions[mark:] {
		// A cancelled reminder matters less than what replaced it.
		if old, seen := newest[d.LoanID]; !seen || old.Outcome == domain.Cancelled || d.Outcome != domain.Cancelled {
			newest[d.LoanID] = d
		}
	}
	waiting := map[string]domain.Message{}
	for _, m := range e.d.Messages {
		if m.Status == domain.Blocked || m.Status == domain.Pending {
			waiting[m.LoanID] = m
		}
	}
	out := []Result{}
	for _, l := range e.d.Loans {
		if only != nil && !only[l.ID] {
			continue
		}
		r := Result{LoanID: l.ID, Outcome: "nothing_due", Detail: "no message is due"}
		if d, ok := newest[l.ID]; ok {
			r.Outcome, r.Detail = d.Outcome, d.Action+": "+d.Reason
		} else if already[l.ID] {
			r.Outcome, r.Detail = "already_sent", "this year's statement notice was already sent"
		} else if m, ok := waiting[l.ID]; ok {
			r.Outcome, r.Detail = m.Status, m.Action+": "+m.Note
		} else if l.DoNotContact || e.d.Accounts[e.accts[l.AccountID]].ContactOptOut {
			r.Outcome, r.Detail = "on_hold", "the borrower has opted out of contact"
		} else if l.Disputed {
			r.Outcome, r.Detail = "on_hold", "a dispute is open, so follow-up is paused"
		} else if l.State == domain.PTPActive {
			r.Outcome, r.Detail = "on_hold", "waiting for the promised payment date"
		}
		out = append(out, r)
	}
	return out
}
