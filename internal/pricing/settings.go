package pricing

import (
	"strconv"

	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
)

const (
	// CarbonEnabledEnv opts in to historical aggregate emissions reporting.
	CarbonEnabledEnv = "FINFOCUS_AWS_CARBON_ENABLED"
	BatchSizeEnv     = "FINFOCUS_AWS_CE_MAX_BATCH_SIZE"
	BatchWorkersEnv  = "FINFOCUS_AWS_CE_BATCH_WORKERS"

	// DefaultBatchWorkers is the SDK maximum, so a whole batch reaches the
	// resource batcher together and shares Cost Explorer queries.
	DefaultBatchWorkers = pluginsdk.MaxBatchWorkers

	// HealthEndpointEnv enables the SDK /healthz endpoint. The SDK serves it on
	// the plugin listener, and only while Connect is enabled.
	HealthEndpointEnv = "FINFOCUS_HEALTH_ENDPOINT"
	// SpotComparisonEnv opts in to Spot quotes from GetProjectedCost and move-to-Spot GetRecommendations rows.
	SpotComparisonEnv = "FINFOCUS_AWS_CE_SPOT_COMPARISON"
	// CommitmentTermsEnv selects the AWS recommendation terms to query.
	CommitmentTermsEnv = "FINFOCUS_AWS_CE_COMMITMENT_TERMS"
	// CommitmentPaymentOptionsEnv selects the AWS recommendation payment options to query.
	CommitmentPaymentOptionsEnv = "FINFOCUS_AWS_CE_COMMITMENT_PAYMENT_OPTIONS"
	// WebEnabledEnv serves Connect, gRPC-Web, and gRPC on the plugin listener.
	WebEnabledEnv = "FINFOCUS_WEB_ENABLED"
	// CORSAllowedOriginsEnv is a comma-separated origin list. Empty disables CORS.
	CORSAllowedOriginsEnv = "FINFOCUS_CORS_ALLOWED_ORIGINS"
	// CORSAllowCredentialsEnv allows credentialed cross-origin requests.
	CORSAllowCredentialsEnv = "FINFOCUS_CORS_ALLOW_CREDENTIALS"
	// CORSAllowedHeadersEnv is a comma-separated Access-Control-Allow-Headers list.
	// Empty leaves the SDK default headers in place.
	CORSAllowedHeadersEnv = "FINFOCUS_CORS_ALLOWED_HEADERS"
)

// pluginSettings lists the environment variables this plugin reads. AWS
// credential chain variables stay out: the AWS SDK owns them and some are secret.
func pluginSettings() []*pbc.PluginSetting {
	return []*pbc.PluginSetting{
		{Key: "carbon_enabled", Env: CarbonEnabledEnv, Type: pbc.PluginSettingType_PLUGIN_SETTING_TYPE_BOOL, DefaultValue: "false", Description: "Enable historical aggregate AWS emissions reporting through GetCarbonEmissions. Requires a process restart."},
		{
			Key: "commitment_terms", Env: CommitmentTermsEnv, Type: pbc.PluginSettingType_PLUGIN_SETTING_TYPE_STRING,
			DefaultValue: "1y", Description: "Comma-separated commitment recommendation terms: 1y and 3y. Requires a process restart.",
		},
		{
			Key: "commitment_payment_options", Env: CommitmentPaymentOptionsEnv, Type: pbc.PluginSettingType_PLUGIN_SETTING_TYPE_STRING,
			DefaultValue: "NO_UPFRONT", Description: "Comma-separated payment options: NO_UPFRONT, PARTIAL_UPFRONT, ALL_UPFRONT. Requires a process restart.",
		},
		{
			Key:         "plugin_port",
			Env:         "FINFOCUS_PLUGIN_PORT",
			Type:        pbc.PluginSettingType_PLUGIN_SETTING_TYPE_INT,
			Description: "TCP port for the gRPC server. The --port flag takes precedence.",
		},
		{
			Key:          "log_level",
			Env:          "FINFOCUS_LOG_LEVEL",
			Type:         pbc.PluginSettingType_PLUGIN_SETTING_TYPE_ENUM,
			DefaultValue: "info",
			EnumValues:   []string{"trace", "debug", "info", "warn", "error", "fatal", "panic"},
			Description:  "Minimum level for structured logs.",
		},
		{
			Key:         "log_file",
			Env:         "FINFOCUS_LOG_FILE",
			Type:        pbc.PluginSettingType_PLUGIN_SETTING_TYPE_STRING,
			Description: "Absolute path of a log file. Unset writes logs to standard error.",
		},
		{
			Key:          "max_batch_size",
			Env:          BatchSizeEnv,
			Type:         pbc.PluginSettingType_PLUGIN_SETTING_TYPE_INT,
			DefaultValue: strconv.Itoa(pluginsdk.DefaultMaxBatchSize),
			Description:  "Largest BatchCost request, from 1 to " + strconv.Itoa(pluginsdk.MaxBatchSize) + ".",
		},
		{
			Key:          "batch_workers",
			Env:          BatchWorkersEnv,
			Type:         pbc.PluginSettingType_PLUGIN_SETTING_TYPE_INT,
			DefaultValue: strconv.Itoa(DefaultBatchWorkers),
			Description:  "Concurrent BatchCost workers, from 1 to " + strconv.Itoa(pluginsdk.MaxBatchWorkers) + ".",
		},
		{
			Key:         "max_requests_per_minute",
			Env:         maxRequestsEnv,
			Type:        pbc.PluginSettingType_PLUGIN_SETTING_TYPE_INT,
			Description: "AWS request attempt budget per minute, including historical carbon reports. Cost Explorer pages cost $0.01. Unset or 0 means no limit.",
		},
		{
			Key:          "spot_comparison",
			Env:          SpotComparisonEnv,
			Type:         pbc.PluginSettingType_PLUGIN_SETTING_TYPE_BOOL,
			DefaultValue: "false",
			Description:  "Answer GetProjectedCost for an EC2 instance with a type and a zone with a Spot quote, and add a move-to-Spot recommendation to GetRecommendations for each such target resource. A Spot quote is not the on-demand price, so leave this off when another plugin prices instances.",
		},
		{
			Key:          "health_endpoint",
			Env:          HealthEndpointEnv,
			Type:         pbc.PluginSettingType_PLUGIN_SETTING_TYPE_BOOL,
			DefaultValue: "false",
			Description:  "Serve SDK /healthz on the plugin listener. Enabling it also enables Connect, because the SDK mounts /healthz only in that mode. Connect does not propagate the gRPC trace header. There is no separate health port.",
		},
		{
			Key:          "web_enabled",
			Env:          WebEnabledEnv,
			Type:         pbc.PluginSettingType_PLUGIN_SETTING_TYPE_BOOL,
			DefaultValue: "false",
			Description:  "Serve Connect and gRPC-Web beside gRPC. Also turns on when the health endpoint is enabled.",
		},
		{
			Key:         "cors_allowed_origins",
			Env:         CORSAllowedOriginsEnv,
			Type:        pbc.PluginSettingType_PLUGIN_SETTING_TYPE_STRING,
			Description: "Comma-separated browser origins for CORS. Empty allows none. Never combine * with credentials.",
		},
		{
			Key:          "cors_allow_credentials",
			Env:          CORSAllowCredentialsEnv,
			Type:         pbc.PluginSettingType_PLUGIN_SETTING_TYPE_BOOL,
			DefaultValue: "false",
			Description:  "Allow cookies and authorization headers on cross-origin requests. Requires explicit origins.",
		},
		{
			Key:         "cors_allowed_headers",
			Env:         CORSAllowedHeadersEnv,
			Type:        pbc.PluginSettingType_PLUGIN_SETTING_TYPE_STRING,
			Description: "Comma-separated Access-Control-Allow-Headers values. Empty uses the SDK Connect header set.",
		},
		{
			Key:         "aws_account_id",
			Env:         AccountIDEnv,
			Type:        pbc.PluginSettingType_PLUGIN_SETTING_TYPE_STRING,
			Description: "AWS account for Budgets, and the billing account of commitment rows when the request sends none. Empty uses STS GetCallerIdentity.",
		},
	}
}
