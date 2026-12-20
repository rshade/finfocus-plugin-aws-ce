# API reference

The AWS Cost Explorer plugin serves the `finfocus.v1.CostSourceService` gRPC
interface on a local TCP port. It identifies itself as `aws-ce`, reports spec
version `v0.8.6`, and advertises actual costs, forecasts, budgets, recommendations, and batch costs. This
reference describes the current source checkout. See [deployment](deployment.md) to install and run it,
and [configuration](configuration.md) for settings and credentials.

Field names below use Protocol Buffers spelling. JSON clients can also use the
corresponding JSON names, such as `resourceId`. Timestamps use the Protocol
Buffers `Timestamp` type, represented as date-time strings in JSON,
for example `2026-10-01T00:00:00Z`.

## Discovery

### Name

`Name(NameRequest) → NameResponse` accepts an empty request and returns
`name: "aws-ce"`. It doesn't contact AWS.

### GetPluginInfo

`GetPluginInfo(GetPluginInfoRequest) → GetPluginInfoResponse` accepts an empty
request and returns discovery metadata without contacting AWS.

| Response field | Type | Value or meaning |
| --- | --- | --- |
| `name` | string | `aws-ce` |
| `version` | string | Build version. Release builds inject the release version |
| `spec_version` | string | `v0.8.6` |
| `providers` | repeated string | `aws` |
| `capabilities` | repeated `PluginCapability` | Actual costs, projected costs, budgets, recommendations, batch costs, resource type resolution, and contract commitments |
| `metadata` | map of strings | `supported_rpcs` lists `GetActualCost,GetProjectedCost,GetBudgets,GetRecommendations,Supports,GetPluginInfo,BatchCost,ResolveResourceTypes,GetContractCommitments` |
| `settings` | repeated `PluginSetting` | Plugin settings, environment names, types, and applicable defaults |

The [pinned SDK revision](../go.mod) can differ from the reported protocol
version. AWS credential-chain settings aren't part of `settings`.

The `carbon_enabled` BOOL setting is always advertised, with environment name
`FINFOCUS_AWS_CARBON_ENABLED` and default `false`. Enabling it adds the distinct
`HISTORICAL_CARBON` capability and appends `GetCarbonEmissions` to
`metadata.supported_rpcs`. It does not advertise projected `CARBON` support.

### Supports

`Supports(SupportsRequest) → SupportsResponse` checks whether the plugin can
query a resource. The request contains one `resource` descriptor and an optional
`capability`.

| Descriptor field | Type | Behavior |
| --- | --- | --- |
| `provider` | string | Must be exactly `aws` |
| `resource_type` | string | Selects type-only support or an explicit total scope |
| `id` | string | AWS identity or query label |
| `arn` | string | Optional Amazon Resource Name (ARN) |
| `tags` | map of strings | Can carry `pulumi:cloudId` for a Pulumi identity |
| `region`, `sku`, `attributes` | string, string, structured value | Don't select or filter costs |

Without an id or ARN, type checks accept any non-empty type for provider `aws`.
The plugin recognizes `aws:account` and `aws:service` as totals, ignoring case.
Other types report resource-level requirements, with non-EC2 support unverified.
With an identity, the same query planning rules as `GetActualCost` apply. Use the exact lowercase total
types when requesting costs.

| Response field | Type | Behavior |
| --- | --- | --- |
| `supported` | `bool` | Whether the descriptor has a supported query |
| `reason` | string | Rejection reason, resource opt-in requirements, or unverified support |
| `capabilities_enum` | repeated `PluginCapability` | Actual costs, forecasts, budgets, and recommendations |
| `capabilities` | map of `bool` values | Legacy field. Use `capabilities_enum` |
| `supported_metrics` | repeated `MetricKind` | Empty. Historical inventory uses its own report RPC |

When `capability` is `PLUGIN_CAPABILITY_PROJECTED_COSTS`, the plugin applies the
checks `GetProjectedCost` makes before it calls AWS. A resource outside them gets
`supported: false` and a reason: anything other than `aws:account` or
`aws:service` with an id, an EC2 instance when
`FINFOCUS_AWS_CE_SPOT_COMPARISON` is off, an EC2 instance whose type, region,
zone, or operating system the Spot quote can't use, and a descriptor without
`sku` or `region`. Actual costs, other
capabilities, an unspecified capability, and unknown values get the answer
described above. An unspecified capability is what older hosts send.

Unsupported resources return `supported: false`, not a failed remote procedure
call. This check doesn't contact AWS or confirm permissions, resource existence,
Cost Explorer opt-in, or available billing data.

## GetCarbonEmissions

`GetCarbonEmissions(GetCarbonEmissionsRequest) → GetCarbonEmissionsResponse`
retrieves AWS-reported monthly emissions estimates. It requires the
`carbon_enabled` opt-in and is separate from resource cost queries.

| Request field | Type | Requirement and behavior |
| --- | --- | --- |
| `start`, `end` | `Timestamp` | Required inclusive start and exclusive end, at UTC month boundaries; end follows start |
| `account_ids`, `regions`, `services` | repeated string | Optional exact AWS dimension filters; OR within a dimension, AND across dimensions |
| `method` | `CarbonAccountingMethod` | Market-based or location-based; unspecified selects market-based |
| `scope` | `CarbonEmissionsScope` | Total, scope 1, scope 2, or scope 3; unspecified selects total |
| `page_size` | int32 | Zero selects 50; explicit range 1 to 1000 |
| `page_token` | string | Opaque continuation from this plugin, with the same query and credential context |

Continuation tokens bind the resolved base AWS credentials and any target role.
Rotating credentials in the default chain invalidates an existing continuation;
restart the report with the new credentials. Invalid token signatures, queries,
and expired tokens are rejected before credential acquisition. A valid token
may require credential acquisition to check its caller binding, but a caller
mismatch is rejected before creating the report client or assuming the explicit
target role. Signed cursors contain credential-context hashes, never credential
values.

Each `records` entry retains its stable `id`, provider `aws`, source
`aws-sustainability`, usage account, region, service, original monthly start/end,
resolved method/scope, AWS `model_version`, explicit `value` in `gCO2e`, and
`retrieved_at`. Missing numeric values and malformed provenance fail validation.
AWS values in `MTCO2e` are converted to grams with a factor of 1000000.

`next_page_token` is empty on the last page. Pass nonempty tokens back unchanged
with the same query and credentials. Tokens expire after 15 minutes and become
invalid when the plugin restarts. A walk is limited to 100 AWS pages; repeated
AWS tokens or results beyond that limit fail instead of silently truncating.
Clients must collect all pages successfully before presenting a report.

An empty result means no available records, without asserting why. Only an
explicit AWS zero produces a zero-valued record. Do not assign monthly
aggregates to individual resources, prorate partial months, add market-based
and location-based totals, or add overlapping scope totals.

A valid disabled request returns `FailedPrecondition` before credential or AWS
access. The SDK may reject a malformed request first with `InvalidArgument`.
Permission failures return `PermissionDenied`, invalid sessions return
`Unauthenticated`, throttling returns `ResourceExhausted`, and cancellation
retains the caller's cancellation status. No carbon data is cached.

See [historical carbon reporting](carbon.md) for configuration, permissions,
reporting limitations and the companion FinFocus command.

## GetActualCost

`GetActualCost(GetActualCostRequest) → GetActualCostResponse` retrieves historical
costs visible to the request's AWS credentials.

### Request fields

| Field | Type | Requirement and behavior |
| --- | --- | --- |
| `resource_id` | string | Required, even when `resource` contains an identity |
| `resource` | `ResourceDescriptor` | Optional descriptor. `provider` must be `aws` when present |
| `arn` | string | Optional legacy ARN, used when the descriptor has no identity |
| `start` | `Timestamp` | Required inclusive start. Subject to the query's lookback limit |
| `end` | `Timestamp` | Required exclusive end, strictly after `start` |
| `billing_account_id` | string | Optional caller-supplied account for FOCUS output. Never a cost filter |
| `tags` | map of strings | Ignored. Doesn't enable Cost Explorer tag filtering |
| `dry_run` | `bool` | Ignored by this handler. Setting it doesn't prevent AWS calls |
| `page_size`, `page_token` | int32, string | Ignored. This handler returns all aggregated results |

### Identity and query selection

If the descriptor has an id or ARN, its identity takes precedence over the
legacy fields. Otherwise, the plugin uses `resource_id` and `arn`. For a
descriptor id beginning with `urn:pulumi:`, a non-empty
`resource.tags["pulumi:cloudId"]` supplies the cloud identity. Ordinary descriptor
ids retain precedence over that metadata.

A valid EC2 instance ARN takes precedence over a conflicting id and supplies
the linked-account filter. A malformed ARN can fall back to a usable EC2 id.
For an EC2 instance, if `resource.attributes.rootBlockDevice.volumeId` (an
object or a one-item list) matches `^vol-[0-9a-f]{8,17}$`, the plugin also
queries that volume under `EC2 - Other` and returns its rows with
`source: "aws-ce:root-volume"`. It never parses collapsed tag strings and never
adds `ebsBlockDevices` because those volumes can be separate Pulumi resources.
If a root volume is also imported as `aws:ebs/volume`, it is counted twice,
matching projected cost. A volume lookup failure fails the call, with an error
that names the volume, so a partial total is never cached. A stopped instance with no compute rows returns only its
volume rows.
A non-EC2 ARN selects a resource query using both the full ARN and its bare
resource name as `RESOURCE_ID` values. The bare name is the text after the first
`:` or `/` in the resource component. The plugin maps `s3`, `rds`, and `lambda`
to Cost Explorer service names and sends other service codes unchanged. These
resource identity forms have no live verification. Missing AWS rows return
`NotFound`, even when `Supports` accepts the resource.

| Query | Identity | AWS operation | AWS billing history |
| --- | --- | --- | --- |
| EC2 instance | Bare `i-` id with 8 to 17 lowercase hex characters, or EC2 instance ARN | `GetCostAndUsageWithResources` | Last 14 days |
| EC2 root volume | Instance `attributes.rootBlockDevice.volumeId` (object or one-item list) matching `vol-` | `GetCostAndUsageWithResources` (`EC2 - Other`) | Last 14 days |
| Other AWS resource | Non-EC2 ARN | `GetCostAndUsageWithResources` | Last 14 days |
| Account totals | Descriptor type `aws:account`, any non-empty id, no ARN | `GetCostAndUsage` | Last 14 months |
| Service totals | Descriptor type `aws:service`, exact Cost Explorer service name as id, no ARN | `GetCostAndUsage` | Last 14 months |
| Legacy account totals | `resource_id: "aws-account-total"`, no ARN | `GetCostAndUsage` | Last 14 months |

Resource billing history starts at midnight UTC 14 days before today. For a
request that starts earlier, the plugin queries AWS from that boundary through
the requested end. It returns one estimate per earlier UTC date, including the
start date. The daily rate is the sum of all returned charges before today
(including root volume charges) divided by the number of distinct billed dates
before today. A zero-cost group counts. A date without a group stays absent
inside the billing window. Today's partial charges remain billed and do not
affect the rate. AWS's `Estimated` flag has no effect on provenance.

For example, completed days costing $4 and $0 give a $2 daily estimate.
This can overstate costs if the resource was stopped on earlier dates.
Sum all rows for the requested total. If estimates are needed and there is
no completed billed date, the plugin returns `InvalidArgument` so another
plugin can answer.

Service and account totals return one row per service, and per commitment when
one applies, for the whole requested period. They don't return one row per day.
A five-day account query across eight services returns eight rows.

Account totals cover all services visible to the credentials. The account query
label and `billing_account_id` don't restrict that scope. For service totals,
use a name such as `Amazon Simple Storage Service`, not `s3`.

The following JSON illustrates a service query. Replace the timestamps with a
period inside the last 14 months and use your billing account id if you need
FOCUS records:

```json
{
  "resource_id": "Amazon Simple Storage Service",
  "resource": {
    "provider": "aws",
    "resource_type": "aws:service",
    "id": "Amazon Simple Storage Service"
  },
  "start": "2026-10-01T00:00:00Z",
  "end": "2026-10-03T00:00:00Z",
  "billing_account_id": "123456789012"
}
```

### Dates and cost aggregation

Queries use `DAILY` granularity and Coordinated Universal Time (UTC). The plugin
rounds the start down to its UTC calendar day. An end exactly at UTC midnight
stays on that date. A later time rounds up to the next midnight. Use midnight
timestamps to request exact date boundaries.

The plugin discovers reservation and Savings Plan ids through paginated
`GetDimensionValues` calls. It queries disjoint commitment and residual
partitions, using `AmortizedCost` for commitments when available and
`UnblendedCost` for residual charges. It consumes AWS pagination internally.

Account and service totals aggregate the query period by service and commitment
identity. They aren't one result per day. Resource-level queries (EC2 instances
and other ARNs) return one result per UTC day for each resource group and
commitment identity, so a host can read the bill day by day. AWS sets
`Estimated` to `true` for every day of an open month, complete days included, so
`estimated` in the [FOCUS record](#focus-records) can't distinguish partial days
from complete ones. A host should instead treat the newest days (for example,
inside the last 48 hours) as still posting. The plugin sums decimal amounts before
converting to protocol numbers. It rejects mixed currencies, missing amounts,
and amounts it can't parse. Usage amounts and units remain unset because these
queries can combine incompatible usage types.

### Response fields

| Field | Type | Behavior |
| --- | --- | --- |
| `results` | repeated `ActualCostResult` | Aggregated cost records |
| `fallback_hint` | `FallbackHint` | `FALLBACK_HINT_NONE` on success |
| `next_page_token` | string | Empty. No client pagination |
| `total_count` | int32 | Unset. Use the length of `results` |
| `dry_run_result` | `DryRunResponse` | Unset |

Each `ActualCostResult` contains:

| Field | Type | Behavior |
| --- | --- | --- |
| `timestamp` | `Timestamp` | Earliest contributing period start |
| `cost` | double | Aggregated monetary amount |
| `source` | string | `aws-ce`, or `aws-ce:root-volume` for an EC2 instance's root EBS volume rows |
| `usage_amount`, `usage_unit` | double, string | Zero and empty for these queries |
| `expires_at` | `Timestamp` | Expiry based on the cache policy |
| `provenance` | `CostProvenance` | `BILLED` for AWS rows, including open periods. `ESTIMATED` for dates before retention |
| `focus_record` | `FocusCostRecord` | Absent on estimated days. For billed rows, present when the caller supplies `billing_account_id`. Without it, present for a row that names a reservation, a Savings Plan, or both, when an account is available as described in [FOCUS records](#focus-records) |

### FOCUS records

The plugin uses the SDK's FOCUS 1.2 builder and copies `billing_account_id`
verbatim. When it's absent, the plugin can discover its own account through STS
for rows that name a commitment, as described below. It never invents an account.
Rows without a FOCUS record still return costs, but currency and other FOCUS
metadata aren't available as separate top-level result fields. With FOCUS output, currency appears in
`focus_record.billing_currency`.

For a query by ARN or EC2 instance id, the FOCUS record names the service that
bills the resource. Its `resource_type` is set for an EC2 instance or an EBS
volume. For any other ARN it's the caller's `resource_type`, or empty when the
caller sends none. `sub_account_id` is the account in the ARN, which owns the
resource and can be a linked account.

Commitment fields use ids supplied by AWS. The plugin leaves unsupported
commitment quantities, status, and invoice details unset. Its `extended_columns`
include:

| Key | Meaning |
| --- | --- |
| `data_source` | `AWS Cost Explorer` |
| `granularity` | `DAILY` |
| `metric` | Metric used for the result |
| `estimated` | Whether AWS marked any contributing period as estimated |
| `lookback` | `14_days` or `14_months` |
| `amount_decimal` | Exact decimal sum before conversion to double |
| `group_key` | Cost Explorer group identity |
| `currency` | Currency from AWS |

A row grouped under a reservation or Savings Plan also carries that
commitment's id in `contract_applied`, as a FOCUS 1.4 `ContractAppliedObject`
whose `ContractId` and `ContractCommitmentId` are the id. With one commitment,
`ContractCommitmentAppliedCost` is the row amount. The id is the reservation or
Savings Plan ARN that Cost Explorer reports, so it matches the id
`GetContractCommitments` returns for a Savings Plan. This holds for usage rows
too, which keep `commitment_discount_id` unset. A row grouped under both a
reservation and a Savings Plan can't split its amount, so it lists both ids with
no applied cost.

When the caller sends no `billing_account_id`, a row that names a commitment
takes the plugin's own account as its billing account:
`FINFOCUS_AWS_ACCOUNT_ID`, which must be 12 digits, or STS `GetCallerIdentity`.
If the plugin runs with a linked account's
credentials, send the payer as `billing_account_id` or set
`FINFOCUS_AWS_ACCOUNT_ID`. Calls with host-supplied credentials never use the
plugin's account. A row with no billing account has no FOCUS record.

There is no response-level metadata map. A FOCUS translation failure returns an
error instead of an incomplete successful record.

## GetProjectedCost

`GetProjectedCost(GetProjectedCostRequest) → GetProjectedCostResponse` projects
the current UTC calendar month for an account or a service. When
`FINFOCUS_AWS_CE_SPOT_COMPARISON=true`, it also compares Spot with on-demand for
one EC2 instance. The request
requires `resource` with provider `aws` and non-empty `resource_type`.
`dry_run: true` returns `InvalidArgument`.

For an account or a service, the plugin reads two things from Cost Explorer and adds them:

1. Month-to-date `AmortizedCost` from the first of the month up to, but not
   including, today, with `MONTHLY` granularity. This call is skipped on the
   first day of the month.
2. A `GetCostForecast` from today to the first day of the next month, with
   `MONTHLY` granularity, `AMORTIZED_COST`, and an 80 percent prediction
   interval request.

The caller doesn't select dates through this method. `AmortizedCost` spreads
Savings Plan and reservation fees over the usage they cover. `UnblendedCost`
would show the fee as its own charge and covered usage at the on-demand rate.

| Resource | Behavior |
| --- | --- |
| Type `aws:account` | All costs visible to the credentials |
| Type `aws:service` with a non-empty id | Exact Cost Explorer service name in `id` |
| EC2 instance with an instance type and a region or an availability zone | Spot comparison described below when `FINFOCUS_AWS_CE_SPOT_COMPARISON=true`, otherwise declined |
| Any other resource, or `aws:service` without an id | Declined with `InvalidArgument` and `ERROR_CODE_INVALID_RESOURCE` |

Cost Explorer cannot forecast one resource, and resource-level data covers 14
days and needs an opt-in on the payer account. An instance id or ARN doesn't
restrict a forecast, so the plugin declines such requests rather than return a
service or account total as that resource's price. Use a plugin that prices
resources from list prices for single resources.

### Spot comparison

The comparison is off by default. With `FINFOCUS_AWS_CE_SPOT_COMPARISON=true`,
an EC2 instance request that includes an instance type and a region, with or without an
availability zone, returns a Spot quote instead of a forecast. With it off, the request gets
`InvalidArgument` like any other single resource. The instance type comes from
`attributes.instanceType` or `attributes.instance_type`, then `sku`, then tags.
The zone comes from `attributes.availabilityZone` or `attributes.availability_zone`,
then tags. `attributes` win when the same input is also on a tag. The SDK still
requires `sku` on the request. The operating
system comes from the same sources and defaults to Linux. The request must include `region`.
Without a zone, the quote is the median of the latest Spot price in each zone of the region
over the last hour, and the response metadata sets `spot_az_basis` to `region`,
`spot_availability_zone` to `region-median`, and `spot_zone_count` to the number of zones.
`dry_run: true` still returns `InvalidArgument`.

The plugin filters `ec2:DescribeSpotPriceHistory` by that instance type, product
description, and availability zone. Linux uses `Linux/UNIX`. The selected
`unit_price` is the hourly Spot price and `pricing_category` is `DYNAMIC`.
`cost_per_month` uses the SDK monthly hours for the request usage profile,
730 hours unless the profile says otherwise.

`pricing:GetProducts` supplies the shared-tenancy on-demand hourly rate for the
same instance type, region, and operating system. When that rate exists,
`on_demand_equivalent_monthly_cost` uses the same hour count, and a `STANDARD`
`price_options` entry named `On-Demand` carries it. `savings_fraction` is
`(spot unit price - on-demand unit price) / spot unit price`. A missing
on-demand product leaves both fields unset. A present zero is a real price.

The Spot response is a quote for a Spot instance, not the cost of an on-demand
instance. FinFocus core takes the first plugin that answers, and at equal
priority `aws-ce` precedes `aws-public`. See
[Spot comparison](../README.md#spot-comparison)
for the routing setting that keeps list prices for projected costs.

Interruption frequency comes from the public Spot advisor feed. Closed buckets
map to `spot_interruption_risk_score` values 0.05, 0.10, 0.15, and 0.20.
The open bucket `>20%` leaves the score at 0 and sets metadata
`spot_interruption_label`. A feed failure still returns the prices and leaves
the score at 0. `FINFOCUS_TEST_MODE=true` skips the feed. Metadata also records `spot_availability_zone` and
`spot_product_description`. For a region-level quote, see the `spot_az_basis` fields above.
`expires_at` is five minutes ahead. The plugin caches
Spot prices and on-demand rates for five minutes, and caches the advisor document
for one hour. Missing Spot history returns `NotFound`.

| Response field | Meaning |
| --- | --- |
| `cost_per_month` | Month-to-date amortized cost plus the forecast mean for the rest of the month |
| `currency` | Currency from the forecast response |
| `prediction_interval_lower`, `prediction_interval_upper` | AWS bounds, only when exactly one row supplies both, plus month-to-date cost |
| `confidence_level` | Requested interval level when that single row supplies bounds |

Several rows leave prediction bounds unset because the plugin doesn't combine
intervals. The handler doesn't use the actual-cost cache. It shares the Cost
Explorer request budget and error mapping and makes at most two requests.
Missing forecast rows return `NotFound`.

## `GetBudgets`

`GetBudgets(GetBudgetsRequest) → GetBudgetsResponse` reads AWS Budgets through
`DescribeBudgets` on its own endpoint. It doesn't create budgets or send alerts.

| Request field | Behavior |
| --- | --- |
| `filter.providers` | Empty or containing exact `aws` selects AWS budgets. Other lists return an empty response |
| `filter.regions`, `filter.resource_types`, `filter.tags` | Ignored |
| `include_status` | Include spend and health when AWS supplies calculated spend |

The account comes from `FINFOCUS_AWS_ACCOUNT_ID`, or STS `GetCallerIdentity`
when that setting is empty. The Budgets and STS clients use the process AWS
credential chain and `us-east-1`. This handler doesn't consume host-supplied
per-request credentials or use the actual-cost cache.

The response has `budgets` and `summary`. Each budget copies its name into `id`
and `name`, sets `source` to `aws-budgets`, and includes `amount.limit`,
`amount.currency`, and the daily, monthly, quarterly, or annual `period`.
With status requested and available, it includes current and forecast spend,
percentages of the limit, currency, and health:

| Health | Rule |
| --- | --- |
| `EXCEEDED` | Current spend exceeds a positive limit |
| `CRITICAL` | Percentage used is at least 90 |
| `WARNING` | Percentage used is at least 75 |
| `OK` | Other cases |

`summary.total_budgets` counts all returned budgets. Health counters only count
budgets with status. The handler doesn't populate budget thresholds or scope
metadata. It consumes AWS pagination internally, with a maximum of 100 pages.
Each page shares the process request budget. Account lookup failure returns
`FailedPrecondition`. Budget API failures use the AWS error mapping, while a
local budget limit or other generic failure returns `Internal`.

## `GetContractCommitments`

`GetContractCommitments(GetContractCommitmentsRequest) → GetContractCommitmentsResponse`
lists the account's Savings Plans through `DescribeSavingsPlans`, so a host can
join the commitment ids on billed rows to their end dates. The plugin advertises
`PLUGIN_CAPABILITY_CONTRACT_COMMITMENTS`. Reserved Instances aren't listed: their
ids still appear on billed rows, but this RPC returns no end date for them.

| Request field | Behavior |
| --- | --- |
| `start`, `end` | Both or neither, half-open `[start, end)`. A commitment matches when its period overlaps the window. Setting only one returns `InvalidArgument` |
| `page_size`, `page_token` | SDK pagination: 0 means 50, above 1000 clamps to 1000, tokens are opaque |

Each commitment maps one plan in the `active`, `queued`, `retired`, or
`pending-return` state:

| Field | Value |
| --- | --- |
| `contract_commitment_id`, `contract_id` | The Savings Plan ARN |
| `contract_commitment_type` | `Savings Plan` |
| `contract_commitment_category` | `SPEND` |
| `contract_commitment_period_*`, `contract_period_*` | The plan's start and end |
| `contract_commitment_cost` | Hourly commitment times the term in hours |
| `billing_currency` | The plan's currency |
| `contract_commitment_lifecycle_status` | `ACTIVE`, `PENDING`, or `EXPIRED` from the plan state |
| `contract_commitment_payment_model`, `_payment_interval`, `_payment_upfront_percentage` | From the plan's payment option. A partial upfront share is the upfront amount over the commitment |
| `contract_commitment_duration_type` | The term, such as `1 Year` or `3 Years` |
| `contract_commitment_applicability` | `{"IsGlobalScope":true}` for Compute plans, `false` for the others |
| `contract_commitment_benefit_category` | `OTHER`. AWS reports no discount rate, so none is invented |
| `contract_commitment_created`, `_last_updated` | The plan's start. AWS reports no purchase time |
| `invoice_issuer_name`, `service_provider_name` | `Amazon Web Services` |

Commitments sort by id, which stays unique across pages. A plan with a missing
ARN, an unparseable time, a non-decimal commitment, or an unusable payment option is
skipped and logged.
Failures use the AWS error mapping. See
[Contract commitments](permissions.md#contract-commitments) for the permission.

## `BatchCost`

`BatchCost(BatchCostRequest) → BatchCostResponse` uses the SDK's concurrent
adapter to call the plugin once per resource.

| Request field | Type | Behavior |
| --- | --- | --- |
| `resources` | repeated `ResourceDescriptor` | Ordered inputs. Empty returns an empty result list |
| `query_type` | `CostQueryType` | Select `COST_QUERY_TYPE_ACTUAL` or `COST_QUERY_TYPE_PROJECTED`. Unspecified selects unsupported estimates |
| `start`, `end` | `Timestamp` | Shared actual-cost period, with the same date limits as individual queries |
| `dry_run` | `bool` | Returns SDK field mappings without AWS calls. Mappings report unsupported fields |

The default limit is 100 resources with 10 workers. See
[batch settings](configuration.md#plugin-settings) for configurable limits.
Oversized batches, invalid descriptors, and invalid actual-cost periods fail
the whole call with `InvalidArgument`.

The response contains `results` in input order and `max_batch_size`. Each result
echoes its `resource` and contains either `cost_data.actual_cost`, `cost_data.projected_cost`, or an `error`
with a gRPC code, message, and flag indicating whether retrying might succeed.
Inspect every result even when the batch call succeeds.

For actual costs, the pinned SDK adapter forwards a legacy id, ARN, tags, and dates. It doesn't
forward the resource descriptor or a billing account id to `GetActualCost`.
Use bare EC2 instance ids, resource ARNs, or the legacy `aws-account-total`
id for batch queries. Use individual `GetActualCost` calls for explicit service
scope, descriptor-based identity resolution, or FOCUS records. A batch's
`resource_type: "aws:account"` alone doesn't enable account totals. Projected
batches forward the complete descriptor and use the forecast scope described
for `GetProjectedCost`. Batch requests don't retrieve budgets.

## GetRecommendations

`GetRecommendations` returns optimization opportunities and account-scoped
anomalies by default. Category `COST` selects rightsizing and Savings Plans.
Category `ANOMALY` or action `INVESTIGATE` selects anomalies. The shared source
`aws-cost-explorer` includes both. Target-scoped requests query optimization
opportunities only, and with `FINFOCUS_AWS_CE_SPOT_COMPARISON=true` they also return
a Spot recommendation for each eligible EC2 target. See [recommendations](recommendations.md) for sources, filters, and parameters,
and [AWS permissions](permissions.md) for the IAM actions each source needs.

Anomaly requests call Cost Explorer `GetAnomalies` for the last 90 days.
Each row uses category `ANOMALY` and action `INVESTIGATE`. The plugin doesn't
score or detect anomalies. Requests for anomalies alone pass the AWS page token
through. Combined requests collect at most 100 anomaly pages and use shared
filtering, sorting, and SDK pagination. Target resources on requests for
anomalies alone return `InvalidArgument` because the call is account scoped. The plugin copies AWS
`TotalImpact` to metadata `total_impact` and leaves `EstimatedSavings` unset,
because that figure records unexpected spend, not a savings estimate. The
plugin sets a confidence score only when the AWS current score is already
between 0 and 1.

### Spot recommendations

With `FINFOCUS_AWS_CE_SPOT_COMPARISON=true`, each EC2 target resource with an
instance type and an availability zone or a region gets one computed recommendation.
A region-only target uses the region-level median; its recommendation id hashes the literal
`region` in place of a zone, so it is stable across price and zone-count changes. Its
source is `aws-spot-pricing`, not `aws-cost-explorer`. The fields below are new in
spec v0.7.11.

| Field | Spot recommendation | Every other recommendation |
| --- | --- | --- |
| `pricing_category` | `FOCUS_PRICING_CATEGORY_DYNAMIC` | `FOCUS_PRICING_CATEGORY_UNSPECIFIED` |
| `spot_interruption_risk_score` | 0.05, 0.10, 0.15, or 0.20 for a mapped advisor bucket. 0.0 means unknown | 0.0 |
| `action_type` | `MIGRATE` | The action AWS reports |
| `impact.current_cost` | On-demand monthly cost | Not set, except anomalies, which carry actual spend |
| `impact.projected_cost` | Spot monthly cost | Not set, except anomalies, which carry expected spend |
| `impact.savings_percentage` | 0 to 100 scale | Not set |

The score never appears without the `DYNAMIC` category, and the plugin never sends
0.0 to mean safe. A lookup failure for one target skips that target and doesn't
fail the call. Prices, risk, impact math, ID stability, and limits are in
[Spot recommendations](recommendations.md#spot-recommendations).

## Errors and unsupported operations

A permission or validation failure from AWS carries the AWS error code and the
service and operation that failed, such as
`retrieving costs failed: AccessDeniedException (Cost Explorer GetRightsizingRecommendation)`.
The text never includes the AWS error message, which can hold a role ARN.

Single-resource failures return a gRPC status. Some also attach an `ErrorDetail`
with a protocol error code. Don't assume every failure includes that detail.

| gRPC status | Protocol detail, when attached | Cause |
| --- | --- | --- |
| `InvalidArgument` | `ERROR_CODE_INVALID_RESOURCE` | Missing identity, unsupported provider, or resource |
| `InvalidArgument` | `ERROR_CODE_INVALID_TIME_RANGE` | Missing or reversed dates, exceeded lookback |
| `InvalidArgument` | `ERROR_CODE_INVALID_CREDENTIALS` | Invalid host-supplied credential keys or values |
| `InvalidArgument` | None | AWS request validation failure |
| `PermissionDenied` | `ERROR_CODE_PERMISSION_DENIED` | AWS denies access |
| `Unauthenticated` | `ERROR_CODE_INVALID_CREDENTIALS` | Expired or invalid AWS session |
| `ResourceExhausted` | `ERROR_CODE_RATE_LIMITED` | Local request budget or AWS rate limit |
| `NotFound` | `ERROR_CODE_RESOURCE_NOT_FOUND` | Missing costs or AWS data unavailable |
| `FailedPrecondition` | None | Mixed currencies, or missing region for host-supplied credentials |
| `Internal` | None | Default-client initialization, unexpected AWS failure, amount parsing, or FOCUS translation failure |
| `Unimplemented` | None | Unsupported operation |

`GetPricingSpec` and `EstimateCost` don't supply costs.
Recommendation dismissal and history aren't supported. Direct `DryRun`
returns `InvalidArgument` for forecasts. The SDK returns `Unimplemented` for
operations this plugin doesn't implement.
`ResolveResourceTypes` translates Terraform resource types into Pulumi type
tokens from the aws-public plugin's shared table
(`github.com/rshade/finfocus-plugin-aws-public/pkg/typeregistry`). This plugin
compiles the table in from the module version its `go.mod` pins. The two
plugins give FinFocus Core the same answers only when they carry the same
table version, and upgrading the installed public pricing plugin alone doesn't
change this plugin's mappings. The response leaves out unknown types, so call
`ResolveResourceTypes` to check whether a type has a mapping. `Supports`
answers a different question: whether the plugin accepts a cost query for the
resource, which it can for a type the table doesn't know. Cost parsing isn't
registered.

Missing data is an error, not a successful zero-cost response. Resource queries need
resource-level opt-in. Allow for billing-data delay when choosing dates, and see
[troubleshooting](deployment.md#troubleshooting) for corrective actions.

## Implementation references

- [Request handlers and query selection](../internal/pricing/calculator.go)
- [FOCUS translation](../internal/pricing/aggregate.go)
- [Credential validation and AWS errors](../internal/pricing/credentials.go)
- [Protocol and integration tests](../test/integration/gRPC_test.go)
- [Forecast scope and response mapping](../internal/pricing/projected.go)
- [Budget mapping](../internal/pricing/budgets.go)
- [Anomaly mapping](../internal/pricing/anomalies.go)
