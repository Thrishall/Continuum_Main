package engine

import (
	"fmt"
	"slices"
	"time"

	"continuum/internal/compliance"
	"continuum/internal/domain"
	"continuum/internal/journey"
)

type Row struct {
	domain.Loan
	Name     string            `json:"name"`
	Next     journey.Treatment `json:"next"`
	Escalate string            `json:"escalate,omitempty"`
	// Date is this loan's own date; it differs from Now after "next day" on one loan.
	Date         time.Time `json:"date"`
	DaysLeft     int       `json:"days_left"`
	NextReminder time.Time `json:"next_reminder,omitzero"`
	ReminderRule string    `json:"reminder_rule,omitempty"`
}

type Portfolio struct {
	Loans          int            `json:"loans"`
	ByState        map[string]int `json:"by_state"`
	OverduePaise   int64          `json:"overdue_paise"`
	CollectedPaise int64          `json:"collected_paise"`
	Messages       map[string]int `json:"messages"`
	Blocked        map[string]int `json:"blocked"`
}

type View struct {
	Now       time.Time             `json:"now"`
	Demo      bool                  `json:"demo"`
	Portfolio Portfolio             `json:"portfolio"`
	Rules     []domain.ReminderRule `json:"rules"`
	Loans     []Row                 `json:"loans"`
	Messages  []domain.Message      `json:"messages"`
	Decisions []domain.Decision     `json:"decisions"`
	Audit     []domain.Audit        `json:"audit"`
}

func (e *Engine) row(l domain.Loan, a domain.Account) Row {
	r := Row{Loan: l, Name: a.BorrowerName, Next: journey.Decide(l), Date: e.at(l.ID), DaysLeft: daysLeft(l.DueDate, e.at(l.ID))}
	r.NextReminder, r.ReminderRule = e.nextReminder(l)
	if l.State == domain.PreDue && !l.Disputed && !l.DoNotContact {
		p, ok := e.plan(l)
		sent := slices.ContainsFunc(e.d.Messages, func(m domain.Message) bool { return m.Key == p.key && m.Status == domain.Sent })
		if !ok || sent {
			r.Next = journey.NoAction // no rule applies, or its reminder has gone out
		}
	}
	switch {
	case l.State == domain.Closed:
	case l.Disputed:
		r.Escalate = "dispute"
	case l.BrokenPTPs >= 2:
		r.Escalate = "repeated broken promises"
	}
	return r
}

// Snapshot holds totals, all loans and the latest activity.
func (e *Engine) Snapshot() View {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := Portfolio{ByState: map[string]int{}, Messages: map[string]int{}, Blocked: map[string]int{}}
	v := View{Now: e.now(), Demo: e.demo, Loans: []Row{}, Rules: slices.Clone(e.d.Rules)}
	for _, l := range e.d.Loans {
		_, a, ok := e.find(l.ID)
		if !ok {
			continue
		}
		p.Loans++
		p.ByState[string(l.State)]++
		p.CollectedPaise += l.CollectedPaise
		if l.State == domain.EarlyDPD || l.State == domain.PTPActive {
			p.OverduePaise += l.EMIPaise - l.PaidPaise
		}
		v.Loans = append(v.Loans, e.row(l, a))
	}
	for _, m := range e.d.Messages {
		p.Messages[m.Status]++
		if m.Status == domain.Blocked {
			p.Blocked[m.Note]++
		}
	}
	v.Portfolio = p
	v.Messages = last(e.d.Messages, 100)
	v.Decisions = last(e.d.Decisions, 100)
	v.Audit = last(e.d.Audit, 100)
	return v
}

type Detail struct {
	Loan      Row                `json:"loan"`
	Allowed   []domain.EventType `json:"allowed_events"`
	Messages  []domain.Message   `json:"messages"`
	Decisions []domain.Decision  `json:"decisions"`
	Audit     []domain.Audit     `json:"audit"`
}

func (e *Engine) Detail(id string) (Detail, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i, a, ok := e.find(id)
	if !ok {
		return Detail{}, ErrUnknownLoan
	}
	return Detail{
		Loan:      e.row(e.d.Loans[i], a),
		Allowed:   e.allowed(e.d.Loans[i]),
		Messages:  last(only(e.d.Messages, func(m domain.Message) bool { return m.LoanID == id }), 50),
		Decisions: last(only(e.d.Decisions, func(d domain.Decision) bool { return d.LoanID == id }), 50),
		Audit:     last(only(e.d.Audit, func(a domain.Audit) bool { return a.LoanID == id }), 50),
	}, nil
}

// allowed lists the events a person can record now, so the UI offers only those.
func (e *Engine) allowed(l domain.Loan) []domain.EventType {
	out := []domain.EventType{}
	for _, t := range []domain.EventType{domain.EventPaid, domain.EventPartial, domain.EventBounced, domain.EventMissed,
		domain.EventPTPCreated, domain.EventDisputeRaised, domain.EventDisputeResolved, domain.EventOptOut} {
		ev := domain.Event{Type: t, LoanID: l.ID}
		switch t {
		case domain.EventPartial:
			ev.AmountPaise = 1
		case domain.EventPTPCreated:
			ev.PromiseFor = e.at(l.ID).Add(24 * time.Hour)
		case domain.EventOptOut:
			if l.DoNotContact {
				continue
			}
		}
		if e.validate(ev, l) != nil {
			continue
		}
		if _, err := journey.Apply(l, ev); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// Statement is a plain-text summary of the loan's recorded activity.
func (e *Engine) Statement(id string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i, a, ok := e.find(id)
	if !ok {
		return "", ErrUnknownLoan
	}
	l := e.d.Loans[i]
	s := fmt.Sprintf("LOAN STATEMENT (demo, synthetic data)\nLoan %s  Borrower %s\nState %s  EMI Rs %s  EMIs left %d\nCollected Rs %s\n\nActivity:\n",
		l.ID, a.BorrowerName, l.State, rupees(l.EMIPaise), l.RemainingEMIs, rupees(l.CollectedPaise))
	for _, x := range e.d.Audit {
		if x.LoanID == id {
			s += x.At.In(compliance.IST).Format("2006-01-02 15:04") + "  " + x.What + "\n"
		}
	}
	return s, nil
}

// Export returns a copy of the data, for reports.
func (e *Engine) Export() Data {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.d.clone()
}

func only[T any](s []T, keep func(T) bool) []T {
	out := []T{}
	for _, x := range s {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

// last returns a newest-first copy of the final n items.
func last[T any](s []T, n int) []T {
	out := append([]T{}, s[max(0, len(s)-n):]...) // never nil, so JSON gets [] and not null
	slices.Reverse(out)
	return out
}
