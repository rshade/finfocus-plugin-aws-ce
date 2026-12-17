## ADDED Requirements

### Requirement: List Savings Plans as contract commitments

The plugin SHALL serve `GetContractCommitments` from `DescribeSavingsPlans` for
plans in the `active`, `queued`, `retired`, and `pending-return` states. Each
commitment SHALL use the Savings Plan ARN as its commitment and contract id,
the `SPEND` category, the plan's start and end, its currency, and the hourly
commitment times the term as its cost. Results SHALL follow the SDK window,
ordering, and pagination rules, with ids unique across pages. The call SHALL
use host-supplied credentials when present.

#### Scenario: Window and paging

- **WHEN** a caller requests a window and a page size smaller than the match count
- **THEN** only plans overlapping the window are returned, in id order, across pages with no repeated id

#### Scenario: Unusable plan

- **WHEN** a plan has no ARN or an unparseable time or amount
- **THEN** it is skipped and the other plans are returned

#### Scenario: Denied

- **WHEN** AWS denies `savingsplans:DescribeSavingsPlans`
- **THEN** the call returns `PermissionDenied` without echoing AWS error text
