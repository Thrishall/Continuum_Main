# Five-minute demo
Start fresh (delete data/state.json), then sign in with the admin token.

| Time | Do | Say |
|---|---|---|
| 0:00 | Portfolio screen | One view of every loan after disbursal. All data is synthetic. |
| 0:40 | Run cycle | Overdue loans get contacted; each message passes the rules first. |
| 1:20 | Loan L001 > debit_bounced | A bounce gets different wording from a miss. |
| 2:00 | Loan L004 > dispute_raised; Collections screen | A dispute stops follow-up and asks for a person. |
| 2:40 | Loan L009 > payment_received; show its decisions | Payment cancels anything outdated and confirms receipt. |
| 3:20 | Compliance screen; Run cycle again | Blocked messages show the exact rule. |
| 4:00 | docs/simulation.md | Fewer wrong messages under stated assumptions. Recovery is not measured. |
| 4:40 | Close | Ask for 30 minutes with a collections lead and a shadow-mode pilot. |

Rehearse once: a mock failure can show as "will retry", which is a chance to show retries.
