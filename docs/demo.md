# Five-minute demo
Start fresh (stop the server and move data/state.json away, or start a new container), then sign in with the admin token.
The demo date starts at 30 Dec 2026.

| Time | Do | Say |
|---|---|---|
| 0:00 | Overview | One journey for every loan after disbursal. All data is synthetic. |
| 0:30 | Run cycle | Each message passes the contact rules first. Some sends fail on purpose, to show retries. |
| 1:00 | Reminder rules > New rule: 7, 3 and 1 days, choose L006 | An admin sets when to remind, for all loans or chosen ones. |
| 1:50 | Loan L006 > Next day, once | It is 7 days from due, so the new rule sends. Open "rules checked" to see why. |
| 2:30 | Loan L003 > Raise dispute, then Run cycle | A dispute stops follow-up. The loan appears under Collections > Needs a person. |
| 3:10 | Loan L008 > Record full payment | The follow-up ends and a receipt is sent. |
| 3:40 | Loans > tick several > Next day | Act on one loan or many. Each result says what happened and why. |
| 4:10 | Compliance | Blocked messages show the exact rule. |
| 4:30 | docs/simulation.md, then close | Fewer wrong messages under stated assumptions; recovery is not measured. Ask for 30 minutes with a collections lead. |
