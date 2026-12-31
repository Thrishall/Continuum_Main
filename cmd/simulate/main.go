// Command simulate replays the same borrower behaviour through a basic batch
// workflow and through the Continuum engine, and reports what each one sent.
package main

import (
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"sort"
	"time"

	"continuum/internal/channel"
	"continuum/internal/compliance"
	"continuum/internal/domain"
	"continuum/internal/engine"
)

const days = 30

var day0 = time.Date(2027, 1, 1, 0, 0, 0, 0, compliance.IST)

type borrower struct {
	loan    domain.Loan
	account domain.Account
	events  []domain.Event // sorted by time
}

// world builds synthetic borrowers. The shares below are assumptions, not data.
func world(n int, seed uint64) []borrower {
	r := rand.New(rand.NewPCG(seed, 1))
	var out []borrower
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("%04d", i)
		due := day0.AddDate(0, 0, 4+r.IntN(12))
		b := borrower{
			account: domain.Account{ID: "A" + id, ContactOptOut: r.Float64() < 0.04},
			loan: domain.Loan{ID: "L" + id, AccountID: "A" + id, State: domain.Live, DueDate: due,
				EMIPaise: int64(20+r.IntN(100)) * 10000, RemainingEMIs: 12},
		}
		add := func(t domain.EventType, at time.Time, amount int64) {
			b.events = append(b.events, domain.Event{ID: fmt.Sprintf("%s-%d", id, len(b.events)), Type: t, LoanID: b.loan.ID, At: at, AmountPaise: amount})
		}
		at := func(d, from, span int) time.Time {
			return due.AddDate(0, 0, d).Add(time.Duration(from*60+r.IntN(span*60)) * time.Minute)
		}
		p := r.Float64()
		switch {
		case p < 0.60: // pays on the due date
			add(domain.EventPaid, at(0, 0, 18), 0)
		default:
			miss := domain.EventMissed
			if p < 0.70 {
				miss = domain.EventBounced
			}
			if p >= 0.70 && p < 0.78 {
				add(domain.EventPartial, at(0, 6, 12), b.loan.EMIPaise/2)
			}
			add(miss, due.AddDate(0, 0, 1).Add(time.Minute), 0)
			if r.Float64() < 0.10 {
				add(domain.EventDisputeRaised, at(1, 1, 8), 0)
			}
			if r.Float64() < 0.75 { // the rest do not pay within the window
				add(domain.EventPaid, at(2+r.IntN(8), 0, 24), 0)
			}
		}
		sort.SliceStable(b.events, func(i, j int) bool { return b.events[i].At.Before(b.events[j].At) })
		out = append(out, b)
	}
	return out
}

type send struct {
	account, loan, text string
	at                  time.Time
}

// basic builds an overdue list at midnight and sends the same text at 10:00.
// It honours opt-outs and contact hours, but not later payments or disputes.
func basic(w []borrower) []send {
	var out []send
	for _, b := range w {
		if b.account.ContactOptOut {
			continue
		}
		for d := 0; d < days; d++ {
			midnight := day0.AddDate(0, 0, d)
			if !midnight.After(b.loan.DueDate) {
				continue
			}
			paid := false
			for _, e := range b.events {
				paid = paid || (e.Type == domain.EventPaid && e.At.Before(midnight))
			}
			if !paid {
				out = append(out, send{b.account.ID, b.loan.ID, "full_emi", midnight.Add(10 * time.Hour)})
			}
		}
	}
	return out
}

// stronger is a tougher baseline: it also rechecks payment just before sending
// and sends at most three messages to a loan in any seven days.
func stronger(w []borrower) []send {
	paidAt := map[string]time.Time{}
	for _, b := range w {
		for _, e := range b.events {
			if e.Type == domain.EventPaid {
				paidAt[b.loan.ID] = e.At
			}
		}
	}
	sent := map[string][]time.Time{}
	var out []send
	for _, s := range basic(w) {
		if at, ok := paidAt[s.loan]; ok && !at.After(s.at) {
			continue
		}
		recent := 0
		for _, t := range sent[s.loan] {
			if s.at.Sub(t) < 7*24*time.Hour {
				recent++
			}
		}
		if recent < 3 {
			sent[s.loan] = append(sent[s.loan], s.at)
			out = append(out, s)
		}
	}
	return out
}

func continuum(w []borrower) ([]send, error) {
	d := engine.Data{Now: day0}
	var events []domain.Event
	for _, b := range w {
		d.Accounts, d.Loans = append(d.Accounts, b.account), append(d.Loans, b.loan)
		events = append(events, b.events...)
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
	e := engine.New(d, &channel.Mock{}, "", engine.Options{Demo: true})
	now, next := day0, 0
	to := func(t time.Time) error {
		err := e.SetClock(t)
		now = t
		return err
	}
	for day := 0; day < days; day++ {
		ten := day0.AddDate(0, 0, day).Add(10 * time.Hour)
		end := day0.AddDate(0, 0, day+1)
		for _, stop := range []time.Time{ten, end} {
			for next < len(events) && events[next].At.Before(stop) {
				ev := events[next]
				next++
				if ev.At.After(now) {
					if err := to(ev.At); err != nil {
						return nil, err
					}
				}
				if _, err := e.Handle(ev, "sim"); err != nil {
					return nil, fmt.Errorf("%s %s: %w", ev.ID, ev.Type, err)
				}
			}
			if stop == ten {
				if err := to(ten); err != nil {
					return nil, err
				}
				if err := e.Run(); err != nil {
					return nil, err
				}
			}
		}
	}
	var out []send
	for _, m := range e.Export().Messages {
		// Overdue follow-up only, so both workflows are compared like for like.
		if m.Status == domain.Sent && m.Kind == domain.Collection {
			out = append(out, send{m.AccountID, m.LoanID, m.Action, m.At})
		}
	}
	return out, nil
}

type result struct{ total, afterPaid, inDispute, optedOut, fullToPartial, outsideHours, maxWeek, reached, unpaidReached, unpaid int }

func measure(w []borrower, sends []send) result {
	byLoan := map[string][]send{}
	for _, s := range sends {
		byLoan[s.loan] = append(byLoan[s.loan], s)
	}
	var r result
	for _, b := range w {
		paid := false
		for _, e := range b.events {
			paid = paid || e.Type == domain.EventPaid
		}
		list := byLoan[b.loan.ID]
		if !paid {
			r.unpaid++
			if len(list) > 0 {
				r.unpaidReached++
			}
		}
		if len(list) > 0 {
			r.reached++
		}
		for i, s := range list {
			r.total++
			var settled, disputed, partial bool
			for _, e := range b.events {
				if e.At.After(s.at) {
					continue
				}
				settled = settled || e.Type == domain.EventPaid
				disputed = disputed || e.Type == domain.EventDisputeRaised
				partial = partial || e.Type == domain.EventPartial
			}
			if settled {
				r.afterPaid++
			}
			if disputed && !settled {
				r.inDispute++
			}
			if partial && !settled && s.text != "balance_reminder" {
				r.fullToPartial++
			}
			if b.account.ContactOptOut {
				r.optedOut++
			}
			if h := s.at.In(compliance.IST).Hour(); h < compliance.StartHour || h >= compliance.EndHour {
				r.outsideHours++
			}
			n := 0
			for _, x := range list[:i+1] {
				if s.at.Sub(x.at) < 7*24*time.Hour {
					n++
				}
			}
			r.maxWeek = max(r.maxWeek, n)
		}
	}
	return r
}

// compare runs all three workflows on one synthetic world.
func compare(n int, seed uint64) ([3]result, error) {
	w := world(n, seed)
	c, err := continuum(w)
	if err != nil {
		return [3]result{}, err
	}
	return [3]result{measure(w, basic(w)), measure(w, stronger(w)), measure(w, c)}, nil
}

var rows = []struct {
	name string
	get  func(result) int
}{
	{"Messages sent", func(r result) int { return r.total }},
	{"Sent after the borrower had paid", func(r result) int { return r.afterPaid }},
	{"Sent during an open dispute", func(r result) int { return r.inDispute }},
	{"Full-EMI wording to a part payer", func(r result) int { return r.fullToPartial }},
	{"Sent to opted-out borrowers", func(r result) int { return r.optedOut }},
	{"Sent outside 08:00-19:00", func(r result) int { return r.outsideHours }},
	{"Most messages to one loan in 7 days", func(r result) int { return r.maxWeek }},
	{"Overdue loans contacted", func(r result) int { return r.reached }},
	{"Never-paid loans contacted", func(r result) int { return r.unpaidReached }},
	{"Never-paid loans in total", func(r result) int { return r.unpaid }},
}

// report prints the average and range of each measure over several seeds.
func report(out io.Writer, n int, seed uint64, runs int) error {
	var all [][3]result
	for i := range runs {
		r, err := compare(n, seed+uint64(i))
		if err != nil {
			return err
		}
		all = append(all, r)
	}
	fmt.Fprintf(out, `# Simulation report

%d synthetic loans, %d days, %d runs (seeds %d to %d). Each cell is the average, with the lowest and highest run.
Regenerate: go run ./cmd/simulate -n %d -seed %d -runs %d

| Overdue follow-up measure | Basic batch | Stronger batch | Continuum |
|---|---|---|---|
`, n, days, runs, seed, seed+uint64(runs)-1, n, seed, runs)
	for _, row := range rows {
		fmt.Fprintf(out, "| %s |", row.name)
		for w := range 3 {
			sum, low, high := 0, row.get(all[0][w]), row.get(all[0][w])
			for _, r := range all {
				v := row.get(r[w])
				sum, low, high = sum+v, min(low, v), max(high, v)
			}
			fmt.Fprintf(out, " %.0f (%d-%d) |", float64(sum)/float64(len(all)), low, high)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprint(out, `
## How to read this
- All workflows see the same borrower events. Behaviour shares are assumptions in cmd/simulate.
- Basic batch: midnight overdue list, one daily message at 10:00, opt-outs honoured.
- Stronger batch: basic, plus a payment recheck before sending and a cap of 3 messages in 7 days.
- Both baselines are our own definitions, not any lender's or vendor's process.
- A borrower who pays in the same minute as the 10:00 send counts as "after paid".
- The differences follow from design choices. They show the rules work, not market results.
- Recovery is NOT measured: borrowers behave the same whatever they receive.
- Fewer messages could recover less. Only a controlled live pilot can tell.
`)
	return nil
}

func main() {
	n := flag.Int("n", 500, "number of loans (at least 100)")
	seed := flag.Uint64("seed", 1, "random seed")
	runs := flag.Int("runs", 20, "number of seeds to average")
	flag.Parse()
	if *runs < 1 {
		fmt.Fprintln(os.Stderr, "use at least 1 run")
		os.Exit(2)
	}
	if *n < 100 {
		fmt.Fprintln(os.Stderr, "use at least 100 loans")
		os.Exit(2)
	}
	if err := report(os.Stdout, *n, *seed, *runs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
