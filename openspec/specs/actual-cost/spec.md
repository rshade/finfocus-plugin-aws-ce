# Actual cost

## Purpose

Describe tested actual-cost identifier handling, request construction, and time-range checks.

## Requirements

### Requirement: Resource identity for actual costs

The plugin SHALL derive an EC2 instance ID from a valid ARN or a legacy bare
instance ID when constructing a `GetActualCost` resource query. When both
identifiers differ, the ARN-derived ID SHALL take precedence. Covered by `TestGetActualCost_WithArn`,
`TestGetActualCost_BackwardCompatibility`, and
`TestGetActualCost_MismatchIdentifiers` in `internal/pricing/calculator_test.go`.

#### Scenario: ARN and legacy callers

- **WHEN** a caller requests recent actual cost with a valid EC2 ARN or bare instance ID
- **THEN** the locally constructed `GetCostAndUsageWithResources` input contains the corresponding `RESOURCE_ID` filter

### Requirement: Resource query retention limit

The plugin SHALL reject a resource cost query that starts before the 14 whole UTC
days that precede today, before calling Cost Explorer. Covered by
`TestValidateCostLookbackCountsWholeDays`, and by `TestGetActualCost_BareInstanceID` in
`internal/pricing/calculator_test.go`.

#### Scenario: Old instance cost query

- **WHEN** the caller requests an instance period older than 14 days
- **THEN** the plugin returns `InvalidArgument` without making an AWS call

### Requirement: Mark actual cost provenance

The plugin SHALL set `provenance` to `BILLED` on every actual-cost result,
because every amount is read from Cost Explorer. `BILLED` includes a billing
period that is still open, so Cost Explorer's `Estimated` flag SHALL NOT change
the provenance.

#### Scenario: Open billing period

- **WHEN** Cost Explorer returns a period with `Estimated` true
- **THEN** the result for that period carries `COST_PROVENANCE_BILLED`

### Requirement: Return resource-level costs per day

For resource-level queries the plugin SHALL return one result per UTC day for
each resource group and commitment identity. Account and service totals SHALL
remain one result per group for the whole period.

#### Scenario: Three days of one instance

- **WHEN** an EC2 instance query covers three days and the last day is estimated
- **THEN** the response has three results, dated by day, and all three are `BILLED`

### Requirement: Keep the account a cost was fetched with

When the plugin uses its own account as the billing account, that account SHALL
belong to the credentials that read the cost, and a cached row SHALL keep it.
Covered by `TestCachedCommitmentRowKeepsTheAccountItWasFetchedWith` and
`TestCommitmentRowAccountComesFromTheCredentialsThatReadTheCost`.

#### Scenario: Process credentials change

- **WHEN** the process credentials change to another account after a commitment row is cached
- **THEN** the cached row still names the account it was fetched with

### Requirement: Describe the queried resource

For a resource-level query, a FOCUS record SHALL name the service that bills the
resource, the resource's own type, and the account in its ARN as the sub
account, whether or not the caller sent a billing account. The type SHALL be
empty when the plugin can't tell it. Covered by
`TestFocusRecordDescribesTheQueriedResource`.

#### Scenario: Lambda function on a Savings Plan

- **WHEN** a caller queries a Lambda function ARN and Cost Explorer attributes a row to a Savings Plan
- **THEN** the FOCUS record names AWS Lambda and never an EC2 instance

### Requirement: Name the commitment a row is billed under

A result grouped under a reservation or Savings Plan SHALL carry every such
commitment id in its FOCUS record `contract_applied` object, including usage
rows. Without `billing_account_id` the record SHALL use the plugin's own account
as the billing account, never the account in the resource's ARN. The plugin SHALL NOT use its own account
when the request carries host-supplied credentials. A row with no billing
account SHALL have no FOCUS record.

#### Scenario: Savings Plan usage row without a billing account

- **WHEN** a usage row read with the plugin's own credentials is attributed to one Savings Plan, the plugin's account is available, and the request has no billing account
- **THEN** the result carries a FOCUS record whose `contract_applied` names the Savings Plan ARN

#### Scenario: Instance in a linked account

- **WHEN** the plugin's own payer credentials query an instance ARN in a linked account, the plugin's account is available, the request has no billing account, and Cost Explorer attributes a row to a Savings Plan
- **THEN** the FOCUS record names the payer as the billing account and the linked account as the sub account

#### Scenario: Host credentials and a bare instance id

- **WHEN** a request with host-supplied credentials and no billing account names a bare instance id, and Cost Explorer attributes a row to a Savings Plan
- **THEN** the plugin doesn't fall back to its own account and the result carries no FOCUS record
