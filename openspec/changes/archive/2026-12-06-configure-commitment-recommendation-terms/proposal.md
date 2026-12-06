## Why

Users need to compare one- and three-year AWS commitment offers before choosing
a term. The current requests select only one-year, no-upfront offers.

## What Changes

- Allow a list of terms and payment options at startup. Keep the default request pair.
- Fetch each pair for the selected Savings Plans types and non-EC2 reservation services.
- Keep recommendation IDs distinct across pairs and preserve the existing default IDs.
- Disclose the settings through plugin discovery and document the request and summary behavior.

## Capabilities

### Modified Capabilities

- `reservation-recommendations` includes shared commitment recommendation selection and isolation.

## Impact

The existing read-only requests and protobuf messages carry the changes.
At the start of work on [#120](https://github.com/rshade/finfocus-plugin-aws-ce/issues/120),
the request defaults were on lines 108 and 129 of `internal/pricing/recommendations.go`.
The Savings Plans mapper already copied AWS's term at line 214 of
`internal/pricing/recommendation_mapping.go`. Its detail-ID path omitted the term.
The reservation mapper still copied AWS's term and payment at line 121 of
`internal/pricing/reservation_recommendations.go` and included both in its IDs.
