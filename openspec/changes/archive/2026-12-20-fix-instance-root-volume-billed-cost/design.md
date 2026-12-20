## Context

`aws-ce` implements `GetActualCost` and relies on `finfocus-spec`'s
`BatchCost` fallback. With `finfocus-spec` `v0.8.6`, the fallback forwards a
clone of `ResourceDescriptor` (including `attributes`) on
`GetActualCostRequest.resource`.

## Decisions

- **Attribute extraction**: Read only `resource.attributes.rootBlockDevice` as
  either a struct (`{volumeId: ...}`) or a single-element list
  (`[{volumeId: ...}]`). Trim whitespace and validate against
  `ebsVolumeIDPattern` (`^vol-[0-9a-f]{8,17}$`). Never parse tag strings and
  never inspect `ebsBlockDevices`.
- **Concurrent lookup for batch sharing**: When `plan.rootVolumeID` is set,
  fetch the instance plan (`Amazon Elastic Compute Cloud - Compute`) and
  `ebsVolumePlan(plan.rootVolumeID, plan.accountID)` (`EC2 - Other`) in
  parallel. Each goroutine gets its own `client.WithPageHook` counter so page
  counting has no data race, and both enter `c.batcher` in the same batch
  window so multiple instances share one compute query and one volume query.
- **Error and empty-data semantics**: A lookup returning `client.ErrNoCostData`
  is treated as having zero rows so a stopped instance returns only its volume
  cost (and an instance with no billed rows for its volume still returns its
  compute cost). If both return `ErrNoCostData`, return `NotFound`. Any other
  error from either lookup fails the call immediately and is never cached.
- **Row identity and source**: `CostEntry.Service` holds the Cost Explorer
  `RESOURCE_ID` (`i-...` or `vol-...`), which cannot collide because the
  patterns are disjoint. In `buildResponse`, rows whose `Service` matches
  `plan.rootVolumeID` use `ebsVolumePlan` for `focusFor` and
  `Source: "aws-ce:root-volume"`.
- **Cache key**: Append `:root:<volumeID>` to `actualCostCacheKey` only when
  `plan.rootVolumeID != ""`. Existing keys without a root volume stay intact.
