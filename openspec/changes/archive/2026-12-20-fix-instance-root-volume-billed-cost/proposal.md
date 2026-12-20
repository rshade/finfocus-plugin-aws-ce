## Why

AWS bills an EC2 instance's root EBS volume under the volume's own `vol-` id in
the `EC2 - Other` Cost Explorer service, not under the instance id. `aws-ce`
only queried the instance id, so `GetActualCost` and `BatchCost` left the root
disk out of an instance's billed cost. Projected cost for a deployed instance
already includes it, causing billed and projected totals to disagree.

## What Changes

- Bump `github.com/rshade/finfocus-spec` from `v0.8.0` to `v0.8.6`, which carries
  the batch fallback fix (`#802`) that passes `GetActualCostRequest.resource`
  (including `attributes`) to `GetActualCost`.
- For an EC2 instance query, read `attributes.rootBlockDevice.volumeId` (an
  object or a one-item list) and validate it against `ebsVolumeIDPattern`. Do
  not parse collapsed tag strings and do not read `ebsBlockDevices`.
- Look up that root volume with `ebsVolumePlan` beside the instance so the
  resource batcher shares one extra `EC2 - Other` query across concurrent
  instance lookups.
- Return root volume rows with their own `source` (`aws-ce:root-volume`) and
  volume FOCUS metadata (`EC2 - Other`, `aws:ebs/volume:Volume`, volume id).
- Include the root volume id in the plugin cache key. If either lookup fails
  with an error other than `ErrNoCostData`, fail the call without caching a
  partial total. A stopped instance with no compute rows still returns its
  volume rows.
- Document that a root volume also imported as `aws:ebs/volume` counts twice,
  matching projected cost.

## Capabilities

### Modified Capabilities

- `actual-cost` includes an EC2 instance's root EBS volume in its billed cost
  when `attributes.rootBlockDevice.volumeId` names a valid volume id.

## Impact

No new IAM permissions or AWS services are required. The plugin already queries
`EC2 - Other` for standalone EBS volume ARNs. Requests without
`attributes.rootBlockDevice.volumeId`, with non-`vol-` ids, with
`ebsBlockDevices`, and standalone volume queries are unchanged.
