## MODIFIED Requirements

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

## ADDED Requirements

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
