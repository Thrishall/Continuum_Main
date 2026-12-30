# Architecture

```mermaid
flowchart TD
  U[Dashboard / API client] -->|token and role| API[HTTP API]
  S[Scheduler] --> E
  API --> E[Engine]
  E --> J[Journey state machine]
  E --> F[(state.json: loans, events, outbox, audit)]
  F --> O[Outbox dispatcher]
  O --> C{Compliance rules}
  C -->|pass| M[Mock channel]
  C -->|fail| B[Blocked, with reason]
  M --> D[Decision and audit record]
  B --> D
```

## Order of one event
1. Check token and role, then the event's shape and amount.
2. Reject a repeated or conflicting event id.
3. Move the loan, cancel outdated messages, queue new ones.
4. Save. If saving fails, roll back and stop.
5. For each queued message: recheck the rules, send, record the decision.

## Next steps for production
Database with transactions, real user sign-in, TLS, provider and loan-system adapters,
separate dispatch worker, data retention and masking, security and legal review.
