# reservation-recommendations Specification

## Purpose

Describe the tested proxy and SDK mapping of AWS reservation purchase
recommendations for RDS, Redshift, ElastiCache, and OpenSearch.

## Requirements

### Requirement: Retrieve non-EC2 reservation purchase recommendations

The plugin SHALL proxy GetReservationPurchaseRecommendation for Amazon RDS,
Amazon Redshift, Amazon ElastiCache, and Amazon OpenSearch Service using billing
service names, payer scope, a 30-day lookback, and the configured commitment
term and payment pairs. The plugin SHALL NOT request EC2 reservation recommendations.

#### Scenario: Unfiltered optimization request

- **WHEN** GetRecommendations requests cost recommendations without a resource type
- **THEN** the plugin queries all four reservation services alongside rightsizing and Savings Plans

#### Scenario: Service selection

- **WHEN** a filter or target selects rds:Account, redshift:Account, elasticache:Account, or es:Account
- **THEN** only matching reservation sources are selected before credential initialization
- **AND** short service names and AWS service code aliases match the canonical type

### Requirement: Return SDK-compatible purchase opportunities

The plugin SHALL map reservation details into PURCHASE_COMMITMENT actions with
commitment type reserved_instance, AWS quantity and terms, account-level resource
identity, service-specific SKU, region, savings, and currency. The plugin SHALL
preserve original monthly savings, upfront cost, and service identity in metadata
and validate populated records with pluginsdk.ValidateRecommendation.

#### Scenario: AWS reservation detail

- **WHEN** AWS returns a valid reservation detail for a supported service
- **THEN** the response reports AWS estimated monthly savings without local savings calculations
- **AND** the record preserves the service code, quantity, purchase terms, and instance details

#### Scenario: Identity stability

- **WHEN** records are retrieved in a different order or with a new generation timestamp
- **THEN** their recommendation IDs remain stable
- **AND** different engine, license, or deployment details produce distinct IDs

#### Scenario: Empty dataset

- **WHEN** selected AWS datasets contain no recommendations
- **THEN** the SDK RPC succeeds with an empty list, an empty next-page token, and a non-nil zero summary

### Requirement: Preserve request isolation and complete-source semantics

Reservation requests SHALL share the RPC's client, credentials, and request budget, and SHALL use the existing retry, cancellation, token, and 100-page guards. The SDK filtering, sorting, pagination, and summary helpers still apply. Each selected source SHALL fail independently: the RPC SHALL return the sources that succeeded and SHALL fail only when every selected source fails. Cancellation, deadline, and request budget exhaustion SHALL fail the whole RPC at once.

#### Scenario: Account and region filtering

- **WHEN** a request specifies an account and a region
- **THEN** reservation requests use AccountId rather than a positive dimension expression
- **AND** region filtering applies exactly to mapped AWS region values

#### Scenario: Source failure

- **WHEN** a selected reservation or Savings Plans source fails or returns malformed data while other selected sources succeed
- **THEN** the RPC returns the recommendations of the succeeded sources
- **AND** the failed source is logged with its source name and no error text from AWS

#### Scenario: Every selected source fails

- **WHEN** every selected source fails
- **THEN** the RPC fails with the mapped gRPC status of the first failure and no recommendations

#### Scenario: Credentials and budget

- **WHEN** a request supplies credentials or reaches its AWS request budget
- **THEN** reservation calls use only that request's client and consume the same budget as other selected sources
- **AND** a `ResourceExhausted` result stops the RPC without further calls

#### Scenario: Spot source failure is isolated

- **WHEN** the opt-in Spot source fails for a target while reservation sources succeed
- **THEN** the RPC still returns the reservation recommendations

#### Scenario: Cost Explorer client unavailable

- **WHEN** the Cost Explorer client cannot be built and the opt-in Spot source has eligible targets
- **THEN** the Spot recommendations are still returned
- **AND** the RPC fails only when no source succeeds

### Requirement: Do not paginate partial results

When any selected source fails, the RPC SHALL return the remaining recommendations only if the request has no page token and they fit on one page. Otherwise it SHALL fail with the mapped gRPC status of the first failure, because page tokens are offsets into the full result and the response cannot name a failed source.

#### Scenario: Partial result on a paginated call

- **WHEN** a selected source fails and the request has a page token or the remaining recommendations need more than one page
- **THEN** the RPC fails with the mapped gRPC status of the first failure and no recommendations
- **AND** the same request with no failed source paginates as before

### Requirement: Configure commitment recommendation offers

The plugin SHALL accept a comma-separated list of terms (`1y`, `3y`) and
payment options (`NO_UPFRONT`, `PARTIAL_UPFRONT`, `ALL_UPFRONT`) at startup.
It SHALL use `1y` and `NO_UPFRONT` as the defaults for omitted lists and reject
invalid entries before serving. The plugin SHALL request each distinct pair for
each selected Savings Plans type or reservation service. Each pair SHALL use
the existing source failure, request-budget, and pagination behavior.

#### Scenario: Compare multiple terms and payment options

- **WHEN** the operator configures both terms and multiple payment options
- **THEN** each selected source queries every distinct term and payment pair once before AWS pagination
- **AND** 3-year offers report AWS's `THREE_YEARS` term and preserve the supplied amounts
- **AND** offers from different pairs have distinct IDs even if AWS reuses a detail ID
- **AND** alternate offer IDs stay stable when AWS omits the response term or payment fields
- **AND** one-year no-upfront offers retain their existing IDs

#### Scenario: Default configuration

- **WHEN** both settings are omitted
- **THEN** each selected commitment source starts one one-year no-upfront query

#### Scenario: One offer fails

- **WHEN** one combination fails and others succeed
- **THEN** the same source isolation and partial-result pagination rules apply as for other AWS sources
