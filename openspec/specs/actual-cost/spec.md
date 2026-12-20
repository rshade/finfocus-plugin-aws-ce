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

For resource requests starting before midnight UTC fourteen days ago the plugin SHALL query from that boundary to the requested end and prepend one estimate per earlier requested UTC date. The rate SHALL be the sum of all returned charges before today divided by the number of distinct billed dates before today, counting zero-cost groups. Missing dates within retention SHALL remain absent.

#### Scenario: Overlapping period

- **WHEN** a resource request begins twenty days ago and includes completed billed dates
- **THEN** six daily estimates precede the billed rows

#### Scenario: Old instance cost query

- **WHEN** a request needs estimates and has no completed billed date
- **THEN** the plugin returns InvalidArgument and skips AWS entirely if the period ends at or before the boundary

### Requirement: Mark actual cost provenance

The plugin SHALL mark AWS rows BILLED regardless of the AWS Estimated flag and generated earlier days ESTIMATED.

#### Scenario: Open billing period

- **WHEN** AWS marks a returned period Estimated
- **THEN** the corresponding row is still BILLED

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

### Requirement: Include an EC2 instance's root EBS volume in actual cost

For an EC2 instance `GetActualCost` query with a valid
`attributes.rootBlockDevice.volumeId` (object or one-item list matching
`ebsVolumeIDPattern`), the plugin SHALL also query that volume under
`EC2 - Other` beside the instance so concurrent batches share the volume query.
Tag strings and `ebsBlockDevices` SHALL be ignored. Volume rows SHALL use
`source: "aws-ce:root-volume"`, the cache key SHALL include the volume id, and
non-`ErrNoCostData` failures SHALL fail without caching.

#### Scenario: Instance with root volume in object or one-item list form

- **WHEN** an EC2 instance request includes `attributes.rootBlockDevice.volumeId` as an object or a one-item list with a valid `vol-` id
- **THEN** the plugin queries both the instance under EC2 compute and the volume under `EC2 - Other` and returns rows for both with the volume rows marked `source: "aws-ce:root-volume"`

#### Scenario: Batch fallback preserves root volume attributes

- **WHEN** callers send the same EC2 instance through `BatchCost` (via the SDK fallback) and through `GetActualCost`
- **THEN** both paths include the root volume lookup and return the same total cost

#### Scenario: Stopped instance returns only its volume cost

- **WHEN** the instance query returns `ErrNoCostData` and the root volume query returns billed rows
- **THEN** `GetActualCost` succeeds and returns only the root volume rows

#### Scenario: Volume lookup failure fails the call and is not cached

- **WHEN** either the instance query or the root volume query fails with an API error while the other succeeds
- **THEN** `GetActualCost` returns an error and writes nothing to the cache

#### Scenario: Root volume lookup keeps the instance ARN's account

- **WHEN** the instance is identified by an ARN that names a linked account
- **THEN** the root volume query carries the same `LINKED_ACCOUNT` filter as the instance query

#### Scenario: Concurrent instances share one extra volume query

- **WHEN** multiple EC2 instance queries with root volumes arrive together in one batch window
- **THEN** the plugin sends one shared compute query and one shared `EC2 - Other` volume query

#### Scenario: Unchanged inputs

- **WHEN** a request has no attributes, a non-`vol-` root volume id, `ebsBlockDevices`, or is a standalone EBS volume ARN
- **THEN** no extra root volume query is issued and behavior is unchanged
