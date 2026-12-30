package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"continuum/internal/channel"
	"continuum/internal/compliance"
	"continuum/internal/domain"
)

var start = time.Date(2027, 1, 1, 10, 0, 0, 0, compliance.IST)

func data() Data {
	return Data{
		Now:      start,
		Accounts: []domain.Account{{ID: "A1", MarketingConsent: true}},
		Loans: []domain.Loan{{ID: "L1", AccountID: "A1", State: domain.Live, EMIPaise: 100000,
			DueDate: start.Add(48 * time.Hour), RemainingEMIs: 3, OnTime: 2}},
	}
}

func setup() *Engine { return New(data(), &channel.Mock{}, "", Options{Demo: true}) }

func ev(id string, t domain.EventType) domain.Event {
	return domain.Event{ID: id, Type: t, LoanID: "L1"}
}

func count(e *Engine, status string) (n int) {
	for _, m := range e.d.Messages {
		if m.Status == status {
			n++
		}
	}
	return
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPaymentValidation(t *testing.T) {
	e := setup()
	for _, bad := range []domain.Event{
		{ID: "a", Type: domain.EventPartial, LoanID: "L1", AmountPaise: -1},
		{ID: "b", Type: domain.EventPartial, LoanID: "L1", AmountPaise: 100001},
		{ID: "c", Type: domain.EventPaid, LoanID: "L1", AmountPaise: 5},
		{ID: "d", Type: domain.EventDisputeRaised, LoanID: "L1", AmountPaise: 5},
		{ID: "e", Type: "nope", LoanID: "L1"},
	} {
		if _, err := e.Handle(bad, "test"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v", bad.ID, err)
		}
	}
}

func TestIdempotencySurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	e := New(data(), &channel.Mock{}, path, Options{Demo: true})
	_, err := e.Handle(ev("p1", domain.EventPaid), "test")
	ok(t, err)
	again, err := Load("unused", path, &channel.Mock{}, Options{Demo: true})
	ok(t, err)
	if _, err := again.Handle(ev("p1", domain.EventPaid), "test"); !errors.Is(err, ErrDuplicate) {
		t.Fatal("expected duplicate, got", err)
	}
	if _, err := again.Handle(ev("p1", domain.EventMissed), "test"); !errors.Is(err, ErrConflict) {
		t.Fatal("expected conflict, got", err)
	}
	if again.d.Loans[0].CollectedPaise != 100000 {
		t.Fatal("payment counted wrongly")
	}
}

func TestFailedSaveChangesNothingAndSendsNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	ok(t, os.Mkdir(dir, 0o700))
	e := New(data(), &channel.Mock{}, filepath.Join(dir, "state.json"), Options{Demo: true})
	ok(t, os.Remove(dir))
	if _, err := e.Handle(ev("p1", domain.EventPaid), "test"); !errors.Is(err, ErrPersist) {
		t.Fatal("expected persist error, got", err)
	}
	if e.d.Loans[0].State != domain.Live || len(e.d.Messages) != 0 || len(e.d.Events) != 0 {
		t.Fatal("data changed after a failed save")
	}
}

type down struct{ calls int }

func (d *down) Send(_, _, _ string) error { d.calls++; return errors.New("down") }

func TestRetriesBackOffThenFail(t *testing.T) {
	s := &down{}
	e := New(data(), s, "", Options{Demo: true})
	ok(t, e.Run())
	ok(t, e.Run()) // too early to retry
	if s.calls != 1 {
		t.Fatal("calls:", s.calls)
	}
	ok(t, e.Advance(2*time.Minute))
	ok(t, e.Advance(6*time.Minute))
	ok(t, e.Advance(time.Hour))
	if s.calls != 3 || count(e, domain.Failed) != 1 {
		t.Fatal("calls:", s.calls)
	}
}

func TestPaymentAndDisputeCancelPending(t *testing.T) {
	for _, k := range []domain.EventType{domain.EventPaid, domain.EventDisputeRaised} {
		e := New(data(), &down{}, "", Options{Demo: true})
		ok(t, e.Run()) // send fails, so the reminder stays pending
		_, err := e.Handle(ev("x", k), "test")
		ok(t, err)
		if e.d.Messages[0].Status != domain.Cancelled {
			t.Errorf("%s: reminder is %s", k, e.d.Messages[0].Status)
		}
	}
}

func TestJourneyAndDecisions(t *testing.T) {
	e := setup()
	ok(t, e.Run())
	ok(t, e.Run())
	if count(e, domain.Sent) != 1 {
		t.Fatal("expected one reminder")
	}
	ok(t, e.Advance(96*time.Hour))
	if e.d.Loans[0].State != domain.EarlyDPD {
		t.Fatal(e.d.Loans[0].State)
	}
	p := ev("ptp", domain.EventPTPCreated)
	p.PromiseFor = e.d.Now.Add(48 * time.Hour)
	_, err := e.Handle(p, "test")
	ok(t, err)
	ok(t, e.Advance(96*time.Hour))
	if e.d.Loans[0].BrokenPTPs != 1 {
		t.Fatal("promise not marked broken")
	}
	_, err = e.Handle(ev("pay", domain.EventPaid), "test")
	ok(t, err)
	if d := e.d.Decisions[len(e.d.Decisions)-1]; d.Outcome != domain.Sent || len(d.Rules) == 0 {
		t.Fatalf("decision not explained: %+v", d)
	}
}
