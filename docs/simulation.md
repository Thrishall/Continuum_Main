# Simulation report

500 synthetic loans, 30 days, 20 runs (seeds 1 to 20). Each cell is the average, with the lowest and highest run.
Regenerate: go run ./cmd/simulate -n 500 -seed 1 -runs 20

| Overdue follow-up measure | Basic batch | Stronger batch | Continuum |
|---|---|---|---|
| Messages sent | 1699 (1416-1941) | 872 (750-988) | 778 (682-885) |
| Sent after the borrower had paid | 61 (51-72) | 0 (0-0) | 0 (0-1) |
| Sent during an open dispute | 164 (73-253) | 88 (41-128) | 0 (0-0) |
| Full-EMI wording to a part payer | 329 (208-414) | 175 (118-213) | 0 (0-0) |
| Sent to opted-out borrowers | 0 (0-0) | 0 (0-0) | 0 (0-0) |
| Sent outside 08:00-19:00 | 0 (0-0) | 0 (0-0) | 0 (0-0) |
| Most messages to one loan in 7 days | 7 (7-7) | 3 (3-3) | 3 (3-3) |
| Overdue loans contacted | 193 (180-210) | 193 (180-210) | 173 (158-189) |
| Never-paid loans contacted | 46 (31-58) | 46 (31-58) | 41 (28-53) |
| Never-paid loans in total | 48 (31-62) | 48 (31-62) | 48 (31-62) |

## How to read this
- All workflows see the same borrower events. Behaviour shares are assumptions in cmd/simulate.
- Basic batch: midnight overdue list, one daily message at 10:00, opt-outs honoured.
- Stronger batch: basic, plus a payment recheck before sending and a cap of 3 messages in 7 days.
- Both baselines are our own definitions, not any lender's or vendor's process.
- A borrower who pays in the same minute as the 10:00 send counts as "after paid".
- The differences follow from design choices. They show the rules work, not market results.
- Recovery is NOT measured: borrowers behave the same whatever they receive.
- Fewer messages could recover less. Only a controlled live pilot can tell.
