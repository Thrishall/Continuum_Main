// Package engine ties events, the state machine, compliance and channels together.
// Every change is saved before it takes effect. Messages are queued in an outbox
// and sent afterwards, so a failed save never sends anything.
package engine

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"continuum/internal/channel"
	"continuum/internal/compliance"
	"continuum/internal/domain"
	"continuum/internal/journey"
)

var (
	ErrUnknownLoan = errors.New("unknown loan")
	ErrUnknownRule = errors.New("unknown reminder rule")
	ErrDuplicate   = errors.New("duplicate event")
	ErrConflict    = errors.New("event id already used with different content")
	ErrInvalid     = errors.New("invalid event")
	ErrPersist     = errors.New("could not save; nothing was changed")
)

const (
	payEarly    = 7 // an EMI can be paid from this many days before it is due
	topUpAfter  = 6 // on-time payments needed for an offer
	maxAttempts = 3
)

var backoff = []time.Duration{time.Minute, 5 * time.Minute}

type Options struct {
	Demo bool // simulated clock, and unpaid dues are marked missed automatically
}

type Engine struct {
	mu     sync.Mutex
	d      Data
	sender channel.Sender
	path   string // empty means do not save
	demo   bool
	loans  map[string]int // loan id -> position; loans are never reordered
	accts  map[string]int
}

func New(d Data, s channel.Sender, path string, o Options) *Engine {
	if d.Events == nil {
		d.Events = map[string]string{}
	}
	if d.Now.IsZero() {
		d.Now = time.Date(2026, 12, 30, 10, 0, 0, 0, compliance.IST)
	}
	optedOut := map[string]bool{}
	for _, a := range d.Accounts {
		optedOut[a.ID] = a.ContactOptOut
	}
	for i := range d.Loans {
		if optedOut[d.Loans[i].AccountID] {
			d.Loans[i].DoNotContact = true
		}
	}
	e := &Engine{d: d, sender: s, path: path, demo: o.Demo, loans: map[string]int{}, accts: map[string]int{}}
	for i, l := range d.Loans {
		e.loans[l.ID] = i
	}
	for i, a := range d.Accounts {
		e.accts[a.ID] = i
	}
	if e.d.Rules == nil {
		e.d.Rules = []domain.ReminderRule{{ID: DefaultRule, Name: "Default reminder", DaysBefore: []int{5}, LoanIDs: []string{}, Enabled: true, CreatedBy: "system", UpdatedAt: e.now()}}
	}
	return e
}

func (e *Engine) now() time.Time {
	if e.demo {
		return e.d.Now
	}
	return time.Now()
}

// at is the time for one loan, which can be ahead of the shared demo clock.
func (e *Engine) at(loan string) time.Time {
	if i, ok := e.loans[loan]; ok && e.demo {
		return e.now().AddDate(0, 0, e.d.Loans[i].DaysAhead)
	}
	return e.now()
}

// daysLeft counts calendar days in IST until the due date. Negative is overdue.
func daysLeft(due, now time.Time) int {
	day := func(t time.Time) time.Time {
		y, m, d := t.In(compliance.IST).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return int(day(due).Sub(day(now)).Hours() / 24)
}

// tx applies fn and saves. On any error the previous data is restored.
func (e *Engine) tx(fn func() error) error {
	prev := e.d.clone()
	err := fn()
	if err == nil && e.path != "" {
		if werr := write(e.path, e.d); werr != nil {
			err = fmt.Errorf("%w: %v", ErrPersist, werr)
		}
	}
	if err != nil {
		e.d = prev
	}
	return err
}

func (e *Engine) find(id string) (int, domain.Account, bool) {
	i, ok := e.loans[id]
	if !ok {
		return 0, domain.Account{}, false
	}
	k, ok := e.accts[e.d.Loans[i].AccountID]
	if !ok {
		return 0, domain.Account{}, false
	}
	return i, e.d.Accounts[k], true
}

func (e *Engine) log(loan, actor, format string, args ...any) {
	e.d.Audit = append(e.d.Audit, domain.Audit{At: e.at(loan), LoanID: loan, Actor: actor, What: fmt.Sprintf(format, args...)})
}

func (e *Engine) decide(loan, action, reason, outcome string, rules []domain.Rule) {
	e.d.Decisions = append(e.d.Decisions, domain.Decision{At: e.at(loan), LoanID: loan, Action: action, Reason: reason, Outcome: outcome, Rules: rules})
}

// Handle applies one external event exactly once, then sends what it queued.
func (e *Engine) Handle(ev domain.Event, actor string) (domain.State, error) {
	if ev.ID == "" || ev.LoanID == "" || len(ev.ID) > 128 {
		return "", fmt.Errorf("%w: id (max 128) and loan_id are required", ErrInvalid)
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(raw))

	e.mu.Lock()
	defer e.mu.Unlock()
	if old, seen := e.d.Events[ev.ID]; seen {
		if old != hash {
			return "", ErrConflict
		}
		return "", ErrDuplicate
	}
	var state domain.State
	err = e.tx(func() (err error) {
		if state, err = e.apply(ev, actor); err == nil {
			e.d.Events[ev.ID] = hash
		}
		return
	})
	if err != nil {
		return "", err
	}
	e.dispatch(nil)
	return state, nil
}

func (e *Engine) validate(ev domain.Event, l domain.Loan) error {
	bad := func(msg string) error { return fmt.Errorf("%w: %s", ErrInvalid, msg) }
	switch ev.Type {
	case domain.EventDueSoon, domain.EventMissed, domain.EventBounced, domain.EventPartial, domain.EventPaid,
		domain.EventActivated, domain.EventPTPCreated, domain.EventPTPBroken, domain.EventDisputeRaised,
		domain.EventDisputeResolved, domain.EventOptOut, domain.EventClosed:
	default:
		return bad("unknown type")
	}
	now := e.at(l.ID)
	left := daysLeft(l.DueDate, now)
	late := l.State == domain.EarlyDPD || l.State == domain.PTPActive
	balance := l.EMIPaise - l.PaidPaise
	switch {
	case ev.Type == domain.EventMissed && left >= 0:
		return bad("this EMI is not past its due date yet")
	case ev.Type == domain.EventBounced && left > 0:
		return bad("this EMI is not due yet, so no debit can bounce")
	case (ev.Type == domain.EventPaid || ev.Type == domain.EventPartial) && !late && left > payEarly:
		return bad(fmt.Sprintf("no EMI is payable yet; the next one opens %d days before %s", payEarly, l.DueDate.In(compliance.IST).Format("2 Jan 2006")))
	case ev.Type == domain.EventPTPBroken && l.Disputed:
		return bad("promises are paused while a dispute is open")
	case ev.Type == domain.EventPartial && (ev.AmountPaise <= 0 || ev.AmountPaise > balance):
		return bad(fmt.Sprintf("amount_paise must be between 1 and the balance %d", balance))
	case ev.Type == domain.EventPaid && ev.AmountPaise != 0 && ev.AmountPaise != balance:
		return bad(fmt.Sprintf("payment_received must equal the balance %d; use partial_payment otherwise", balance))
	case ev.Type != domain.EventPartial && ev.Type != domain.EventPaid && ev.AmountPaise != 0:
		return bad("amount_paise is only for payments")
	case ev.Type == domain.EventPTPCreated && (!ev.PromiseFor.After(now) || ev.PromiseFor.After(now.Add(14*24*time.Hour))):
		return bad("ptp_created needs a future promise_for within 14 days")
	}
	return nil
}

// apply changes the loan. It queues messages but never sends them.
func (e *Engine) apply(ev domain.Event, actor string) (domain.State, error) {
	i, a, ok := e.find(ev.LoanID)
	if !ok {
		return "", ErrUnknownLoan
	}
	before := e.d.Loans[i]
	if err := e.validate(ev, before); err != nil {
		return "", err
	}
	after, err := journey.Apply(before, ev)
	if err != nil {
		return "", err
	}
	balance := before.EMIPaise - before.PaidPaise
	full := ev.Type == domain.EventPaid || (ev.Type == domain.EventPartial && ev.AmountPaise == balance)
	switch ev.Type {
	case domain.EventPTPCreated:
		after.PromiseFor = ev.PromiseFor
	case domain.EventPTPBroken:
		after.BrokenPTPs++
		after.PromiseFor = time.Time{}
	case domain.EventPartial:
		after.CollectedPaise += ev.AmountPaise
	case domain.EventDisputeRaised:
		after.DisputedAt = e.at(after.ID)
	case domain.EventDisputeResolved:
		// The promise was paused, so the borrower gets that time back.
		if after.State == domain.PTPActive && !after.DisputedAt.IsZero() {
			after.PromiseFor = after.PromiseFor.Add(e.at(after.ID).Sub(after.DisputedAt))
		}
		after.DisputedAt = time.Time{}
	}
	if full {
		if ev.Type == domain.EventPaid {
			after.CollectedPaise += balance
		}
		if before.State == domain.EarlyDPD || before.State == domain.PTPActive {
			after.LatePayments++
		} else {
			after.OnTime++
		}
		after.PromiseFor = time.Time{}
		after.DueDate = after.DueDate.AddDate(0, 1, 0)
		after.RemainingEMIs--
		if after.RemainingEMIs <= 0 {
			after.State = domain.Closed
		}
	}
	e.d.Loans[i] = after
	e.log(after.ID, actor, "%s: %s -> %s", ev.Type, before.State, after.State)

	if ev.Type == domain.EventOptOut {
		for k := range e.d.Accounts {
			if e.d.Accounts[k].ID == a.ID {
				e.d.Accounts[k].ContactOptOut = true
			}
		}
		for k := range e.d.Loans {
			if e.d.Loans[k].AccountID == a.ID {
				e.d.Loans[k].DoNotContact = true
			}
		}
		e.cancel("borrower opted out", func(m domain.Message) bool { return m.AccountID == a.ID })
	}
	notReceipt := func(m domain.Message) bool { return m.LoanID == after.ID && m.Kind != domain.Receipt }
	switch {
	case full:
		e.cancel("payment received", notReceipt)
	case ev.Type == domain.EventDisputeRaised:
		e.cancel("dispute raised", notReceipt)
	case ev.Type == domain.EventPartial:
		e.cancel("balance changed", notReceipt)
	}
	if full || ev.Type == domain.EventPartial {
		text := "Payment received. Your EMI is paid."
		if !full {
			text = fmt.Sprintf("Part payment received. Balance: Rs %s.", rupees(after.EMIPaise-after.PaidPaise))
		}
		e.queue(after, a, domain.Receipt, "receipt", "receipt|"+ev.ID, text, "")
	}
	return after.State, nil
}

// cancel stops queued and blocked messages that match.
func (e *Engine) cancel(why string, match func(domain.Message) bool) {
	for i, m := range e.d.Messages {
		if (m.Status == domain.Pending || m.Status == domain.Blocked) && match(m) {
			e.d.Messages[i].Status, e.d.Messages[i].Note = domain.Cancelled, why
			e.decide(m.LoanID, m.Action, why, domain.Cancelled, nil)
			e.log(m.LoanID, "system", "%s cancelled: %s", m.Action, why)
		}
	}
}

// queue adds a message once per key. A blocked one is queued again.
func (e *Engine) queue(l domain.Loan, a domain.Account, kind domain.Kind, action, key, text, why string) {
	m := domain.Message{Key: key, LoanID: l.ID, AccountID: a.ID, Kind: kind, Action: action, Text: text, Why: why, Status: domain.Pending, At: e.at(l.ID)}
	i := slices.IndexFunc(e.d.Messages, func(m domain.Message) bool { return m.Key == key })
	switch {
	case i < 0:
		e.d.Messages = append(e.d.Messages, m)
	case e.d.Messages[i].Status == domain.Blocked:
		m.Note = e.d.Messages[i].Note
		e.d.Messages[i] = m
	}
}

// dispatch sends due messages, rechecking the rules immediately before each one.
// A nil set means every loan.
func (e *Engine) dispatch(only map[string]bool) {
	for i := range e.d.Messages {
		m := e.d.Messages[i]
		if m.Status != domain.Pending || (only != nil && !only[m.LoanID]) || m.NextAttempt.After(e.at(m.LoanID)) {
			continue
		}
		if err := e.tx(func() error { e.deliver(i); return nil }); err != nil {
			slog.Error("dispatch not saved", "loan", m.LoanID, "error", err)
			return
		}
	}
}

func (e *Engine) deliver(i int) {
	m := e.d.Messages[i]
	k, a, ok := e.find(m.LoanID)
	if !ok {
		return
	}
	l := e.d.Loans[k]
	now := e.at(l.ID)
	rules := compliance.Evaluate(m.Kind, a, l, e.d.Messages, now)
	reason := "allowed by all rules"
	if m.Why != "" {
		reason = m.Why + "; " + reason
	}
	stale := m.Kind == domain.Collection && string(journey.Decide(l)) != m.Action
	if m.Kind == domain.Service && m.Action != "statement" {
		p, ok := e.plan(l) // the due date, the balance or the reminder rule may have changed
		stale = !ok || p.key != m.Key
	}
	if stale {
		m.Status, m.Note, reason = domain.Cancelled, "no longer applies", "the loan changed after this was queued"
	} else if why := compliance.Blocked(rules); why != "" {
		changed := m.Note != why
		m.Status, m.Note, reason = domain.Blocked, why, "blocked by "+why
		m.At = now
		e.d.Messages[i] = m
		if changed {
			e.decide(l.ID, m.Action, reason, m.Status, rules)
			e.log(l.ID, "system", "%s blocked: %s", m.Action, why)
		}
		return
	} else {
		m.Attempts++
		m.At = now
		if err := e.sender.Send(m.Key, a.Phone, m.Text); err == nil {
			m.Status, m.Note = domain.Sent, fmt.Sprintf("attempt %d", m.Attempts)
			if m.Kind == domain.Marketing {
				e.d.Loans[k].Offered = true
			}
		} else if m.Attempts >= maxAttempts {
			m.Status, m.Note, reason = domain.Failed, err.Error(), "retries used up"
		} else {
			m.Status, m.Note, reason = domain.Pending, err.Error(), "will retry"
			m.NextAttempt = now.Add(backoff[m.Attempts-1])
		}
	}
	e.d.Messages[i] = m
	e.decide(l.ID, m.Action, reason, m.Status, rules)
	e.log(l.ID, "system", "%s %s (%s)", m.Action, m.Status, m.Note)
}

func rupees(p int64) string { return fmt.Sprintf("%d.%02d", p/100, p%100) }

// Run is one scheduler cycle for every loan.
func (e *Engine) Run() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cycle(nil)
}

// cycle moves time-based states, queues contacts and sends. Nil means every loan.
func (e *Engine) cycle(only map[string]bool) error {
	err := e.tx(func() error {
		current := map[string]string{} // loan -> the message key that applies now
		for i := range e.d.Loans {
			l := e.d.Loans[i]
			if only != nil && !only[l.ID] {
				continue
			}
			now := e.at(l.ID)
			left := daysLeft(l.DueDate, now)
			var t domain.EventType
			switch {
			case (l.State == domain.Live || l.State == domain.Cured) && left <= e.preDueDays(l.ID):
				t = domain.EventDueSoon
			case e.demo && l.State == domain.PreDue && left < 0:
				t = domain.EventMissed // a real system gets this from the loan system
			case l.State == domain.PTPActive && !l.Disputed && now.After(l.PromiseFor.Add(24*time.Hour)):
				t = domain.EventPTPBroken
			}
			if t != "" {
				if _, err := e.apply(domain.Event{Type: t, LoanID: l.ID, At: now}, "scheduler"); err != nil {
					return err
				}
			}
			k, a, ok := e.find(l.ID)
			if !ok {
				continue
			}
			l = e.d.Loans[k]
			current[l.ID] = ""
			if p, ok := e.plan(l); ok {
				current[l.ID] = p.key
				e.queue(l, a, p.kind, p.action, p.key, p.text, p.why)
			} else {
				e.offer(l, a)
			}
		}
		// A reminder blocked earlier is out of date once a newer one applies.
		e.cancel("out of date", func(m domain.Message) bool {
			key, seen := current[m.LoanID]
			reminder := m.Kind == domain.Collection || (m.Kind == domain.Service && m.Action != "statement")
			return seen && m.Status == domain.Blocked && reminder && m.Key != key
		})
		// A blocked statement notice gets another try, but never uses up the
		// day's message while a repayment reminder is waiting to go out.
		waiting := map[string]bool{}
		for _, m := range e.d.Messages {
			if m.Status == domain.Pending && m.Key == current[m.LoanID] {
				waiting[m.LoanID] = true
			}
		}
		for i, m := range e.d.Messages {
			if _, seen := current[m.LoanID]; seen && !waiting[m.LoanID] && m.Status == domain.Blocked && m.Action == "statement" {
				e.d.Messages[i].Status = domain.Pending
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	e.dispatch(only)
	return nil
}

type contact struct {
	kind                   domain.Kind
	action, key, text, why string
}

// plan is the reminder that applies to a loan right now, if any.
func (e *Engine) plan(l domain.Loan) (contact, bool) {
	amt := rupees(l.EMIPaise - l.PaidPaise)
	due := l.DueDate.In(compliance.IST).Format("2 Jan 2006")
	t := journey.Decide(l)
	c := contact{kind: domain.Collection, action: string(t)}
	switch t {
	case journey.DueReminder:
		c.text = fmt.Sprintf("Your EMI of Rs %s is due on %s.", amt, due)
	case journey.MissedReminder:
		c.text = fmt.Sprintf("Your EMI of Rs %s due on %s is unpaid. Pay, or tell us when you can.", amt, due)
	case journey.BounceNotice:
		c.text = fmt.Sprintf("Your auto-debit of Rs %s did not go through. Please check your account or pay another way.", amt)
	case journey.BalanceReminder:
		c.text = fmt.Sprintf("Thank you for your part payment. Rs %s remains for the %s EMI.", amt, due)
	default:
		return contact{}, false
	}
	// Overdue: at most one per loan per day. Before the due date: once per rule day.
	period := e.at(l.ID).In(compliance.IST).Format(time.DateOnly)
	if l.State == domain.PreDue {
		r, days, ok := e.reminder(l)
		if !ok {
			return contact{}, false
		}
		c.kind = domain.Service
		c.why = r.Name + ": " + describe(days)
		period = fmt.Sprintf("%s|%dd", l.DueDate.In(compliance.IST).Format(time.DateOnly), days)
	}
	c.key = fmt.Sprintf("%s|%s|%s", l.ID, t, period)
	return c, true
}

// offer invites good payers to check eligibility. It never promises a loan.
func (e *Engine) offer(l domain.Loan, a domain.Account) {
	if l.Offered || l.Disputed || l.LatePayments > 0 || l.OnTime < topUpAfter || !a.MarketingConsent {
		return
	}
	var key, text string
	switch l.State {
	case domain.Live:
		key, text = "topup|"+l.ID, "You can check your eligibility for a top-up loan. Terms apply."
	case domain.Closed:
		key, text = "newloan|"+l.ID, "Your loan is closed. You can check your eligibility for a new one. Terms apply."
	default:
		return
	}
	e.queue(l, a, domain.Marketing, "offer", key, text, "")
}

// Advance moves the demo clock and runs a cycle.
func (e *Engine) Advance(d time.Duration) error {
	if !e.demo {
		return fmt.Errorf("%w: the clock can only be moved in demo mode", ErrInvalid)
	}
	e.mu.Lock()
	err := e.tx(func() error { e.d.Now = e.d.Now.Add(d); return nil })
	e.mu.Unlock()
	if err != nil {
		return err
	}
	return e.Run()
}

// SetClock moves the demo clock without running a cycle, for simulations.
func (e *Engine) SetClock(t time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.demo {
		return fmt.Errorf("%w: the clock can only be set in demo mode", ErrInvalid)
	}
	e.d.Now = t
	return nil
}
