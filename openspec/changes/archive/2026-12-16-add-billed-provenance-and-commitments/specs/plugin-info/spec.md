## ADDED Requirements

### Requirement: Advertise contract commitments

The plugin SHALL advertise `PLUGIN_CAPABILITY_CONTRACT_COMMITMENTS` and list
`GetContractCommitments` in `supported_rpcs`.

#### Scenario: Plugin discovery

- **WHEN** a caller invokes `GetPluginInfo`
- **THEN** the capabilities include contract commitments and the RPC list includes `GetContractCommitments`
