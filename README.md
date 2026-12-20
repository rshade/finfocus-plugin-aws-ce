# FinFocus AWS Cost Explorer plugin

![FinFocus](assets/finfocus-logo-horizontal-light.svg#gh-light-mode-only)
![FinFocus](assets/finfocus-logo-horizontal-dark.svg#gh-dark-mode-only)

`finfocus-plugin-aws-ce` (plugin name `aws-ce`) retrieves **actual AWS costs** from
AWS Cost Explorer for [FinFocus](https://finfocus.dev/). It
implements the `finfocus-spec` v0.8.6 protocol over gRPC.

This plugin integrates [AWS Cost Explorer](https://aws.amazon.com/aws-cost-management/aws-cost-explorer/)
([documentation](https://docs.aws.amazon.com/cost-management/latest/userguide/ce-what-is.html))
and is a plugin for [FinFocus](https://finfocus.dev/), the Pulumi
cost CLI. See the [FinFocus docs page for this plugin](https://finfocus.dev/docs/plugins/aws-ce/).

## What it does

| Capability | Behavior |
| --- | --- |
| Actual costs | Account totals, per-service totals, and per-resource costs, as FOCUS 1.2 records when you pass a billing account |
| Projected costs | Month-to-date amortized cost plus the Cost Explorer forecast, for `aws:account` and `aws:service` |
| Budgets | Reads AWS Budgets and reports spend and health status |
| Recommendations | EC2 rightsizing, Savings Plans, reservation purchases, and cost anomalies that AWS already holds |
| Batch costs | Fans one request out over many resources and shares Cost Explorer queries between them |
| Type resolution | Translates Terraform resource types, including those in Pulumi HCL previews, into Pulumi types from the same table as aws-public |
| Spot comparison | Opt-in. Quotes the Spot price for an EC2 instance, with an on-demand rate and interruption score, and recommends moving target instances to Spot |
| Historical carbon | Opt-in. Monthly AWS emissions estimates by account, region, and service, with model provenance |

The plugin reads data only. It never creates budgets, purchases commitments, or
changes resources, and it doesn't calculate its own forecasts. Cost Explorer can't
forecast a single resource, so `GetProjectedCost` returns `InvalidArgument` for
anything other than an account or service.

## Quick start

You need Go 1.27.2 and an AWS identity with Cost Explorer read permission. See
[AWS permissions](docs/permissions.md) for the exact IAM policy.

```bash
git clone https://github.com/rshade/finfocus-plugin-aws-ce.git
cd finfocus-plugin-aws-ce
make build
make install-local
export AWS_PROFILE=default
export AWS_REGION=us-east-1
./bin/finfocus-plugin-aws-ce --port 0
```

Startup prints `PORT=<assigned-port>` to standard output, and the plugin writes
structured JSON logs to standard error. Stop it with Ctrl+C.

`make install-local` copies the binary to
`~/.finfocus/plugins/aws-ce/<manifest-version>/`. Set `FINFOCUS_HOME` to use
another registry. Each release publishes Linux, macOS, and Windows archives with
`checksums.txt`. There is no container image. For release installation, see the
[deployment guide](docs/deployment.md), and for a first query, the
[quick-start guide](docs/QUICKSTART.md).

## AWS permissions at a glance

Grant only the features you use. The [permissions reference](docs/permissions.md)
has the full least-privilege policy, role assumption, account settings, and network
requirements.

| Feature | IAM actions |
| --- | --- |
| Account and service costs | `ce:GetCostAndUsage`, `ce:GetDimensionValues` |
| Resource costs | `ce:GetCostAndUsageWithResources`, `ce:GetDimensionValues` |
| Projected costs | `ce:GetCostForecast`, `ce:GetCostAndUsage` |
| Spot comparison and Spot recommendations | `ec2:DescribeSpotPriceHistory`, `pricing:GetProducts` |
| Budgets | `budgets:ViewBudget` |
| Contract commitments | `savingsplans:DescribeSavingsPlans` |
| Anomalies | `ce:GetAnomalies` |
| Rightsizing | `ce:GetRightsizingRecommendation` |
| Savings Plans recommendations | `ce:GetSavingsPlansPurchaseRecommendation` |
| Reservation recommendations | `ce:GetReservationPurchaseRecommendation` |
| Historical carbon reports | `sustainability:GetEstimatedCarbonEmissions` |
| Assume a host-supplied role | `sts:AssumeRole` |

Some features also need a setting in the AWS management account:

- **Resource costs** need resource-level data at daily granularity. It covers the
  last 14 days. An EC2 instance's root volume also needs `EC2 - Other` selected, or
  all services.
- **Rightsizing** must be enabled in Cost Management preferences.
- **Savings Plans recommendations** must already exist in AWS. The plugin never asks
  AWS to generate them.

## Configuration

A request with no host-supplied credentials uses the AWS SDK default credential
chain: profiles, environment variables, SSO, and workload credentials. Set
`AWS_REGION` or a profile region. Cost Explorer is a global service, so the region
doesn't choose a billing dataset.

The plugin reads these settings. Variables are optional. See the
[configuration reference](docs/configuration.md) for formats, limits, and
interactions.

| Variable | Purpose | Default |
| --- | --- | --- |
| `FINFOCUS_PLUGIN_PORT` | TCP port, unless `--port` overrides it | Automatic |
| `FINFOCUS_LOG_LEVEL` | `trace`, `debug`, `info`, `warn`, `error`, `fatal`, `panic` | `info` |
| `FINFOCUS_LOG_FILE` | Absolute log path. Unset uses standard error | Unset |
| `FINFOCUS_LOG_FILE_PERMISSIONS` | Octal creation mode for a new log file | `0644` |
| `FINFOCUS_AWS_CE_MAX_BATCH_SIZE` | Largest batch, 1 to 1000 | `100` |
| `FINFOCUS_AWS_CE_BATCH_WORKERS` | Concurrent batch workers, 1 to 50 | `50` |
| `FINFOCUS_AWS_CE_BATCH_WINDOW_MS` | How long resource lookups wait to share one query. `0` queries each alone | `50` |
| `FINFOCUS_AWS_CE_MAX_REQUESTS_PER_MINUTE` | Cost Explorer, Budgets, and Savings Plans request budget per minute | Unlimited |
| `FINFOCUS_AWS_CE_MAX_WAIT_SECONDS` | Longest a request queues for the budget or a throttle cooldown. `0` fails at once | `90` |
| `FINFOCUS_AWS_CARBON_ENABLED` | Enable historical aggregate emissions discovery; restart to apply | `false` |
| `FINFOCUS_AWS_CE_SPOT_COMPARISON` | `true` answers EC2 instance projections with a Spot quote and adds move-to-Spot recommendations for target instances | `false` |
| `FINFOCUS_AWS_ACCOUNT_ID` | Account for Budgets and the billing account of commitment rows. Empty uses STS `GetCallerIdentity` | Empty |
| `FINFOCUS_HEALTH_ENDPOINT` | Serve `/healthz` on the plugin port. Also turns on Connect | `false` |
| `FINFOCUS_WEB_ENABLED` | Serve Connect and gRPC-Web beside gRPC | `false` |
| `FINFOCUS_CORS_ALLOWED_ORIGINS` | Comma-separated browser origins. Empty allows none | Empty |
| `FINFOCUS_CORS_ALLOW_CREDENTIALS` | Allow credentialed cross-origin requests | `false` |
| `FINFOCUS_CORS_ALLOWED_HEADERS` | Comma-separated allowed request headers | SDK default |

Invalid values stop startup and name the setting. `GetPluginInfo` advertises these
settings to the host.

The host can also supply `access_key_id`, `secret_access_key`, an optional
`session_token`, and an optional `role_arn` for each request. Invalid sets return
`InvalidArgument` with `ERROR_CODE_INVALID_CREDENTIALS`, and never fall back to
process credentials. See [AWS credentials](docs/CREDENTIALS.md).

## Spot comparison

The Spot comparison is off by default. With `FINFOCUS_AWS_CE_SPOT_COMPARISON=true`,
`GetProjectedCost` for an EC2 instance with an instance type and either an availability
zone or a region returns the current Spot price, with the on-demand rate and an interruption
score. A target with a zone is priced in that zone. A target with only a region is priced at
the median of the latest Spot price in each zone of the region, and its response says so.
With it off, the same request returns `InvalidArgument`, and FinFocus core falls back
to the next plugin, such as `aws-public`, which prices the instance at its on-demand
rate.

The same switch makes `GetRecommendations` return a move-to-Spot recommendation for
each EC2 target resource that has an instance type and an availability zone or a region. It is
a computed recommendation, labeled with the source `aws-spot-pricing`, with savings,
`pricing_category` `DYNAMIC`, and an interruption risk score. See
[Spot recommendations](docs/recommendations.md#spot-recommendations).

### Spot eligibility

An EC2 target is eligible for the Spot comparison and for the move-to-Spot recommendation
when all of these hold:

- `FINFOCUS_AWS_CE_SPOT_COMPARISON` is `true`.
- The resource type is `ec2`, `aws:ec2`, or contains `ec2/instance`.
- It has an instance type, read from `attributes.instanceType`, then `sku`, then the
  `instanceType` tag.
- It has a region, or an availability zone. The region is the resource's `region`. The zone is
  read from `attributes.availabilityZone` or `attributes.availability_zone`, then the matching tag.
- The operating system is Linux (the default), Windows, RHEL, or SUSE.

A target with a zone uses that zone. A target with only a region uses the region-level median,
described in [Spot recommendations](docs/recommendations.md#region-level-quotes). Most Pulumi
programs place instances through `subnetId` and never set the zone, so the region-level
quote covers them. Each skipped EC2 target logs its reason at debug level.

Leave it off when another plugin prices your instances. FinFocus core uses the first
plugin that answers a projected-cost request, and at equal priority it asks `aws-ce`
before `aws-public`. With the comparison on, a Spot price can replace the on-demand
list price in a stack total, and cost drift then reads a false difference. Turn it
on for a run that asks what Spot would cost, ideally with routing that sends only
those requests here. This example comes from the FinFocus core documentation and
hasn't run against this plugin:

```yaml
routing:
  plugins:
    - name: aws-public
      features: [ProjectedCosts]
      priority: 20
    - name: aws-ce
      features: [ActualCosts, Recommendations]
      priority: 10
```

The comparison also fetches the public Spot Instance Advisor feed over HTTPS. See
[network access](docs/permissions.md#network-access).

## Historical carbon reporting

Enable reporting with `export FINFOCUS_AWS_CARBON_ENABLED=true`, or use FinFocus
plugin configuration:

```yaml
plugins:
  aws-ce:
    carbon_enabled: true
```

The setting defaults to `false` and requires a process restart. Enabling it adds
`HISTORICAL_CARBON` and `GetCarbonEmissions` discovery without AWS access. It is
separate from projected carbon estimates. Explicit reports retrieve monthly
account/region/service estimates from the AWS Sustainability API and require
`sustainability:GetEstimatedCarbonEmissions`. Ordinary monetary requests make no
Sustainability calls, including when the setting is enabled.

With the companion FinFocus core and SDK changes installed:

```sh
finfocus carbon actual --start 2026-08-01 --end 2026-09-01 --output json
```

Reports preserve accounting method, emissions scope, original month, AWS model
version and source. Missing data is not zero, and aggregate totals are never
assigned to individual resources. See [historical carbon reporting](docs/carbon.md)
for permissions, publication timing and release coordination, and the
[configuration reference](docs/configuration.md#historical-aggregate-emissions-opt-in)
for accepted values and disabled behavior.

## Things to know about the data

- **Billing delay.** Cost Explorer data lags by 24 hours or longer, and
  resource-level data by up to 48 hours. Missing data returns an explicit error, not
  a zero cost.
- **Query range.** Account and service queries cover the last 14 months. Resource
  queries use the last 14 days of billing data and estimate earlier days at the
  average charge per completed billed date in the request. See [actual costs](docs/api.md#getactualcost).
- **Cost.** Each Cost Explorer request costs $0.01. A query with no cache hit needs
  at least two commitment-discovery requests and one cost request. Set
  `FINFOCUS_AWS_CE_MAX_REQUESTS_PER_MINUTE` to bound spend.
- **Caching.** Results are cached in memory for each plugin process. Recent or
  estimated results expire after 15 minutes, and closed history after 24 hours.
  Requests with host-supplied credentials bypass the cache.
- **FOCUS.** Pass `billing_account_id` to receive FOCUS records. The plugin copies
  that value verbatim and never invents an account.
- **Tags.** The plugin ignores `GetActualCostRequest.tags`.

## Documentation

| Guide | Contents |
| --- | --- |
| [Quick start](docs/QUICKSTART.md) | Build, authenticate, and run a first query |
| [Deployment guide](docs/deployment.md) | Source and release installation, verification, and troubleshooting |
| [AWS permissions](docs/permissions.md) | IAM policy, role assumption, account settings, and network access |
| [AWS credentials](docs/CREDENTIALS.md) | Credential chain, host-supplied credentials, and error mapping |
| [Configuration reference](docs/configuration.md) | Environment variables, flags, limits, and cache behavior |
| [API reference](docs/api.md) | Request fields, query scopes, responses, and errors |
| [Recommendations](docs/recommendations.md) | Sources, filters, parameters, pagination, and failure semantics |
| [Live AWS verification](docs/AWS-VERIFICATION.md) | Opt-in checks against a real account |
| [Contributing](CONTRIBUTING.md) | Development setup, code style, and the pull request process |

## Development

```bash
make develop
make test
make test-integration
make lint
make vuln
```

`make test-integration` launches plugin processes against local fake Cost Explorer
endpoints. Ordinary tests never query live AWS. To run the real FinFocus core test
and the official SDK conformance suite:

```bash
make core-install
make e2e
make conformance
```

`make core-install` builds the pinned core revision. Override `FINFOCUS_CORE_VERSION`
to build another revision, or set `FINFOCUS_CORE_BINARY` to an existing executable.
See the [contributor guide](CONTRIBUTING.md) for the rest.

## License and support

Licensed under [Apache 2.0](LICENSE). Report problems in the
[issue tracker](https://github.com/rshade/finfocus-plugin-aws-ce/issues).
