// Package journey is the state machine: the one place that decides where a loan is.
package journey

import (
	"errors"
	"fmt"

	"continuum/internal/domain"
)

var (
	ErrInvalidTransition = errors.New("event not allowed in this state")
	ErrBadAmount         = errors.New("partial_payment needs a positive amount_paise")
)

var transitions = map[domain.State]map[domain.EventType]domain.State{
	domain.Disbursed: {domain.EventActivated: domain.Live},
	domain.Live: {
		domain.EventPartial: domain.Live,
		domain.EventDueSoon: domain.PreDue,
		domain.EventPaid:    domain.Live,
		domain.EventMissed:  domain.EarlyDPD,
		domain.EventBounced: domain.EarlyDPD,
		domain.EventClosed:  domain.Closed,
	},
	domain.PreDue: {
		domain.EventPartial: domain.PreDue,
		domain.EventPaid:    domain.Live,
		domain.EventMissed:  domain.EarlyDPD,
		domain.EventBounced: domain.EarlyDPD,
	},
	domain.EarlyDPD: {
		domain.EventPartial:    domain.EarlyDPD,
		domain.EventPTPCreated: domain.PTPActive,
		domain.EventPaid:       domain.Cured,
		domain.EventMissed:     domain.EarlyDPD,
		domain.EventBounced:    domain.EarlyDPD,
	},
	domain.PTPActive: {
		domain.EventPartial:   domain.PTPActive,
		domain.EventPaid:      domain.Cured,
		domain.EventPTPBroken: domain.EarlyDPD,
	},
	domain.Cured: {
		domain.EventDueSoon: domain.PreDue,
		domain.EventMissed:  domain.EarlyDPD,
		domain.EventBounced: domain.EarlyDPD,
		domain.EventClosed:  domain.Closed,
	},
}

// Next returns the state after an event, or an error if the move is not allowed.
func Next(from domain.State, e domain.EventType) (domain.State, error) {
	to, ok := transitions[from][e]
	if !ok {
		return from, fmt.Errorf("%w: %s in %s", ErrInvalidTransition, e, from)
	}
	return to, nil
}

// Apply moves a loan forward. The loan is unchanged if an error is returned.
func Apply(l domain.Loan, e domain.Event) (domain.Loan, error) {
	// Holds are recorded without moving the loan.
	switch e.Type {
	case domain.EventOptOut:
		l.DoNotContact = true
		return l, nil
	case domain.EventDisputeRaised, domain.EventDisputeResolved:
		if l.State == domain.Closed {
			return l, fmt.Errorf("%w: %s in %s", ErrInvalidTransition, e.Type, l.State)
		}
		if raised := e.Type == domain.EventDisputeRaised; raised == l.Disputed {
			return l, fmt.Errorf("%w: a dispute is %s", ErrInvalidTransition, map[bool]string{true: "already open", false: "not open"}[raised])
		}
		l.Disputed = e.Type == domain.EventDisputeRaised
		return l, nil
	}

	if e.Type == domain.EventPartial {
		if e.AmountPaise <= 0 {
			return l, ErrBadAmount
		}
		// A "partial" that covers the balance is a full payment.
		if e.AmountPaise >= l.EMIPaise-l.PaidPaise {
			e.Type = domain.EventPaid
		}
	}
	to, err := Next(l.State, e.Type)
	if err != nil {
		return l, err
	}
	l.State = to
	switch e.Type {
	case domain.EventPartial:
		l.PaidPaise += e.AmountPaise
		l.Reason = domain.Partial
	case domain.EventMissed:
		// Part payment already made still matters after the due date.
		if l.PaidPaise == 0 {
			l.Reason = domain.Missed
		}
	case domain.EventBounced:
		l.Reason = domain.Bounced
	case domain.EventPaid:
		l.PaidPaise, l.Reason = 0, ""
	}
	return l, nil
}

// Treatment is what the system should do next for a loan.
type Treatment string

const (
	NoAction        Treatment = "none"
	NoContact       Treatment = "no_contact"
	HumanReview     Treatment = "human_review"
	DueReminder     Treatment = "due_reminder"
	MissedReminder  Treatment = "missed_reminder"
	BounceNotice    Treatment = "bounce_notice"
	BalanceReminder Treatment = "balance_reminder"
	AwaitPromise    Treatment = "await_promise"
)

// Decide checks holds first, so they override every reminder.
func Decide(l domain.Loan) Treatment {
	switch {
	case l.State == domain.Closed:
		return NoAction
	case l.DoNotContact:
		return NoContact
	case l.Disputed:
		return HumanReview
	}
	switch l.State {
	case domain.PreDue:
		if l.Reason == domain.Partial {
			return BalanceReminder
		}
		return DueReminder
	case domain.PTPActive:
		return AwaitPromise
	case domain.EarlyDPD:
		switch l.Reason {
		case domain.Bounced:
			return BounceNotice
		case domain.Partial:
			return BalanceReminder
		}
		return MissedReminder
	}
	return NoAction
}
