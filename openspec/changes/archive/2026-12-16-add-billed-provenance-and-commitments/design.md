## Context

Core sends one request per resource for the 14 whole UTC days before today,
with no `billing_account_id`, and reads each result as a day bucket
(`actualCostObservations`). Only the FOCUS record can carry commitment ids.

## Decisions

- Provenance is per result. Aggregated totals are `ESTIMATED` when any
  contributing day is, which is the conservative rank for a mixed total.
- Per-day results apply to `resourceLevel` plans only. They are the only plans
  core's billed rate reads, and the 14-day limit bounds the row count. Totals
  keep the documented one-row-per-group shape.
- The commitment id goes in `contract_applied` (FOCUS 1.4 object, applied cost
  is the row amount) for exactly one of reservation or Savings Plan. Usage rows
  keep `commitment_discount_id` unset as before. A both-commitments row names
  neither because the amount cannot be split.
- A record built only to carry a commitment id has billing account `unknown`.
  The plugin still never invents one.
- Commitments are the Savings Plan ARN, the value Cost Explorer reports as
  `SAVINGS_PLAN_ARN`, so rows and the dataset join. The cost is the hourly
  commitment times the term. The call honours per-request credentials, unlike
  budgets, so one tenant never reads another account's plans.

## Risks and Trade-offs

A resource-level query returns up to 14 rows per group instead of one. Callers
that sum results are unaffected.
