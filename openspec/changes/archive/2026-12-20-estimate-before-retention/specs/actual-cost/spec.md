## MODIFIED Requirements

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
