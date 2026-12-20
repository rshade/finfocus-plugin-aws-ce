## ADDED Requirements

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

- **WHEN** the instance query succeeds and the root volume query fails with an API error
- **THEN** `GetActualCost` returns an error and writes nothing to the cache

#### Scenario: Concurrent instances share one extra volume query

- **WHEN** multiple EC2 instance queries with root volumes arrive together in one batch window
- **THEN** the batcher sends one shared compute query and one shared `EC2 - Other` volume query

#### Scenario: Unchanged inputs

- **WHEN** a request has no attributes, a non-`vol-` root volume id, `ebsBlockDevices`, or is a standalone EBS volume ARN
- **THEN** no extra root volume query is issued and behavior is unchanged
