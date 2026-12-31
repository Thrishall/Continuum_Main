// Package domain holds the core types. Money is in paise to avoid float errors.
package domain

import "time"

type Account struct {
	ID               string `json:"id"`
	BorrowerName     string `json:"borrower_name"`
	Phone            string `json:"phone"`
	ContactOptOut    bool   `json:"contact_opt_out"`
	MarketingConsent bool   `json:"marketing_consent"` // separate from service messages
}

// State is where a loan sits in its journey.
type State string

const (
	Disbursed State = "disbursed"
	Live      State = "live"
	PreDue    State = "pre_due"
	EarlyDPD  State = "early_dpd"
	PTPActive State = "ptp_active"
	Cured     State = "cured"
	Closed    State = "closed"
)

// Reason separates cases that must not get the same reminder.
type Reason string

const (
	Missed  Reason = "missed"
	Bounced Reason = "debit_bounced"
	Partial Reason = "partial_payment"
)

type Loan struct {
	ID            string    `json:"id"`
	AccountID     string    `json:"account_id"`
	EMIPaise      int64     `json:"emi_paise"`
	DueDate       time.Time `json:"due_date"`
	State         State     `json:"state"`
	Reason        Reason    `json:"reason,omitempty"`
	PaidPaise     int64     `json:"paid_paise,omitempty"`
	Disputed      bool      `json:"disputed,omitempty"`
	DoNotContact  bool      `json:"do_not_contact,omitempty"`
	RemainingEMIs int       `json:"remaining_emis"`
	OnTime        int       `json:"on_time_payments"`
	LatePayments  int       `json:"late_payments"`
	PromiseFor    time.Time `json:"promise_for,omitzero"`
	BrokenPTPs    int       `json:"broken_promises,omitempty"`
	Offered       bool      `json:"offered,omitempty"`
	DisputedAt    time.Time `json:"disputed_at,omitzero"`
	// DaysAhead moves this loan's demo date ahead of the shared demo clock.
	DaysAhead int `json:"days_ahead,omitempty"`
	// CollectedPaise is everything received on this loan in the system.
	CollectedPaise int64 `json:"collected_paise,omitempty"`
}

type EventType string

const (
	EventDueSoon         EventType = "emi_due_soon"
	EventMissed          EventType = "emi_missed"
	EventBounced         EventType = "debit_bounced"
	EventPartial         EventType = "partial_payment"
	EventPaid            EventType = "payment_received" // the full amount due
	EventActivated       EventType = "loan_activated"
	EventPTPCreated      EventType = "ptp_created"
	EventPTPBroken       EventType = "ptp_broken"
	EventDisputeRaised   EventType = "dispute_raised"
	EventDisputeResolved EventType = "dispute_resolved"
	EventOptOut          EventType = "contact_opt_out"
	EventClosed          EventType = "loan_closed"
)

type Event struct {
	ID          string    `json:"id"`
	Type        EventType `json:"type"`
	LoanID      string    `json:"loan_id"`
	At          time.Time `json:"at"`
	AmountPaise int64     `json:"amount_paise,omitempty"` // partial_payment only
	PromiseFor  time.Time `json:"promise_for,omitzero"`   // ptp_created only
}

// Kind decides which compliance rules apply to a message.
type Kind string

const (
	Service    Kind = "service"    // due reminders and statements
	Receipt    Kind = "receipt"    // payment confirmations
	Collection Kind = "collection" // overdue follow-up
	Marketing  Kind = "marketing"  // top-up and new-loan offers
)

// Message statuses.
const (
	Pending   = "pending" // queued, or waiting to retry
	Sent      = "sent"
	Blocked   = "blocked"
	Failed    = "failed" // retries used up
	Cancelled = "cancelled"
)

// Message is an outbox entry. Key doubles as the idempotency key for the channel.
type Message struct {
	Key         string    `json:"key"`
	LoanID      string    `json:"loan_id"`
	AccountID   string    `json:"account_id"`
	Kind        Kind      `json:"kind"`
	Action      string    `json:"action"`
	Text        string    `json:"text"`
	Status      string    `json:"status"`
	Note        string    `json:"note,omitempty"`
	Attempts    int       `json:"attempts"`
	NextAttempt time.Time `json:"next_attempt,omitzero"`
	At          time.Time `json:"at"`
	Why         string    `json:"why,omitempty"` // the reminder rule that queued it
}

// ReminderRule says how many days before the due date to remind a borrower.
// A rule with loan IDs replaces the all-loans rules for those loans.
type ReminderRule struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	DaysBefore []int     `json:"days_before"` // largest first; 0 is the due date
	LoanIDs    []string  `json:"loan_ids"`    // empty means every loan
	Enabled    bool      `json:"enabled"`
	CreatedBy  string    `json:"created_by"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Rule is one check and its result.
type Rule struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

// Decision explains why something was or was not done.
type Decision struct {
	At      time.Time `json:"at"`
	LoanID  string    `json:"loan_id"`
	Action  string    `json:"action"`
	Reason  string    `json:"reason"`
	Rules   []Rule    `json:"rules"`
	Outcome string    `json:"outcome"`
}

type Audit struct {
	At     time.Time `json:"at"`
	LoanID string    `json:"loan_id"`
	Actor  string    `json:"actor"`
	What   string    `json:"what"`
}
