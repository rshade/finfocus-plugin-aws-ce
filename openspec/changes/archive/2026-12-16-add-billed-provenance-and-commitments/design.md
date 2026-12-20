## Context

Core sends one request per resource for the 14 whole UTC days before today,
with no `billing_account_id`, and reads each result as a day bucket
(`actualCostObservations`). Only the FOCUS record can carry commitment ids.

## Decisions

- Every result is `BILLED`. Cost Explorer marks every day of an open month
  `Estimated`, including days that have fully posted, so that flag only sets the
  cache lifetime.
- Per-day results apply to `resourceLevel` plans only. They are the only plans
  core's billed rate reads, and the 14-day limit bounds the row count. Totals
  keep the documented one-row-per-group shape.
- The commitment id goes in `contract_applied` (FOCUS 1.4 object, applied cost
  is the row amount) and lists every commitment of the row. Usage rows
  keep `commitment_discount_id` unset as before. A both-commitments row cannot
  split its amount, so it carries ids with no applied cost.
- A record built only to carry a commitment id takes the plugin's own account as
  the billing account. The account in the resource's ARN can be a linked
  account, so it is the sub account. A request with host-supplied credentials
  never uses the plugin's account, so it gets no record without a
  `billing_account_id`. With no billing account the row has no record.
- Commitments are the Savings Plan ARN, the value Cost Explorer reports as
  `SAVINGS_PLAN_ARN`, so rows and the dataset join. The cost is the hourly
  commitment times the term. The call honours per-request credentials, unlike
  budgets, so one tenant never reads another account's plans.

## Risks and Trade-offs

A resource-level query returns up to 14 rows per group instead of one. Callers
that sum results are unaffected.
