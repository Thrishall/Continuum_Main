package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"continuum/internal/channel"
	"continuum/internal/compliance"
	"continuum/internal/domain"
)

// two loans due in the given number of days, on accounts without marketing consent.
func dueIn(days int) *Engine {
	d := Data{Now: start, Accounts: []domain.Account{{ID: "A1"}, {ID: "A2"}}}
	for i, a := range []string{"A1", "A2"} {
		d.Loans = append(d.Loans, domain.Loan{ID: fmt.Sprint("L", i+1), AccountID: a, State: domain.Live, EMIPaise: 100000,
			DueDate: time.Date(2027, 1, 1+days, 0, 0, 0, 0, compliance.IST), RemainingEMIs: 3})
	}
	return New(d, &channel.Mock{}, "", Options{Demo: true})
}

// sentDays lists the days left at each reminder sent to a loan.
func sentDays(e *Engine, loan string) (out []int) {
	for _, m := range e.d.Messages {
		if m.LoanID == loan && m.Action == "due_reminder" && m.Status == domain.Sent {
			out = append(out, daysLeft(time.Date(2027, 1, 13, 0, 0, 0, 0, compliance.IST), m.At))
		}
	}
	return
}

func TestDefaultRuleRemindsFiveDaysBefore(t *testing.T) {
	e := dueIn(12)
	for range 12 {
		ok(t, e.Run())
		ok(t, e.Run()) // a second run on the same day sends nothing more
		ok(t, e.Advance(24*time.Hour))
	}
	if got := fmt.Sprint(sentDays(e, "L1")); got != "[5]" {
		t.Fatal("reminded at days left:", got)
	}
}

func TestLoanRuleReplacesDefault(t *testing.T) {
	e := dueIn(12)
	r, err := e.SaveRule("", domain.ReminderRule{Name: " VIP ", DaysBefore: []int{1, 7, 3, 7}, LoanIDs: []string{"L1"}, Enabled: true}, "admin")
	ok(t, err)
	if fmt.Sprint(r.DaysBefore) != "[7 3 1]" || r.Name != "VIP" {
		t.Fatalf("rule not normalised: %+v", r)
	}
	for range 13 {
		ok(t, e.Advance(24*time.Hour))
	}
	if a, b := fmt.Sprint(sentDays(e, "L1")), fmt.Sprint(sentDays(e, "L2")); a != "[7 3 1]" || b != "[5]" {
		t.Fatal("L1", a, "L2", b)
	}
}

func TestRuleOffDeletedAndMissedDay(t *testing.T) {
	e := dueIn(12)
	def := e.d.Rules[0]
	def.Enabled = false
	_, err := e.SaveRule(DefaultRule, def, "admin")
	ok(t, err)
	ok(t, e.Advance(8*24*time.Hour)) // 4 days left, no rule
	if len(e.d.Messages) != 0 {
		t.Fatal("reminded with every rule off")
	}
	def.Enabled = true
	_, err = e.SaveRule(DefaultRule, def, "admin")
	ok(t, err)
	ok(t, e.Run()) // the 5-day reminder is caught up on once
	ok(t, e.Run())
	if got := fmt.Sprint(sentDays(e, "L1")); got != "[4]" {
		t.Fatal(got)
	}
	if err := e.DeleteRule(DefaultRule, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatal("default rule deleted:", err)
	}
	if err := e.DeleteRule("nope", "admin"); !errors.Is(err, ErrUnknownRule) {
		t.Fatal(err)
	}
}

func TestPendingReminderStopsWhenRuleIsTurnedOff(t *testing.T) {
	e := dueIn(5)
	e.sender = &down{}
	ok(t, e.Run())
	def := e.d.Rules[0]
	def.Enabled = false
	_, err := e.SaveRule(DefaultRule, def, "admin")
	ok(t, err)
	e.sender = &channel.Mock{}
	ok(t, e.Advance(time.Hour))
	if count(e, domain.Cancelled) != 2 || count(e, domain.Sent) != 0 {
		t.Fatalf("%+v", e.d.Messages)
	}
}

func TestBadRules(t *testing.T) {
	e := dueIn(12)
	for name, r := range map[string]domain.ReminderRule{
		"no name":   {DaysBefore: []int{5}},
		"long name": {Name: strings.Repeat("x", 61), DaysBefore: []int{5}},
		"no days":   {Name: "a"},
		"too far":   {Name: "a", DaysBefore: []int{16}},
		"negative":  {Name: "a", DaysBefore: []int{-1}},
		"too many":  {Name: "a", DaysBefore: []int{1, 2, 3, 4, 5, 6}},
	} {
		if _, err := e.SaveRule("", r, "admin"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.SaveRule("", domain.ReminderRule{Name: "a", DaysBefore: []int{1}, LoanIDs: []string{"X"}}, "admin"); !errors.Is(err, ErrUnknownLoan) {
		t.Error(err)
	}
	if _, err := e.SaveRule(DefaultRule, domain.ReminderRule{Name: "a", DaysBefore: []int{1}, LoanIDs: []string{"L1"}}, "admin"); !errors.Is(err, ErrInvalid) {
		t.Error("default rule was narrowed:", err)
	}
}

func TestRulesSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	e := New(data(), &channel.Mock{}, path, Options{Demo: true})
	_, err := e.SaveRule("", domain.ReminderRule{Name: "VIP", DaysBefore: []int{2}, LoanIDs: []string{"L1"}, Enabled: true}, "admin")
	ok(t, err)
	again, err := Load("unused", path, &channel.Mock{}, Options{Demo: true})
	ok(t, err)
	if len(again.d.Rules) != 2 || again.rulesFor("L1")[0].Name != "VIP" {
		t.Fatalf("%+v", again.d.Rules)
	}
}

func TestActOnSelectedLoans(t *testing.T) {
	e := dueIn(5)
	res, err := e.Act(ActRun, []string{"L1"}, "operator")
	ok(t, err)
	if len(res) != 1 || res[0].Outcome != domain.Sent || len(sentDays(e, "L2")) != 0 {
		t.Fatalf("%+v", res)
	}
	res, err = e.Act(ActNextDay, []string{"L1"}, "admin")
	ok(t, err)
	if e.at("L1").Sub(e.at("L2")) != 24*time.Hour || res[0].Outcome != "nothing_due" {
		t.Fatalf("%v %v %+v", e.at("L1"), e.at("L2"), res)
	}
	res, err = e.Act(ActStatement, []string{"L1", "L2"}, "admin")
	ok(t, err)
	if res[0].Outcome != domain.Sent || res[1].Outcome != domain.Sent {
		t.Fatalf("%+v", res)
	}
	res, err = e.Act(ActStatement, []string{"L1"}, "admin")
	ok(t, err)
	if res[0].Outcome != "already_sent" {
		t.Fatalf("%+v", res)
	}
	if _, err := e.Act(ActRun, []string{"L1", "X"}, "admin"); !errors.Is(err, ErrUnknownLoan) {
		t.Fatal(err)
	}
	if _, err := e.Act("nope", nil, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestEventsMustFitTheDueDate(t *testing.T) {
	e := dueIn(12)
	for _, k := range []domain.EventType{domain.EventMissed, domain.EventBounced, domain.EventPaid} {
		if _, err := e.Handle(ev(string(k), k), "test"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s accepted 12 days early: %v", k, err)
		}
	}
	ok(t, e.Advance(6*24*time.Hour))
	_, err := e.Handle(ev("p1", domain.EventPaid), "test")
	ok(t, err)
	if _, err := e.Handle(ev("p2", domain.EventPaid), "test"); !errors.Is(err, ErrInvalid) {
		t.Error("second payment paid the next EMI:", err)
	}
}

func TestDisputePausesPromise(t *testing.T) {
	d := data()
	d.Loans[0].State, d.Loans[0].DueDate = domain.EarlyDPD, start.Add(-72*time.Hour)
	e := New(d, &channel.Mock{}, "", Options{Demo: true})
	p := ev("ptp", domain.EventPTPCreated)
	p.PromiseFor = start.Add(48 * time.Hour)
	_, err := e.Handle(p, "test")
	ok(t, err)
	_, err = e.Handle(ev("d1", domain.EventDisputeRaised), "test")
	ok(t, err)
	ok(t, e.Advance(5*24*time.Hour))
	if l := e.d.Loans[0]; l.State != domain.PTPActive || l.BrokenPTPs != 0 {
		t.Fatalf("promise broke during a dispute: %+v", l)
	}
	if _, err := e.Handle(ev("b", domain.EventPTPBroken), "test"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	_, err = e.Handle(ev("d2", domain.EventDisputeResolved), "test")
	ok(t, err)
	if got := e.d.Loans[0].PromiseFor.Sub(e.d.Now); got != 48*time.Hour {
		t.Fatal("time left on the promise:", got)
	}
	if _, err := e.Handle(ev("d3", domain.EventDisputeResolved), "test"); err == nil {
		t.Fatal("resolved a dispute that is not open")
	}
}

func TestBlockedCountDropsOldReminders(t *testing.T) {
	d := data()
	d.Accounts[0].MarketingConsent = false
	d.Loans[0].State, d.Loans[0].DueDate = domain.EarlyDPD, start.Add(-72*time.Hour)
	e := New(d, &channel.Mock{}, "", Options{Demo: true})
	for range 6 {
		ok(t, e.Run())
		ok(t, e.Advance(24*time.Hour))
	}
	if n := count(e, domain.Blocked); n != 1 {
		t.Fatal("blocked:", n)
	}
}

func TestBlockedOfferIsNotMarkedAsMade(t *testing.T) {
	d := data()
	d.Accounts[0].ContactOptOut, d.Loans[0].OnTime, d.Loans[0].DueDate = true, 8, start.Add(480*time.Hour)
	e := New(d, &channel.Mock{}, "", Options{Demo: true})
	ok(t, e.Run())
	if count(e, domain.Blocked) != 1 || e.d.Loans[0].Offered {
		t.Fatalf("%+v", e.d.Loans[0])
	}
}

func TestStatementDoesNotDisplaceReminder(t *testing.T) {
	d := data()
	d.Accounts[0].MarketingConsent = false
	d.Loans[0].State, d.Loans[0].DueDate = domain.EarlyDPD, start.Add(-72*time.Hour)
	e := New(d, &channel.Mock{}, "", Options{Demo: true})
	ok(t, e.Run())
	_, err := e.Act(ActStatement, []string{"L1"}, "admin") // blocked: one message a day
	ok(t, err)
	ok(t, e.Advance(24*time.Hour))
	last := e.d.Messages[len(e.d.Messages)-1]
	if last.Action != "missed_reminder" || last.Status != domain.Sent {
		t.Fatalf("%+v", e.d.Messages)
	}
}

// Random events, clocks and rules must never break the contact limits.
func TestRandomRunsKeepLimits(t *testing.T) {
	raw, err := os.ReadFile("../../data/mock.json")
	ok(t, err)
	types := []domain.EventType{domain.EventDueSoon, domain.EventMissed, domain.EventBounced, domain.EventPartial, domain.EventPaid, domain.EventPTPCreated,
		domain.EventPTPBroken, domain.EventDisputeRaised, domain.EventDisputeResolved, domain.EventOptOut, domain.EventClosed}
	for seed := range 60 {
		r := rand.New(rand.NewPCG(uint64(seed), 7))
		var d Data
		ok(t, json.Unmarshal(raw, &d))
		d.Loans = d.Loans[:12]
		e := New(d, &channel.Mock{FailEvery: 5}, "", Options{Demo: true})
		for step := range 120 {
			l := e.d.Loans[r.IntN(12)]
			switch r.IntN(12) {
			case 0, 1:
				ok(t, e.Advance(time.Duration(1+r.IntN(30))*time.Hour))
			case 2:
				_, err := e.Act([]string{ActRun, ActNextDay, ActStatement}[r.IntN(3)], []string{l.ID}, "test")
				ok(t, err)
			case 3:
				_, err := e.Act(ActStatement, nil, "test")
				ok(t, err)
			case 4:
				_, err := e.SaveRule("", domain.ReminderRule{Name: "r", DaysBefore: []int{r.IntN(16), r.IntN(16)}, LoanIDs: []string{l.ID}[:r.IntN(2)], Enabled: r.IntN(4) > 0}, "test")
				if err != nil && len(e.d.Rules) < maxRules {
					t.Fatal(err)
				}
			default:
				ev := domain.Event{ID: fmt.Sprint(step), LoanID: l.ID, Type: types[r.IntN(len(types))]}
				if ev.Type == domain.EventPartial {
					ev.AmountPaise = 1 + r.Int64N(l.EMIPaise)
				}
				if ev.Type == domain.EventPTPCreated {
					ev.PromiseFor = e.at(l.ID).Add(48 * time.Hour)
				}
				_, _ = e.Handle(ev, "test") // refusals are expected
			}
		}
		sent := map[string][]time.Time{}
		for _, m := range e.d.Messages {
			if m.Status != domain.Sent || m.Kind == domain.Receipt {
				continue
			}
			sent[m.AccountID] = append(sent[m.AccountID], m.At)
			if h := m.At.In(compliance.IST).Hour(); h < compliance.StartHour || h >= compliance.EndHour {
				t.Fatalf("seed %d: sent at hour %d", seed, h)
			}
		}
		for a, ts := range sent {
			sort.Slice(ts, func(i, j int) bool { return ts[i].Before(ts[j]) })
			for i := range ts {
				if i > 0 && ts[i].Sub(ts[i-1]) < 24*time.Hour || i >= 3 && ts[i].Sub(ts[i-3]) < 7*24*time.Hour {
					t.Fatalf("seed %d: limit broken for %s: %v", seed, a, ts)
				}
			}
		}
		for _, l := range e.d.Loans {
			if l.PaidPaise < 0 || l.PaidPaise >= l.EMIPaise || l.RemainingEMIs < 0 {
				t.Fatalf("seed %d: %+v", seed, l)
			}
		}
	}
}
