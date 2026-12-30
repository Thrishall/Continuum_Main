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
	ErrDuplicate   = errors.New("duplicate event")
	ErrConflict    = errors.New("event id already used with different content")
	ErrInvalid     = errors.New("invalid event")
	ErrPersist     = errors.New("could not save; nothing was changed")
)

const (
	dueSoon     = 3 * 24 * time.Hour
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
	return &Engine{d: d, sender: s, path: path, demo: o.Demo}
}

func (e *Engine) now() time.Time {
	if e.demo {
		return e.d.Now
	}
	return time.Now()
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
	for i := range e.d.Loans {
		if e.d.Loans[i].ID != id {
			continue
		}
		for _, a := range e.d.Accounts {
			if a.ID == e.d.Loans[i].AccountID {
				return i, a, true
			}
		}
	}
	return 0, domain.Account{}, false
}

func (e *Engine) log(loan, actor, format string, args ...any) {
	e.d.Audit = append(e.d.Audit, domain.Audit{At: e.now(), LoanID: loan, Actor: actor, What: fmt.Sprintf(format, args...)})
}

func (e *Engine) decide(loan, action, reason, outcome string, rules []domain.Rule) {
	e.d.Decisions = append(e.d.Decisions, domain.Decision{At: e.now(), LoanID: loan, Action: action, Reason: reason, Outcome: outcome, Rules: rules})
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
	e.dispatch()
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
	balance := l.EMIPaise - l.PaidPaise
	switch {
	case ev.Type == domain.EventPartial && (ev.AmountPaise <= 0 || ev.AmountPaise > balance):
		return bad(fmt.Sprintf("amount_paise must be between 1 and the balance %d", balance))
	case ev.Type == domain.EventPaid && ev.AmountPaise != 0 && ev.AmountPaise != balance:
		return bad(fmt.Sprintf("payment_received must equal the balance %d; use partial_payment otherwise", balance))
	case ev.Type != domain.EventPartial && ev.Type != domain.EventPaid && ev.AmountPaise != 0:
		return bad("amount_paise is only for payments")
	case ev.Type == domain.EventPTPCreated && (!ev.PromiseFor.After(e.now()) || ev.PromiseFor.After(e.now().Add(14*24*time.Hour))):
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
		e.queue(after, a, domain.Receipt, "receipt", "receipt|"+ev.ID, text)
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
func (e *Engine) queue(l domain.Loan, a domain.Account, kind domain.Kind, action, key, text string) {
	m := domain.Message{Key: key, LoanID: l.ID, AccountID: a.ID, Kind: kind, Action: action, Text: text, Status: domain.Pending, At: e.now()}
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
func (e *Engine) dispatch() {
	for i := range e.d.Messages {
		m := e.d.Messages[i]
		if m.Status != domain.Pending || m.NextAttempt.After(e.now()) {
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
	rules := compliance.Evaluate(m.Kind, a, l, e.d.Messages, e.now())
	reason := "allowed by all rules"
	if (m.Kind == domain.Collection || m.Action == string(journey.DueReminder)) && string(journey.Decide(l)) != m.Action {
		m.Status, m.Note, reason = domain.Cancelled, "no longer applies", "the loan changed after this was queued"
	} else if why := compliance.Blocked(rules); why != "" {
		changed := m.Note != why
		m.Status, m.Note, reason = domain.Blocked, why, "blocked by "+why
		m.At = e.now()
		e.d.Messages[i] = m
		if changed {
			e.decide(l.ID, m.Action, reason, m.Status, rules)
			e.log(l.ID, "system", "%s blocked: %s", m.Action, why)
		}
		return
	} else {
		m.Attempts++
		m.At = e.now()
		if err := e.sender.Send(m.Key, a.Phone, m.Text); err == nil {
			m.Status, m.Note = domain.Sent, fmt.Sprintf("attempt %d", m.Attempts)
		} else if m.Attempts >= maxAttempts {
			m.Status, m.Note, reason = domain.Failed, err.Error(), "retries used up"
		} else {
			m.Status, m.Note, reason = domain.Pending, err.Error(), "will retry"
			m.NextAttempt = e.now().Add(backoff[m.Attempts-1])
		}
	}
	e.d.Messages[i] = m
	e.decide(l.ID, m.Action, reason, m.Status, rules)
	e.log(l.ID, "system", "%s %s (%s)", m.Action, m.Status, m.Note)
}

func rupees(p int64) string { return fmt.Sprintf("%d.%02d", p/100, p%100) }

// Run is one scheduler cycle: move time-based states, queue contacts, send.
func (e *Engine) Run() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	err := e.tx(func() error {
		now := e.now()
		for i := range e.d.Loans {
			l := e.d.Loans[i]
			var t domain.EventType
			switch {
			case (l.State == domain.Live || l.State == domain.Cured) && l.DueDate.Sub(now) <= dueSoon:
				t = domain.EventDueSoon
			case e.demo && l.State == domain.PreDue && now.After(l.DueDate.Add(24*time.Hour)):
				t = domain.EventMissed // a real system gets this from the loan system
			case l.State == domain.PTPActive && now.After(l.PromiseFor.Add(24*time.Hour)):
				t = domain.EventPTPBroken
			}
			if t != "" {
				if _, err := e.apply(domain.Event{Type: t, LoanID: l.ID, At: now}, "scheduler"); err != nil {
					return err
				}
			}
			k, a, ok := e.find(l.ID)
			if ok {
				e.contact(e.d.Loans[k], a)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	e.dispatch()
	return nil
}

func (e *Engine) contact(l domain.Loan, a domain.Account) {
	amt := rupees(l.EMIPaise - l.PaidPaise)
	due := l.DueDate.In(compliance.IST).Format("2 Jan 2006")
	t := journey.Decide(l)
	kind, text := domain.Collection, ""
	switch t {
	case journey.DueReminder:
		kind, text = domain.Service, fmt.Sprintf("Your EMI of Rs %s is due on %s.", amt, due)
	case journey.MissedReminder:
		text = fmt.Sprintf("Your EMI of Rs %s due on %s is unpaid. Pay, or tell us when you can.", amt, due)
	case journey.BounceNotice:
		text = fmt.Sprintf("Your auto-debit of Rs %s did not go through. Please check your account or pay another way.", amt)
	case journey.BalanceReminder:
		text = fmt.Sprintf("Thank you for your part payment. Rs %s remains for the %s EMI.", amt, due)
		if l.State == domain.PreDue {
			kind = domain.Service
		}
	}
	if text == "" {
		e.offer(l, a)
		return
	}
	// Overdue messages: at most one per loan per day. Pre-due: once per EMI.
	period := e.now().In(compliance.IST).Format(time.DateOnly)
	if kind == domain.Service {
		period = l.DueDate.Format(time.DateOnly)
	}
	e.queue(l, a, kind, string(t), fmt.Sprintf("%s|%s|%s", l.ID, t, period), text)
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
	e.queue(l, a, domain.Marketing, "offer", key, text)
	if k, _, ok := e.find(l.ID); ok {
		e.d.Loans[k].Offered = true
	}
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

// Statements queues this year's statement notice once per loan.
func (e *Engine) Statements() (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	err := e.tx(func() error {
		for _, l := range e.d.Loans {
			if _, a, ok := e.find(l.ID); ok {
				before := len(e.d.Messages)
				e.queue(l, a, domain.Service, "statement", fmt.Sprintf("statement|%s|%d", l.ID, e.now().Year()), "Your loan statement is ready.")
				n += len(e.d.Messages) - before
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	e.dispatch()
	return n, nil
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
