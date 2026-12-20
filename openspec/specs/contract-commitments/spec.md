# Contract commitments

## Purpose

Describe the FOCUS contract commitments served from AWS Savings Plans, so a host can join the commitment ids on billed rows to their end dates.

## Requirements

### Requirement: List Savings Plans as contract commitments

The plugin SHALL serve `GetContractCommitments` from `DescribeSavingsPlans` for
plans in the `active`, `queued`, `retired`, and `pending-return` states, using
host-supplied credentials when present. Covered by
`TestGetContractCommitmentsMapsSavingsPlan` in
`internal/pricing/contract_commitments_test.go`.

#### Scenario: Plan mapping

- **WHEN** an active Savings Plan exists
- **THEN** its ARN is the commitment and contract id, the category is `SPEND`, and the period is the plan's start and end
- **AND** the cost is the hourly commitment times the term, in the plan's currency

#### Scenario: Unusable plan

- **WHEN** a plan has no ARN or an unparseable time or amount
- **THEN** it is skipped and the other plans are returned

### Requirement: Page commitments by window

Results SHALL follow the SDK window, ordering, and pagination rules, with ids
unique across pages. Covered by `TestGetContractCommitmentsFiltersByWindow` and
`TestGetContractCommitmentsPagesWithUniqueIDs`.

#### Scenario: Window and paging

- **WHEN** a caller requests a window and a page size smaller than the match count
- **THEN** only plans overlapping the window are returned, in id order, across pages with no repeated id

### Requirement: Share the AWS request budget

Every Savings Plans page read with the plugin's own credentials SHALL count
against the plugin's request budget, which continuation calls share. A call with
host-supplied credentials SHALL get a budget of its own. Covered by
`TestGetContractCommitmentsSharesTheRequestBudget`.

#### Scenario: Budget exhausted

- **WHEN** the next page is over the budget and can't wait for a free slot
- **THEN** the call returns `ResourceExhausted` without making that request

### Requirement: Report AWS failures safely

AWS failures SHALL use the plugin's AWS error mapping and SHALL NOT echo AWS
error text.

#### Scenario: Denied

- **WHEN** AWS denies `savingsplans:DescribeSavingsPlans`
- **THEN** the call returns `PermissionDenied`
