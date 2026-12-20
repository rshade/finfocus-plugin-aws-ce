## Tasks

- [x] Bump `github.com/rshade/finfocus-spec` to `v0.8.6` and tidy `go.mod`/`go.sum`.
  - Verify: `go list -m github.com/rshade/finfocus-spec` prints `github.com/rshade/finfocus-spec v0.8.6`.
  - Break check: existing `BatchCost` / descriptor tests still pass.
- [x] Read `attributes.rootBlockDevice.volumeId` (object or one-item list) for EC2 instance plans, validate with `ebsVolumeIDPattern`, fetch volume rows beside instance rows through the batcher, emit volume rows with `source` `aws-ce:root-volume`, and append `:root:<volumeID>` to the cache key.
  - Verify: `go test -race ./internal/pricing/...` passes including new root-volume unit and batch tests.
  - Break check: instances without attributes, non-`vol-` ids, `ebsBlockDevices`, and standalone volume ARNs behave identically to before.
- [x] Document the root volume lookup and the double-count caveat when a root volume is also imported as `aws:ebs/volume`.
  - Verify: `openspec validate --all --strict` and `make lint` pass.
  - Break check: no frozen files in `specs/` or `.specify/` are modified.
