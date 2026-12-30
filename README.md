# Continuum

One journey per loan after disbursal: reminders, holds, promises to pay, statements
and re-offers. A working demo on synthetic data, not a production system.

## Run
Needs Go 1.24 or later.

    go test ./...
    go run ./cmd/server

Open http://127.0.0.1:8080. In demo mode, three access tokens are printed in the terminal.

With Docker (tokens appear in the container log):

    docker build -t continuum .
    docker run --rm -p 127.0.0.1:8080:8080 -v continuum-state:/app/state continuum

Reset: stop the server and delete data/state.json (or the Docker volume).

## Settings
| Variable | Default | Meaning |
|---|---|---|
| ADDR | 127.0.0.1:8080 | Listen address |
| SEED_FILE / STATE_FILE | data/mock.json / data/state.json | Start data / saved data |
| DEMO | true | Manual clock and automatic missed-EMI marking |
| SCHEDULE_EVERY | 0s in demo, else 1m | Scheduler interval |
| VIEWER_TOKEN, OPERATOR_TOKEN, ADMIN_TOKEN | none | 16+ characters; ADMIN_TOKEN required if DEMO=false |

## Roles
| Action | viewer | operator | admin |
|---|---|---|---|
| Read screens and statements | yes | yes | yes |
| Send events, run cycle | no | yes | yes |
| Send statements, move demo clock | no | no | yes |

## API
`GET /healthz`, `GET /readyz` (no token). Everything else needs `Authorization: Bearer <token>`:
`GET /state`, `GET /loans/{id}`, `GET /loans/{id}/statement`, `POST /events`,
`POST /run`, `POST /next-day`, `POST /statements`.

    curl -X POST localhost:8080/events -H "Authorization: Bearer $OPERATOR_TOKEN" \
      -d '{"id":"e1","type":"partial_payment","loan_id":"L001","amount_paise":10000}'

## Reliability
- An event id is applied once, also after a restart. Reusing it with new content is rejected.
- State is saved atomically before it takes effect. A failed save changes and sends nothing.
- Messages wait in an outbox; 3 attempts, after 1 and 5 minutes. In demo mode a retry
  happens on the next cycle after the clock has moved past that delay.
- Delivery is at-least-once: a real provider must honour the message key.
- Payments, disputes and opt-outs cancel queued messages.

## Known limits
- One process and one JSON file, rewritten on each change: suited to small demos only.
- Tokens are shared per role: no user accounts, expiry or rate limiting. No TLS:
  put it behind a TLS proxy before any network use.
- Mock channel. No loan-system, bureau or payment integration.
- Contact rules are partial and caps are sample values.

## Docs
docs/architecture.md, docs/simulation.md, docs/demo.md, docs/business.md
