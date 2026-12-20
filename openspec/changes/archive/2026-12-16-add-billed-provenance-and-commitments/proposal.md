## Why

FinFocus core can project an unchanged resource from its bill instead of its
list price (rshade/finfocus#2479). It reads, per UTC day, whether the plugin
marked the amount billed or estimated and which commitments the day was billed
under, and it asks commitment plugins for their end dates. aws-ce returned one
merged row per resource with no provenance and no commitment ids unless the
caller sent a billing account, and it served no commitment dataset.

## What Changes

- Mark each actual-cost result `BILLED`, including results from a billing period that is still open.
- Return one result per UTC day for resource-level queries, so a host can drop the days whose FOCUS record is marked estimated. A result without a FOCUS record doesn't carry that flag. Account and service totals stay aggregated.
- Put the commitment id of a row grouped under exactly one reservation or Savings Plan in `contract_applied`, including usage rows, and build the FOCUS record for such rows without a billing account.
- Implement `GetContractCommitments` from `savingsplans:DescribeSavingsPlans` and advertise `PLUGIN_CAPABILITY_CONTRACT_COMMITMENTS`.
- Bump the actual-cost cache key version, because cached resource results change shape.

## Capabilities

### New Capabilities

- `contract-commitments` lists Savings Plans as FOCUS contract commitments.

### Modified Capabilities

- `actual-cost` gains provenance, per-day resource results, and commitment ids on rows.
- `plugin-info` advertises the new capability and RPC.

## Impact

New IAM action `savingsplans:DescribeSavingsPlans` and the
`github.com/aws/aws-sdk-go-v2/service/savingsplans` module, pinned to v1.42.0
because newer releases raise the core SDK and `smithy-go`, which changes retry
behavior that `TestCarbonCredentialErrorsPreserveSafeCodes` pins.
Reserved Instance end dates are out of scope: they need a per-region EC2 call
and an ARN rebuild that no offline fixture can check.
