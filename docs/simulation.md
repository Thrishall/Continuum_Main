# Simulation report

500 synthetic loans, 30 days, seed 1. Regenerate: go run ./cmd/simulate -n 500 -seed 1

| Overdue follow-up measure | Basic batch | Continuum |
|---|---|---|
| Messages sent | 1732 | 778 |
| Sent after the borrower had paid | 71 | 0 |
| Sent during an open dispute | 136 | 0 |
| Full-EMI wording to a part payer | 358 | 0 |
| Sent to opted-out borrowers | 0 | 0 |
| Sent outside 08:00-19:00 | 0 | 0 |
| Most messages to one loan in 7 days | 7 | 3 |
| Overdue loans contacted | 208 | 186 |
| Never-paid loans contacted (of 43 / 43) | 42 | 40 |

## How to read this
- Both workflows see the same borrower events. Behaviour shares are assumptions in cmd/simulate.
- The basic workflow is our definition: a midnight overdue list, one daily message at 10:00,
  opt-outs honoured, no dispute or part-payment handling, no frequency cap.
- The differences follow from those design choices. They show the rules work, not market results.
- Recovery is NOT measured: borrowers behave the same whatever they receive.
- Fewer messages could recover less. Only a controlled live pilot can tell.
