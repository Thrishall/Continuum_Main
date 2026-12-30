# Continuum: business plan (draft for discussion)

Status: hypotheses, not validated with any lender. Researched 29 Dec 2026.

## 1. Problem and offer
After disbursal, reminders, collections, statements and re-offers often sit in separate tools.
Continuum keeps one journey state per loan and checks every message against holds and contact rules.
The problem itself still needs confirming with lenders.

## 2. Target customers
| Priority | Segment | Why | Buyer |
|---|---|---|---|
| 1 | Mid-size NBFCs and digital lenders with unsecured personal loans | High account volume, shorter sales cycle | Head of collections or operations |
| 2 | Lenders already using FinBox for origination or decisions | Existing relationship and integration | Product and risk heads |
| 3 | Banks | Larger deals, long procurement | Collections, IT, compliance |

Poor fit for now: secured loans needing field, legal or repossession work.

## 3. Business model (proposed)
- Platform fee: per active loan per month, in volume tiers. Main revenue.
- Setup fee: integration with the lender's loan system.
- Later add-on: fee per disbursed top-up, only if legal review allows it.
- Costs to model: messaging, hosting, support, integration effort, compliance.
- Unit check: price per loan must exceed cost per loan and be below the lender's measured saving.
No prices are set. Get them from pilot conversations.

## 4. Go-to-market
| Stage | Goal | Move on when |
|---|---|---|
| Days 0-30 | Interview 8-10 collections and servicing people | Three name the same pain |
| Days 31-60 | Present internally or to one design partner | One lender or sponsor agrees to a pilot |
| Days 61-150 | Shadow mode (suggests, does not send), then a small live pilot with a control group | Better than control, no contact-rule breaches |
| After | Paid rollout through FinBox account teams if adopted | Repeatable integration |

Timely angle: RBI recovery conduct amendments of 6 Aug 2026 take effect 1 Jan 2027,
including a general 08:00-19:00 contact window. Legal must confirm what applies.

Pilot measures: cure rate, cost per collected rupee, contacts after payment, complaints.

## 5. Competitor comparison
Based on public vendor and roundup pages, not product trials.

| Product | What public pages describe | Where it is ahead of this prototype |
|---|---|---|
| Credgenics | Digital messaging, dialer, voicebot, field app, payments, legal | Scale, channels, legal and field work |
| DPDzero | AI-led collections platform and outcome-based service | Live lender customers, managed collections |
| CreditNirvana (Perfios) | Agentic collections orchestration and assisted journeys | AI agents and voice |
| LMS suites (e.g. FinnOne Neo) | Servicing and collections modules | Accounting and system of record |
| FinBox CollectX | Collection prioritisation and early warning | Real risk signals |

Continuum today: mock channels, synthetic data, no AI, no customers.

Possible difference (to test): one state per loan from reminder to re-offer, holds for disputes
and opt-outs, and reuse of lender data already connected for origination.
Orchestration alone is not unique: others already offer it.

## 6. Risks
- FinBox or a lender may already do this.
- Integration with each loan system may cost more than expected.
- Data reuse and marketing need their own consent.
- The contact rules in code cover only part of the regulation.

## Sources
- https://zynnex.in/compare/best-ai-debt-collection-software-india
- https://www.dpdzero.com/
- https://aninews.in/news/business/creditnirvana-launches-indias-first-integrated-ai-suite-for-voice-co-browsing-and-agentic-debt-collections-orchestration20261006142710/
- https://dista.ai/blog/best-debt-collection-software/
- https://research.finbox.in/blog/finbox-collectx-for-collection-prioritisation-early-warning-system/
- https://esolvegroup.com/blog/rbi-guidelines-for-recovery-agents-2026
