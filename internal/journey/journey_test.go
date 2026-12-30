package journey

import (
	"testing"

	"continuum/internal/domain"
)

func TestPaths(t *testing.T) {
	cases := []struct {
		name   string
		events []domain.EventType
		want   domain.State
	}{
		{"pays on time", []domain.EventType{domain.EventDueSoon, domain.EventPaid}, domain.Live},
		{"promise kept", []domain.EventType{domain.EventDueSoon, domain.EventMissed, domain.EventPTPCreated, domain.EventPaid}, domain.Cured},
		{"promise broken", []domain.EventType{domain.EventMissed, domain.EventPTPCreated, domain.EventPTPBroken}, domain.EarlyDPD},
	}
	for _, c := range cases {
		s := domain.Live
		for _, e := range c.events {
			var err error
			if s, err = Next(s, e); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		if s != c.want {
			t.Errorf("%s: got %s, want %s", c.name, s, c.want)
		}
	}
}

func TestClosedIsFinal(t *testing.T) {
	if _, err := Next(domain.Closed, domain.EventDueSoon); err == nil {
		t.Fatal("closed loan accepted an event")
	}
}

func TestTreatments(t *testing.T) {
	ev := func(k domain.EventType) domain.Event { return domain.Event{Type: k} }
	part := domain.Event{Type: domain.EventPartial, AmountPaise: 400}
	cases := []struct {
		name   string
		events []domain.Event
		want   Treatment
	}{
		{"normal miss", []domain.Event{ev(domain.EventMissed)}, MissedReminder},
		{"bounce", []domain.Event{ev(domain.EventBounced)}, BounceNotice},
		{"partial", []domain.Event{ev(domain.EventDueSoon), part}, BalanceReminder},
		{"early partial is remembered", []domain.Event{part, ev(domain.EventDueSoon)}, BalanceReminder},
		{"partial then missed", []domain.Event{ev(domain.EventDueSoon), part, ev(domain.EventMissed)}, BalanceReminder},
		{"dispute", []domain.Event{ev(domain.EventMissed), ev(domain.EventDisputeRaised)}, HumanReview},
		{"dispute resolved", []domain.Event{ev(domain.EventMissed), ev(domain.EventDisputeRaised), ev(domain.EventDisputeResolved)}, MissedReminder},
		{"opt out beats dispute", []domain.Event{ev(domain.EventDisputeRaised), ev(domain.EventOptOut)}, NoContact},
		{"partials cover EMI", []domain.Event{ev(domain.EventMissed), part, part, part}, NoAction},
	}
	for _, c := range cases {
		l := domain.Loan{State: domain.Live, EMIPaise: 1000}
		for _, e := range c.events {
			var err error
			if l, err = Apply(l, e); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		if got := Decide(l); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
