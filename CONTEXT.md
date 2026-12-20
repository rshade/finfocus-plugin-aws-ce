# Architectural context

## Change process

Current tested behavior lives in `openspec/specs/`. For behavior changes,
propose an OpenSpec change, apply it, verify it, and archive it. The `specs/`
and `.specify/` directories are frozen Spec Kit history. Do not add new work to
them.

The still-applicable development rules from the historical constitution are:
keep code focused and explicit, handle errors, document exported Go symbols,
write unit tests for new functionality, test gRPC paths where applicable, mock
AWS clients in unit tests, keep stdout reserved for the port announcement, and
run `make test` and `make lint` before committing.

## Core architectural identity

**Lightweight gRPC plugin and adapter**
This project is a stateless provider plugin for the FinFocus engine. It acts as a translation layer between the `finfocus-core` gRPC client and the external AWS Cost Explorer API.

The plugin operates as a worker node in a plugin architecture. It doesn't provide a standalone app, command-line tool, or dashboard.

## Technical boundaries

To prevent scope creep and architectural drift, this project adheres to the following boundaries:

1. **No financial modeling:** the plugin doesn't invent forecasting algorithms, amortizations, or cost models. If AWS provides the number, for example through `GetCostForecast`, the plugin uses it. The plugin performs basic arithmetic, such as currency conversion or summing, only when necessary to fit the FOCUS 1.2 schema.
2. **No resource management:** the plugin only reads billing data. It never creates, modifies, or deletes AWS resources such as EC2 instances or S3 buckets.
3. **No durable state:** the plugin doesn't own a database. It uses a transient file-based cache to reduce API costs and latency. Restarting the plugin at any time must cause no data loss.
4. **No user interface:** the project doesn't render HTML, charts, or command-line tables. It returns raw structured data as Protocol Buffers or Go structs to the core engine.

## Data source of truth

* **Actual costs:** AWS Cost Explorer API supplies `GetCostAndUsage` for service totals and `GetCostAndUsageWithResources` for EC2 instances.
* **Forecasts:** planned support uses AWS Cost Explorer API `GetCostForecast`. v0.1.0 serves actual costs only.
* **Budgets:** planned support uses AWS Budgets API.
* **Metadata:** Cost Explorer and the caller supply values. AWS Tags and Organizations integration remains unimplemented.

**Responsibility:** AWS owns billing data accuracy. The plugin owns the accuracy of the **translation** to the FOCUS 1.2 standard.

## Interaction model

* **Inbound:** a gRPC server listens on localhost at a port the core assigns.
* **Outbound:** AWS SDK for Go v2 authenticates through standard AWS credential chains.
* **Data format:** the plugin returns Protocol Buffers that comply with `finfocus-spec`, derived from FOCUS 1.2.

## Implementation status

### Implemented features

| Remote procedure call | Status | AWS API |
|-----|--------|---------|
| `GetActualCost` | ✅ Offline protocol/contract verified | `GetCostAndUsage`, `GetCostAndUsageWithResources` |
| `GetProjectedCost` | ✅ Proxies AWS values | Month-to-date `GetCostAndUsage` plus `GetCostForecast` to the end of the Coordinated Universal Time month, for `aws:account` and `aws:service` only |

### SDK compliance for v0.7.12

The plugin uses standardized SDK helpers:

* `pluginsdk.NewLogWriter()` / `NewPluginLogger()` - Structured logging
* `pluginsdk.LogOperation()` - Operation timing
* `pluginsdk.ValidateActualCostRequest()` - Input validation
* `pluginsdk.RequestedCapability()` - Reads the capability a `Supports` request asks about
* `pluginsdk.ParsePortFlag()` / `GetPort()` - Configuration
* `pluginsdk.Serve()` - gRPC server startup
* `GetPluginInfoResponse.settings` - Advertises the environment variables the plugin reads in `internal/pricing/settings.go`

### Available extension points

1. **New AWS cost operations** - The `CostExplorerAPI` interface supports additional methods
2. **Additional cost dimensions** - Grouping by `SERVICE`, `USAGE_TYPE`, or tags
3. **Filter expressions** - Cost Explorer query filters
4. **Cache configuration** - Time to live and storage location customization

### Future work and current limits

The v0.7.12 SDK already provides budgets and recommendations interfaces and
FOCUS commitment fields. Those features need plugin implementations and
verification. Their presence isn't evidence of a protocol gap. Anomaly
mapping requires separate design work outside this release.

`GetRecommendations` proxies AWS Cost Explorer output, with one computed
exception. With `FINFOCUS_AWS_CE_SPOT_COMPARISON=true`, it adds a move-to-Spot
recommendation for each EC2 target resource, built from live Spot and on-demand
prices. Its source is `aws-spot-pricing`, its `pricing_category` is `DYNAMIC`, and
a risk score of 0.0 means unknown. See [Spot recommendations](docs/recommendations.md#spot-recommendations).

The caller must supply `billing_account_id` for FOCUS output. Without it,
the plugin returns actual costs with no FOCUS record. Credential keys are plugin
conventions documented in [AWS credentials](docs/CREDENTIALS.md). Resource
queries need account opt-in. Billing data covers 14 days and can lag 24 to 48 hours.
Earlier dates use the average charge per completed billed date in the request.
Pulumi Environments, Secrets, and Configuration supplied an AWS identity for
live checks. After the owner granted Cost Explorer read permission, the plugin
matched nine live service totals for 2026-09-27 through 2026-10-04.
The comparison included exact decimals and period metadata.
The initial denied query also verified `PermissionDenied` mapping. Resource-level
and FinFocus core E2E verification remain separate. See [AWS verification](docs/AWS-VERIFICATION.md).

## Verification checklist

When adding new features, verify:

1. ✅ Does it only read data from AWS, without writes?
2. ✅ Does it avoid local calculations and pass through AWS values?
3. ✅ Does it use SDK helpers for logging and validation?
4. ✅ Does it map to an existing AWS API without inventing data?
5. ✅ Does it comply with FOCUS schema requirements?
