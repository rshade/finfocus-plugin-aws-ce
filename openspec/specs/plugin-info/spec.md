# Plugin info

## Purpose

Describe the identity, provider, capability, and RPC metadata exposed to plugin clients.

## Requirements

### Requirement: Advertise plugin identity and capabilities

The plugin SHALL report name `aws-ce`, its build version (defaulting to
`0.1.0` without release linker flags), the spec version of its compiled SDK, AWS as its
provider, and its supported capabilities and RPC metadata through
`GetPluginInfo`. The default version is covered by `TestGetPluginInfo` and
`TestGetPluginInfo_GRPC` in `internal/pricing/plugin_info_test.go`; the release
version is covered by `TestReleaseVersionInMetadataAndLogs` in
`cmd/plugin/version_test.go`.

#### Scenario: Plugin discovery

- **WHEN** a caller invokes `GetPluginInfo` through gRPC
- **THEN** the response identifies the plugin and advertises its supported capabilities and RPCs

### Requirement: Advertise contract commitments

The plugin SHALL advertise `PLUGIN_CAPABILITY_CONTRACT_COMMITMENTS` and list
`GetContractCommitments` in `supported_rpcs`.

#### Scenario: Plugin discovery

- **WHEN** a caller invokes `GetPluginInfo`
- **THEN** the capabilities include contract commitments and the RPC list includes `GetContractCommitments`
