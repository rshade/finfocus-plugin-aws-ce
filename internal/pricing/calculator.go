// Package pricing implements the FinFocus plugin interface for AWS Cost Explorer.
package pricing

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/version"
	"github.com/rshade/finfocus-plugin-aws-public/pkg/typeregistry"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Calculator implements the FinFocus plugin interface for AWS Cost Explorer.
type Calculator struct {
	carbonEnabled bool
	openCarbon    func(context.Context, client.Config) (carbonReader, error)
	carbonKey     string
	*pluginsdk.BasePlugin
	ceClient      *client.Client
	cache         *CacheManager
	cacheScope    string
	logger        zerolog.Logger
	clientMu      sync.Mutex
	clientInitErr error
	clientRetryAt time.Time
	// openClient constructs a client. Nil uses client.NewClient.
	// Only the default credential-chain client is retained on ceClient.
	openClient func(context.Context, client.Config) (*client.Client, error)
	// maxRequestsPerMinute is the Cost Explorer page budget. Zero means no limit.
	maxRequestsPerMinute int
	// maxWait is how long a request may queue behind the budget. Zero refuses at once.
	maxWait   time.Duration
	pacerOnce sync.Once
	pacer     *client.Pacer
	// batcher joins resource cost lookups that arrive together. Nil queries each alone.
	batcher *resourceBatcher
	// typeRegistry is aws-public's Terraform-to-Pulumi table, shared so both
	// plugins resolve a type the same way.
	typeRegistry *pluginsdk.TypeRegistry
	// budgets overrides the AWS Budgets client. Nil builds one on demand.
	budgets budgetLister
	// savingsPlans overrides the Savings Plans client. Nil builds one on demand.
	savingsPlans savingsPlanLister
	// accountID overrides STS when FINFOCUS_AWS_ACCOUNT_ID is empty.
	accountID func(context.Context) (string, error)
	// spotComparison answers EC2 instance projections with a Spot quote.
	// SpotComparisonEnv turns it on. It is off by default.
	spotComparison bool
	// commitmentOffers is fixed at startup and shared by the commitment sources.
	commitmentOffers []commitmentOffer
	// now overrides the wall clock. Nil uses time.Now.
	now func() time.Time
	// spotQuote, onDemandQuote, and spotRisk override the live Spot comparison.
	// Nil uses the Cost Explorer client's EC2 and Price List calls, and the public advisor feed.
	spotQuote     spotHourly
	onDemandQuote onDemandHourly
	spotRisk      interruptionLookup
}

var (
	_ pluginsdk.SupportsProvider             = (*Calculator)(nil)
	_ pluginsdk.PluginInfoProvider           = (*Calculator)(nil)
	_ pluginsdk.PerRequestCredentialConsumer = (*Calculator)(nil)
	_ pluginsdk.RecommendationsProvider      = (*Calculator)(nil)
	_ pluginsdk.HistoricalCarbonProvider     = (*Calculator)(nil)
	_ pluginsdk.BudgetsProvider              = (*Calculator)(nil)
	_ pluginsdk.ContractCommitmentProvider   = (*Calculator)(nil)
)

// PluginName is the plugin's install name. Use it wherever the plugin states its name.
const PluginName = "aws-ce"

// rootVolumeSource marks actual-cost rows fetched for an EC2 instance's root EBS volume.
const rootVolumeSource = PluginName + ":root-volume"

const supportedRPCs = "GetActualCost,GetProjectedCost,GetBudgets,GetRecommendations,Supports,GetPluginInfo,BatchCost,ResolveResourceTypes,GetContractCommitments"

// CalculatorOption configures a calculator before requests are served.
type CalculatorOption func(*Calculator)

// WithCarbonEnabled enables historical aggregate emissions reporting.
// The caller must validate environment configuration before constructing the calculator.
func WithCarbonEnabled(enabled bool) CalculatorOption {
	return func(c *Calculator) { c.carbonEnabled = enabled }
}

// NewCalculator creates a new AWS Cost Explorer cost calculator plugin.
func NewCalculator(options ...CalculatorOption) *Calculator {
	base := pluginsdk.NewBasePlugin(PluginName)

	// Configure supported providers
	providers := []string{"aws"}
	for _, provider := range providers {
		base.Matcher().AddProvider(provider)
	}

	// Initialize cache with default settings
	cm := newMemoryCacheManager(24 * time.Hour)

	// Configure logger with component field
	logger := log.With().Str("component", "finfocus-plugin-aws-ce").Logger()

	calc := &Calculator{
		BasePlugin:           base,
		carbonKey:            rand.Text(),
		ceClient:             nil, // Will be initialized lazily
		cache:                cm,
		cacheScope:           rand.Text(),
		logger:               logger,
		maxRequestsPerMinute: maxRequestsPerMinuteFromEnv(),
		spotComparison:       spotComparisonFromEnv(),
		commitmentOffers:     []commitmentOffer{defaultCommitmentOffer()},
		maxWait:              maxWaitFromEnv(),
		batcher:              newResourceBatcher(batchWindowFromEnv()),
		typeRegistry:         typeregistry.New(),
	}
	for _, option := range options {
		option(calc)
	}
	return calc
}

// traceLogger attaches the context trace id once. WithTrace on the returned
// logger writes trace_id a second time, so a request must not call it again.
func (c *Calculator) traceLogger(ctx context.Context) zerolog.Logger {
	return pluginsdk.WithTrace(ctx, c.logger)
}

// GetPluginInfo returns discovery metadata for this plugin.
// Capabilities list costs, forecasts, budgets, recommendations, and batch costs. Leaving the list
// empty would let the server infer every method the type has.
func (c *Calculator) GetPluginInfo(ctx context.Context, _ *pbc.GetPluginInfoRequest) (*pbc.GetPluginInfoResponse, error) {
	logger := c.traceLogger(ctx)
	done := pluginsdk.LogOperation(logger, "GetPluginInfo")
	defer done()

	response := &pbc.GetPluginInfoResponse{
		Name:        PluginName,
		Version:     version.Version,
		SpecVersion: pluginsdk.SpecVersion,
		Providers:   []string{"aws"},
		Metadata: map[string]string{
			"supported_rpcs": supportedRPCs,
		},
		Capabilities: []pbc.PluginCapability{
			pbc.PluginCapability_PLUGIN_CAPABILITY_ACTUAL_COSTS,
			pbc.PluginCapability_PLUGIN_CAPABILITY_PROJECTED_COSTS,
			pbc.PluginCapability_PLUGIN_CAPABILITY_BUDGETS,
			pbc.PluginCapability_PLUGIN_CAPABILITY_RECOMMENDATIONS,
			pbc.PluginCapability_PLUGIN_CAPABILITY_BATCH_COST,
			pbc.PluginCapability_PLUGIN_CAPABILITY_RESOLVE_RESOURCE_TYPES,
			pbc.PluginCapability_PLUGIN_CAPABILITY_CONTRACT_COMMITMENTS,
		},
		Settings: pluginSettings(),
	}
	if c.carbonEnabled {
		response.Capabilities = append(response.Capabilities, pbc.PluginCapability_PLUGIN_CAPABILITY_HISTORICAL_CARBON)
		response.Metadata["supported_rpcs"] += ",GetCarbonEmissions"
	}
	return response, nil
}

// NewCalculatorWithClient creates a calculator with a pre-configured client.
func NewCalculatorWithClient(ceClient *client.Client) *Calculator {
	calc := NewCalculator()
	calc.ceClient = ceClient
	return calc
}

// Supports reports whether Cost Explorer can answer for the resource.
// An unsupported provider or an unusable resource returns Supported false and a
// reason, never a Go error. Server.Supports replaces plugin errors with
// codes.Internal, which would hide that reason. Explicit capabilities prevent
// SDK interface inference from advertising unimplemented RPCs. Region is not checked.
func (c *Calculator) Supports(ctx context.Context, req *pbc.SupportsRequest) (*pbc.SupportsResponse, error) {
	logger := c.traceLogger(ctx)
	done := pluginsdk.LogOperation(logger, "Supports")
	defer done()
	response := &pbc.SupportsResponse{CapabilitiesEnum: []pbc.PluginCapability{
		pbc.PluginCapability_PLUGIN_CAPABILITY_ACTUAL_COSTS,
		pbc.PluginCapability_PLUGIN_CAPABILITY_PROJECTED_COSTS,
		pbc.PluginCapability_PLUGIN_CAPABILITY_BUDGETS,
		pbc.PluginCapability_PLUGIN_CAPABILITY_RECOMMENDATIONS,
	}}
	resource := req.GetResource()
	switch {
	case resource == nil:
		response.Reason = invalidResourceReason("resource descriptor is required")
	case resource.GetProvider() != "aws":
		response.Reason = fmt.Sprintf("provider %q is not supported; aws-ce only supports provider \"aws\"", resource.GetProvider())
	case resource.GetId() == "" && resource.GetArn() == "":
		response.Supported, response.Reason = supportsByResourceType(resource.GetResourceType())
	default:
		plan, err := c.planCostQuery(logger, &pbc.GetActualCostRequest{Resource: resource})
		if err != nil {
			response.Reason = invalidResourceReason(status.Convert(err).Message())
		} else {
			response.Supported = true
			if plan.resourceLevel {
				response.Reason = resourceLevelReason(plan)
			}
		}
	}
	// The type-only answer must stay true for actual costs. A host that names
	// PROJECTED_COSTS gets the GetProjectedCost answer instead.
	if response.Supported && pluginsdk.RequestedCapability(req) == pbc.PluginCapability_PLUGIN_CAPABILITY_PROJECTED_COSTS {
		response.Supported, response.Reason = c.projectedSupport(resource)
	}
	return response, nil
}

// projectedSupport reports whether GetProjectedCost can price resource. It applies
// the same checks GetProjectedCost makes before any AWS call, so a decline here is
// a request that would otherwise fail with InvalidArgument.
func (c *Calculator) projectedSupport(resource *pbc.ResourceDescriptor) (bool, string) {
	spot := c.spotComparison && wantsSpotComparison(resource)
	if !spot && !forecastScopeSupported(resource) {
		if !isEC2Instance(resource.GetResourceType()) {
			return false, "projected cost is available for aws:service and aws:account only; Cost Explorer cannot forecast a single resource"
		}
		if !c.spotComparison {
			return false, "projected cost for an EC2 instance is a Spot comparison, which needs " + SpotComparisonEnv + "=true"
		}
		return false, "no Spot comparison for this EC2 instance: " + spotIneligibleReason(resource)
	}
	if err := pluginsdk.ValidateProjectedCostRequest(&pbc.GetProjectedCostRequest{Resource: resource}); err != nil {
		return false, invalidResourceReason(err.Error())
	}
	if spot {
		if _, err := parseSpotQuery(resource); err != nil {
			return false, "no Spot comparison for this EC2 instance: " + status.Convert(err).Message()
		}
	}
	return true, ""
}

const pulumiEC2InstanceType = "aws:ec2/instance:Instance"

// supportsByResourceType answers for hosts that ask before they know a cloud
// id. The engine's Supports call carries the Pulumi type but no id or ARN, so
// the type alone decides. GetActualCost still needs an EC2 instance id.
func supportsByResourceType(resourceType string) (bool, string) {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case "":
		return false, invalidResourceReason("resource type is required when no id or ARN is sent")
	case "aws:account", "aws:service":
		return true, ""
	case strings.ToLower(pulumiEC2InstanceType):
		return true, "EC2 resource costs require Cost Explorer resource-level opt-in, an instance id, and have 14 days of billing history"
	default:
		return true, fmt.Sprintf("resource-level cost for %s is unverified, requires Cost Explorer resource-level opt-in, and has 14 days of billing history", resourceType)
	}
}

func resourceLevelReason(plan costQueryPlan) string {
	if plan.unverified {
		return fmt.Sprintf("resource-level cost for %s is unverified, requires Cost Explorer resource-level opt-in, and has 14 days of billing history", plan.serviceName)
	}
	return "EC2 resource costs require Cost Explorer resource-level opt-in and have 14 days of billing history"
}

func invalidResourceReason(detail string) string {
	return pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE.String() + ": " + detail
}

// initClient initializes the Cost Explorer client if not already done.
func (c *Calculator) initClient(ctx context.Context, logger zerolog.Logger) error {
	c.clientMu.Lock()
	defer c.clientMu.Unlock()
	if c.ceClient != nil {
		return nil
	}
	if c.clientInitErr != nil && time.Now().Before(c.clientRetryAt) {
		return c.clientInitErr
	}
	open := c.openClient
	if open == nil {
		open = client.NewClient
	}
	ceClient, err := open(ctx, client.Config{})
	if err != nil {
		logger.Error().Msg("Failed to initialize Cost Explorer client")
		c.clientInitErr = fmt.Errorf("initializing Cost Explorer client: %w", err)
		c.clientRetryAt = time.Now().Add(time.Second)
		return c.clientInitErr
	}
	c.ceClient = ceClient
	c.clientInitErr = nil
	return nil
}

// GetProjectedCost proxies AWS Cost Explorer GetCostForecast for an account or
// a service. An EC2 instance with an instance type and a zone or region is
// a Spot comparison instead: DescribeSpotPriceHistory for that zone, or the
// region-level median when only a region is set, and the Price List on-demand
// rate on the same monthly basis. Cost Explorer cannot
// forecast any other single resource, so it is declined rather than priced at a
// service or account total.
// CostPerMonth is the projected total for the current UTC calendar month: the
// AmortizedCost already billed before today plus the Cost Explorer forecast from
// today to the last day of the month. The prediction interval comes from AWS
// and is shifted by the month-to-date actuals.
func (c *Calculator) GetProjectedCost(ctx context.Context, req *pbc.GetProjectedCostRequest) (*pbc.GetProjectedCostResponse, error) {
	logger := c.traceLogger(ctx)
	done := pluginsdk.LogOperation(logger, "GetProjectedCost")
	defer done()

	if err := pluginsdk.ValidateProjectedCostRequest(req); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	resource := req.GetResource()
	if resource.GetProvider() != "aws" {
		return nil, status.Error(codes.InvalidArgument, "aws-ce only supports provider aws")
	}
	if req.GetDryRun() {
		return nil, status.Error(codes.InvalidArgument, "dry run is not supported for Cost Explorer forecasts")
	}
	if c.spotComparison && wantsSpotComparison(resource) {
		return c.quoteSpot(ctx, logger, req)
	}
	if c.spotComparison {
		logSpotSkip(logger, resource)
	}
	if !forecastScopeSupported(resource) {
		return nil, statusWithDetail(
			codes.InvalidArgument,
			"projected cost is available for aws:service and aws:account only; Cost Explorer cannot forecast a single resource",
			pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE,
		)
	}

	monthStart, today, monthEnd := projectionWindow(c.currentTime())
	var pages int
	ctx = c.withCostBudget(ctx, &pages)
	ce, perRequest, err := c.clientForCall(ctx, logger)
	if err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, status.Errorf(codes.Internal, "client initialization failed: %v", err)
	}
	filter := forecastFilter(resource)
	var monthToDate float64
	var monthToDateCurrency string
	if today.After(monthStart) {
		monthToDate, monthToDateCurrency, err = ce.GetPeriodCost(ctx, filter, monthStart, today)
	}
	var forecasts []client.ForecastResult
	if err == nil {
		forecasts, err = ce.GetCostForecast(ctx, filter, today, monthEnd, string(types.GranularityMonthly))
	}
	if err != nil {
		if errors.Is(err, client.ErrRateLimited) {
			return nil, statusWithDetail(codes.ResourceExhausted, err.Error(), pbc.ErrorCode_ERROR_CODE_RATE_LIMITED)
		}
		if errors.Is(err, client.ErrInvalidTimeRange) {
			return nil, statusWithDetail(codes.InvalidArgument, err.Error(), pbc.ErrorCode_ERROR_CODE_INVALID_TIME_RANGE)
		}
		if mapped, ok := mapAWSAPIError(err); ok {
			if perRequest {
				logger.Error().Int("ce_requests", pages).Msg(status.Convert(mapped).Message())
			}
			return nil, mapped
		}
		if errors.Is(err, client.ErrNoCostData) {
			return nil, statusWithDetail(codes.NotFound, pluginsdk.NoDataError(resource.GetId()).Error(), pbc.ErrorCode_ERROR_CODE_RESOURCE_NOT_FOUND)
		}
		return nil, status.Error(codes.Internal, "getting cost forecast failed")
	}
	return forecastResponse(forecasts, monthToDate, monthToDateCurrency), nil
}

func (c *Calculator) currentTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// GetActualCost retrieves actual historical costs from AWS Cost Explorer.
func (c *Calculator) GetActualCost(ctx context.Context, req *pbc.GetActualCostRequest) (*pbc.GetActualCostResponse, error) {
	logger := c.traceLogger(ctx)
	done := pluginsdk.LogOperation(logger, "GetActualCost")
	defer done()

	// Validate request using SDK validation helper
	if err := pluginsdk.ValidateActualCostRequest(req); err != nil {
		return nil, actualCostRequestError(err)
	}

	resourceID := req.GetResourceId()
	arn := req.GetArn()

	logEvent := logger.Debug().Str("resource_id", resourceID)
	if arn != "" {
		logEvent.Str("arn", arn)
	}
	logEvent.Msg("GetActualCost request received")

	startTime := req.GetStart().AsTime().UTC()
	endTime := req.GetEnd().AsTime().UTC()
	if !endTime.After(startTime) {
		return nil, statusWithDetail(codes.InvalidArgument, "start must be before end", pbc.ErrorCode_ERROR_CODE_INVALID_TIME_RANGE)
	}

	plan, err := c.planCostQuery(logger, req)
	if err != nil {
		return nil, err
	}
	now := c.currentTime().UTC()
	today := now.Truncate(24 * time.Hour)
	boundary := today.AddDate(0, 0, -14)
	if plan.resourceLevel && startTime.Before(boundary) {
		if !endTime.After(boundary) {
			return nil, resourceLookbackError()
		}
		// Use the retained interval for both the AWS query and its cache key.
		retained := proto.CloneOf(req)
		retained.Start = timestamppb.New(boundary)
		resp, err := c.billedActualCost(ctx, logger, retained, plan, true)
		if err != nil {
			return nil, err
		}
		return prependEstimates(resp, startTime, boundary, today)
	}
	if !plan.resourceLevel && startTime.Before(now.AddDate(0, -14, 0)) {
		return nil, statusWithDetail(codes.InvalidArgument,
			fmt.Sprintf("invalid time range: start time (%s) exceeds 14 months lookback limit", startTime.Format(time.RFC3339)),
			pbc.ErrorCode_ERROR_CODE_INVALID_TIME_RANGE)
	}
	return c.billedActualCost(ctx, logger, req, plan, false)
}

func (c *Calculator) billedActualCost(ctx context.Context, logger zerolog.Logger, req *pbc.GetActualCostRequest, plan costQueryPlan, needsRate bool) (*pbc.GetActualCostResponse, error) {
	resourceID := req.GetResourceId()
	startTime, endTime := req.GetStart().AsTime().UTC(), req.GetEnd().AsTime().UTC()
	var pages int
	ctx = c.withCostBudget(ctx, &pages)

	ce, perRequest, err := c.clientForCall(ctx, logger)
	if err != nil {
		if _, ok := status.FromError(err); ok {
			return nil, err
		}
		return nil, status.Errorf(codes.Internal, "client initialization failed: %v", err)
	}

	accounts := focusAccounts{caller: req.GetBillingAccountId(), resource: plan.accountID}

	cacheKey := c.cacheScope + ":" + actualCostCacheKey(plan, req)
	if !perRequest && c.cache != nil {
		entry, ok := c.cache.getEntry(cacheKey)
		// The account that read these rows can't be established now, so a
		// commitment row that needs it is fetched again.
		if ok && accounts.caller == "" && entry.PluginAccount == nil && namesCommitment(entry.Results) {
			ok = false
		}
		if ok {
			logger.Info().Int("ce_requests", 0).Msg("Cache hit for cost query")
			if entry.PluginAccount != nil {
				accounts.plugin = *entry.PluginAccount
			}
			return c.buildResponse(entry.Results, entry.ExpiresAt, accounts, plan)
		}
	}

	var clientCosts []client.CostResult
	if plan.resourceLevel {
		clientCosts, err = c.fetchActualCostRows(ctx, ce, perRequest, plan, startTime, endTime, &pages)
	} else {
		var filter *types.Expression
		if plan.serviceName != "" {
			filter = &types.Expression{Dimensions: &types.DimensionValues{Key: types.DimensionService, Values: []string{plan.serviceName}}}
		}
		clientCosts, err = ce.GetAttributedCost(ctx, filter, startTime, endTime, cacheGranularity)
	}
	if err != nil {
		if needsRate && errors.Is(err, client.ErrNoCostData) {
			return nil, resourceRateUnavailableError()
		}
		if errors.Is(err, client.ErrRateLimited) {
			logger.Warn().Int("ce_requests", pages).Msg("Cost Explorer request limit reached")
			return nil, statusWithDetail(codes.ResourceExhausted, err.Error(), pbc.ErrorCode_ERROR_CODE_RATE_LIMITED)
		}
		if mapped, ok := mapAWSAPIError(err); ok {
			logger.Error().Int("ce_requests", pages).Msg(status.Convert(mapped).Message())
			return nil, mapped
		}
		if msg, sensitive := perRequestAWSFailure(perRequest, err); sensitive {
			logger.Error().Int("ce_requests", pages).Msg(msg)
			mapped := mapCostError(resourceID, err)
			if status.Code(mapped) == codes.Internal {
				return nil, status.Error(codes.Internal, msg)
			}
			return nil, mapped
		}
		logger.Error().Err(err).Int("ce_requests", pages).Msg("Failed to retrieve costs from AWS")
		return nil, mapCostError(resourceID, err)
	}

	aggregate := aggregateCosts
	if plan.resourceLevel {
		aggregate = aggregateCostsByDay
	}
	costs, err := aggregate(clientCosts)
	if err != nil {
		logger.Error().Err(err).Msg("Failed to aggregate costs")
		return nil, mapCostError(resourceID, err)
	}
	if len(costs) == 0 {
		if needsRate {
			return nil, resourceRateUnavailableError()
		}
		return nil, statusWithDetail(codes.NotFound, pluginsdk.NoDataError(resourceID).Error(), pbc.ErrorCode_ERROR_CODE_RESOURCE_NOT_FOUND)
	}

	ttl := actualCostTTL(endTime, costs, time.Now().UTC())
	accounts.plugin, err = c.recordAccount(ctx, logger, ce, accounts.caller, costs, perRequest)
	if err != nil {
		ttl = min(ttl, recentCostTTL)
	}
	expires := time.Now().UTC().Add(ttl)
	if !perRequest && c.cache != nil {
		var pluginAccount *string
		if accounts.caller == "" {
			pluginAccount = &accounts.plugin
		}
		stored, cacheErr := c.cache.SetWithTTL(cacheKey, costs, pluginAccount, ttl)
		if cacheErr != nil {
			logger.Warn().Err(cacheErr).Msg("Failed to cache results")
		}
		if !stored.IsZero() {
			expires = stored
		}
	}

	logger.Info().Int("ce_requests", pages).Int("results_count", len(costs)).Msg("Retrieved costs from AWS")

	return c.buildResponse(costs, expires, accounts, plan)
}

// fetchActualCostRows fetches resource-level costs for plan, querying its root
// EBS volume concurrently when present so both enter the batcher together. The
// first lookup to fail cancels the other, and its error is the one returned.
func (c *Calculator) fetchActualCostRows(ctx context.Context, ce *client.Client, perRequest bool, plan costQueryPlan, start, end time.Time, pages *int) ([]client.CostResult, error) {
	if plan.rootVolumeID == "" {
		return c.fetchResourceRows(ctx, ce, perRequest, plan, start, end, pages)
	}
	volPlan := ebsVolumePlan(plan.rootVolumeID, plan.accountID)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		instRows, volRows   []client.CostResult
		instPages, volPages int
		instErr, volErr     error
		wg                  sync.WaitGroup
		failOnce            sync.Once
		failed              error
	)
	fail := func(err error) {
		failOnce.Do(func() {
			failed = err
			cancel()
		})
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		instCtx := client.WithPageHook(ctx, func() error { instPages++; return nil })
		instRows, instErr = c.fetchResourceRows(instCtx, ce, perRequest, plan, start, end, &instPages)
		if instErr != nil && !errors.Is(instErr, client.ErrNoCostData) {
			fail(instErr)
		}
	}()
	go func() {
		defer wg.Done()
		volCtx := client.WithPageHook(ctx, func() error { volPages++; return nil })
		volRows, volErr = c.fetchResourceRows(volCtx, ce, perRequest, volPlan, start, end, &volPages)
		if volErr != nil && !errors.Is(volErr, client.ErrNoCostData) {
			fail(&rootVolumeError{volumeID: plan.rootVolumeID, err: volErr})
		}
	}()
	wg.Wait()
	*pages += instPages + volPages

	if failed != nil {
		return nil, failed
	}
	if errors.Is(instErr, client.ErrNoCostData) && errors.Is(volErr, client.ErrNoCostData) {
		return nil, client.ErrNoCostData
	}
	return append(instRows, volRows...), nil
}

// rootVolumeError marks a failed root volume lookup, so the error a caller sees
// names the volume even after an AWS error is reduced to its code.
type rootVolumeError struct {
	volumeID string
	err      error
}

func (e *rootVolumeError) Error() string { return "root volume " + e.volumeID + ": " + e.err.Error() }

func (e *rootVolumeError) Unwrap() error { return e.err }

// fetchResourceRows queries resource-level costs. Lookups for the same account,
// service and period that arrive together share one Cost Explorer query, except
// per-request credentials, which never share a query with another caller.
func (c *Calculator) fetchResourceRows(ctx context.Context, ce *client.Client, perRequest bool, plan costQueryPlan, start, end time.Time, pages *int) ([]client.CostResult, error) {
	run := func(ctx context.Context, ids []string) ([]client.CostResult, error) {
		return ce.GetAttributedCostWithResources(ctx, ids, plan.serviceName, plan.accountID, start, end)
	}
	if perRequest {
		return run(ctx, plan.resourceIDs)
	}
	key := batchKey{service: plan.serviceName, account: plan.accountID, start: start.Unix(), end: end.Unix()}
	rows, requests, err := c.batcher.fetch(ctx, key, plan.resourceIDs, run)
	*pages += requests
	return rows, err
}

type costQueryPlan struct {
	resourceLevel bool
	unverified    bool
	resourceID    string
	resourceIDs   []string
	accountID     string
	cacheID       string
	serviceName   string
	resourceType  string // Pulumi type token; empty when the caller sent none
	rootVolumeID  string // EC2 instance root EBS volume id from attributes
}

// ec2InstanceIDPattern is an EC2 instance id: 8 to 17 lowercase hex characters.
var ec2InstanceIDPattern = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

func (c *Calculator) planCostQuery(logger zerolog.Logger, req *pbc.GetActualCostRequest) (costQueryPlan, error) {
	resourceID, arn := actualCostIdentity(req)
	if resource := req.GetResource(); resource != nil && resource.GetProvider() != "aws" {
		return costQueryPlan{}, statusWithDetail(codes.InvalidArgument, "aws-ce only supports provider aws", pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE)
	}
	if arn == "" {
		resource := req.GetResource()
		switch resource.GetResourceType() {
		case "aws:account":
			if resourceID != "" {
				return costQueryPlan{cacheID: "account-total"}, nil
			}
		case "aws:service":
			if resourceID != "" {
				return costQueryPlan{cacheID: "service:" + resourceID, serviceName: resourceID}, nil
			}
		}
		if id, ok := ec2InstanceID(resourceID); ok {
			return ec2ResourcePlanForRequest(id, "", req.GetResource()), nil
		}
		if resourceID == "aws-account-total" {
			return costQueryPlan{cacheID: "account-total"}, nil
		}
		return costQueryPlan{}, statusWithDetail(codes.InvalidArgument, "non-EC2 resource-level cost requires an ARN; use aws:account or aws:service for explicit totals", pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE)
	}
	parsed, err := ParseARN(arn)
	if err != nil {
		if id, ok := ec2InstanceID(resourceID); ok {
			logger.Warn().Err(err).Str("arn", arn).Str("resource_id", id).
				Msg("Malformed ARN; using ResourceId as the EC2 instance id")
			return ec2ResourcePlanForRequest(id, "", req.GetResource()), nil
		}
		if resourceID == "" {
			return costQueryPlan{}, statusWithDetail(codes.InvalidArgument, "malformed ARN and empty resource id", pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE)
		}
		return costQueryPlan{}, statusWithDetail(codes.InvalidArgument, "malformed ARN without a usable EC2 instance id", pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE)
	}
	if parsed.Service == "ec2" {
		if volumeID, ok := ebsVolumeID(parsed.Resource); ok {
			return ebsVolumePlan(volumeID, parsed.AccountID), nil
		}
		instanceID, ok := ec2InstanceID(parsed.Resource)
		if !ok {
			return costQueryPlan{}, statusWithDetail(
				codes.InvalidArgument,
				fmt.Sprintf("resource-level cost is not available for service ec2 resource %s", parsed.Resource),
				pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE,
			)
		}
		if resourceID != "" && resourceID != instanceID && !strings.HasSuffix(parsed.Resource, resourceID) {
			logger.Warn().
				Str("resource_id", resourceID).
				Str("arn_resource", parsed.Resource).
				Msg("Identifier mismatch: ResourceId does not match ARN resource component. Using ARN as source of truth.")
		}
		return ec2ResourcePlanForRequest(instanceID, parsed.AccountID, req.GetResource()), nil
	}
	service, _ := costExplorerService(parsed.Service)
	bare := bareResourceID(parsed.Resource)
	if bare == "" {
		return costQueryPlan{}, statusWithDetail(codes.InvalidArgument, "ARN resource name is empty", pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE)
	}
	return costQueryPlan{
		resourceLevel: true,
		unverified:    true,
		resourceID:    bare,
		resourceIDs:   uniqueIDs(arn, bare),
		accountID:     parsed.AccountID,
		cacheID:       parsed.Service + ":" + bare,
		serviceName:   service,
		resourceType:  req.GetResource().GetResourceType(),
	}, nil
}

func ec2ResourcePlan(instanceID, accountID string) costQueryPlan {
	service, _ := costExplorerService("ec2")
	return costQueryPlan{
		resourceLevel: true,
		resourceID:    instanceID,
		resourceIDs:   []string{instanceID},
		accountID:     accountID,
		cacheID:       instanceID,
		serviceName:   service,
		resourceType:  "aws:ec2/instance:Instance",
	}
}

func ec2ResourcePlanForRequest(instanceID, accountID string, resource *pbc.ResourceDescriptor) costQueryPlan {
	plan := ec2ResourcePlan(instanceID, accountID)
	plan.rootVolumeID = rootVolumeID(resource)
	return plan
}

// rootVolumeID extracts attributes.rootBlockDevice.volumeId when it is an
// object or a one-item list and matches ebsVolumeIDPattern. It ignores tags and
// ebsBlockDevices.
func rootVolumeID(resource *pbc.ResourceDescriptor) string {
	attrs := resource.GetAttributes()
	if attrs == nil {
		return ""
	}
	raw, ok := attrs.GetFields()["rootBlockDevice"]
	if !ok || raw == nil {
		return ""
	}
	var device *structpb.Struct
	switch v := raw.GetKind().(type) {
	case *structpb.Value_StructValue:
		device = v.StructValue
	case *structpb.Value_ListValue:
		if v.ListValue != nil && len(v.ListValue.GetValues()) == 1 {
			device = v.ListValue.GetValues()[0].GetStructValue()
		}
	}
	if device == nil {
		return ""
	}
	idVal, ok := device.GetFields()["volumeId"]
	if !ok || idVal == nil {
		return ""
	}
	id := strings.TrimSpace(idVal.GetStringValue())
	if ebsVolumeIDPattern.MatchString(id) {
		return id
	}
	return ""
}

// ebsVolumeServiceName is the Cost Explorer SERVICE that bills EBS volumes,
// keyed by the bare vol- id (checked against a live account, 2026-12-09).
const ebsVolumeServiceName = "EC2 - Other"

var ebsVolumeIDPattern = regexp.MustCompile(`^vol-[0-9a-f]{8,17}$`)

func ebsVolumePlan(volumeID, accountID string) costQueryPlan {
	return costQueryPlan{
		resourceLevel: true,
		resourceID:    volumeID,
		resourceIDs:   []string{volumeID},
		accountID:     accountID,
		cacheID:       volumeID,
		serviceName:   ebsVolumeServiceName,
		resourceType:  "aws:ebs/volume:Volume",
	}
}

func ebsVolumeID(resource string) (string, bool) {
	id, found := strings.CutPrefix(resource, "volume/")
	if found && ebsVolumeIDPattern.MatchString(id) {
		return id, true
	}
	return "", false
}

func ec2InstanceID(resource string) (string, bool) {
	resource = strings.TrimPrefix(resource, "instance/")
	if ec2InstanceIDPattern.MatchString(resource) {
		return resource, true
	}
	return "", false
}

func resourceLookbackError() error {
	return statusWithDetail(codes.InvalidArgument, "resource-level cost data covers the last 14 days only", pbc.ErrorCode_ERROR_CODE_INVALID_TIME_RANGE)
}

func resourceRateUnavailableError() error {
	return statusWithDetail(codes.InvalidArgument,
		"cannot estimate earlier resource costs: the retained portion of the request has no completed day with billed data",
		pbc.ErrorCode_ERROR_CODE_INVALID_TIME_RANGE)
}

// Count each billed date once, even when compute, volume and commitment
// charges are separate rows. AWS marks open months Estimated, including
// completed days, so only the UTC date determines eligibility.
func prependEstimates(resp *pbc.GetActualCostResponse, start, boundary, today time.Time) (*pbc.GetActualCostResponse, error) {
	days := make(map[time.Time]struct{})
	var total float64
	for _, row := range resp.GetResults() {
		day := row.GetTimestamp().AsTime().Truncate(24 * time.Hour)
		if !day.Before(boundary) && day.Before(today) {
			days[day] = struct{}{}
			total += row.GetCost()
		}
	}
	if len(days) == 0 {
		return nil, resourceRateUnavailableError()
	}
	rate := total / float64(len(days))
	var estimates []*pbc.ActualCostResult
	for day := start.Truncate(24 * time.Hour); day.Before(boundary); day = day.AddDate(0, 0, 1) {
		estimates = append(estimates, &pbc.ActualCostResult{
			Timestamp: timestamppb.New(day), Cost: rate, Source: PluginName,
			Provenance: pbc.CostProvenance_COST_PROVENANCE_ESTIMATED,
			ExpiresAt:  resp.GetResults()[0].GetExpiresAt(),
		})
	}
	resp.Results = append(estimates, resp.GetResults()...)
	return resp, nil
}

func mapCostError(resourceID string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, client.ErrNoCostData):
		return statusWithDetail(
			codes.NotFound,
			pluginsdk.NoDataError(resourceID).Error(),
			pbc.ErrorCode_ERROR_CODE_RESOURCE_NOT_FOUND,
		)
	case errors.Is(err, client.ErrMixedCurrency):
		// No ErrorCode matches mixed currencies. Leave the status without a detail.
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, client.ErrAmountMissing), errors.Is(err, client.ErrAmountUnparseable):
		return status.Error(codes.Internal, err.Error())
	case errors.Is(err, client.ErrInvalidTimeRange):
		return statusWithDetail(codes.InvalidArgument, err.Error(), pbc.ErrorCode_ERROR_CODE_INVALID_TIME_RANGE)
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

// actualCostRequestError keeps InvalidArgument and attaches a proto code only
// when the failure is a resource identity or a time range. Other bad input has
// no matching ErrorCode.
func actualCostRequestError(err error) error {
	msg := err.Error()
	switch {
	case errors.Is(err, pluginsdk.ErrActualCostResourceIDEmpty):
		return statusWithDetail(codes.InvalidArgument, msg, pbc.ErrorCode_ERROR_CODE_INVALID_RESOURCE)
	case errors.Is(err, pluginsdk.ErrActualCostTimeRangeInvalid),
		errors.Is(err, pluginsdk.ErrActualCostStartTimeNil),
		errors.Is(err, pluginsdk.ErrActualCostEndTimeNil):
		return statusWithDetail(codes.InvalidArgument, msg, pbc.ErrorCode_ERROR_CODE_INVALID_TIME_RANGE)
	default:
		return status.Error(codes.InvalidArgument, msg)
	}
}

// statusWithDetail attaches pbc.ErrorDetail without changing the gRPC code or message.
// WithDetails fails only when the detail type cannot be marshaled; the status is still returned.
func statusWithDetail(code codes.Code, msg string, errorCode pbc.ErrorCode) error {
	st := status.New(code, msg)
	detailed, err := st.WithDetails(&pbc.ErrorDetail{Code: errorCode, Message: msg})
	if err != nil {
		return st.Err()
	}
	return detailed.Err()
}

// focusAccounts are the accounts a FOCUS record can name. The resource account
// owns the resource and can be a linked account, so it is never the billing account.
type focusAccounts struct {
	caller   string
	plugin   string
	resource string
}

func (c *Calculator) buildResponse(costs []CostEntry, expires time.Time, accounts focusAccounts, plan costQueryPlan) (*pbc.GetActualCostResponse, error) {
	expiresAt := timestamppb.New(expires.UTC())
	results := make([]*pbc.ActualCostResult, 0, len(costs))
	for _, cost := range costs {
		usage := 0.0
		unit := ""
		if cost.HasUsage {
			usage = cost.UsageAmount
			unit = cost.UsageUnit
		}
		rowPlan := plan
		source := PluginName
		if plan.rootVolumeID != "" && cost.Service == plan.rootVolumeID {
			rowPlan = ebsVolumePlan(plan.rootVolumeID, plan.accountID)
			source = rootVolumeSource
		}
		var focus *pbc.FocusCostRecord
		// A row that names its commitment carries a FOCUS record even when the
		// caller sent no billing account, because contract_applied is the only
		// place a host can read the commitment id from. The billing account is
		// then the plugin's own. With no real billing account the row has no
		// FOCUS record: an id is never invented.
		account := accounts.caller
		if account == "" && len(appliedCommitmentIDs(cost.ReservationARN, cost.SavingsPlanARN)) > 0 {
			account = accounts.plugin
		}
		if account != "" {
			cost.AccountID = account
			cost.SubAccountID = accounts.resource
			cost.Lookback = "14_months"
			if rowPlan.resourceLevel {
				cost.Lookback = "14_days"
			}
			var err error
			focus, err = focusFor(cost, rowPlan)
			if err != nil {
				return nil, status.Errorf(codes.Internal, "translating AWS costs to FOCUS: %v", err)
			}
		}
		results = append(results, &pbc.ActualCostResult{
			Provenance:  pbc.CostProvenance_COST_PROVENANCE_BILLED,
			Timestamp:   timestamppb.New(cost.Timestamp.UTC()),
			Cost:        cost.Amount,
			UsageAmount: usage,
			UsageUnit:   unit,
			Source:      source,
			FocusRecord: focus,
			ExpiresAt:   expiresAt,
		})
	}

	return &pbc.GetActualCostResponse{
		Results:      results,
		FallbackHint: pbc.FallbackHint_FALLBACK_HINT_NONE,
	}, nil
}

// GetServiceActualCost retrieves actual costs for a specific AWS service.
// The float is one conversion of the decimal sum. A missing amount or mixed
// currencies is an error, not a zero or a last-currency total.
func (c *Calculator) GetServiceActualCost(ctx context.Context, serviceName string, startTime, endTime time.Time) (float64, string, error) {
	// Log operation timing using SDK helper
	done := pluginsdk.LogOperation(c.logger, "GetServiceActualCost")
	defer done()

	ce, perRequest, err := c.clientForCall(ctx, c.logger)
	if err != nil {
		if _, ok := status.FromError(err); ok {
			return 0, "", err
		}
		return 0, "", fmt.Errorf("client initialization failed: %w", err)
	}

	filter := &types.Expression{
		Dimensions: &types.DimensionValues{
			Key:    types.DimensionService,
			Values: []string{serviceName},
		},
	}
	// Group by UsageType to mimic previous GetServiceCost behavior
	costs, err := ce.GetCost(ctx, filter, []string{"USAGE_TYPE"}, startTime, endTime, "DAILY")
	if err != nil {
		if msg, ok := perRequestAWSFailure(perRequest, err); ok {
			c.logger.Error().Str("service", serviceName).Msg(msg)
			return 0, "", errors.New(msg)
		}
		if code, ok := awsAPIErrorCode(err); ok {
			c.logger.Error().Str("service", serviceName).Msg(awsFailureText(err, code))
		} else {
			c.logger.Error().Err(err).Str("service", serviceName).Msg("Failed to get service costs")
		}
		return 0, "", fmt.Errorf("retrieving service costs: %w", err)
	}

	total, currency, err := sumDecimalCosts(costs)
	if err != nil {
		c.logger.Error().Err(err).Str("service", serviceName).Msg("Failed to sum service costs")
		return 0, "", err
	}
	return total, currency, nil
}

// GetAccountActualCost retrieves total actual costs for the AWS account.
// The float is one conversion of the decimal sum. A missing amount or mixed
// currencies is an error, not a zero or a last-currency total.
func (c *Calculator) GetAccountActualCost(ctx context.Context, startTime, endTime time.Time) (float64, string, error) {
	// Log operation timing using SDK helper
	done := pluginsdk.LogOperation(c.logger, "GetAccountActualCost")
	defer done()

	ce, perRequest, err := c.clientForCall(ctx, c.logger)
	if err != nil {
		if _, ok := status.FromError(err); ok {
			return 0, "", err
		}
		return 0, "", fmt.Errorf("client initialization failed: %w", err)
	}

	// Account cost typically aggregates by Service
	costs, err := ce.GetCost(ctx, nil, []string{"SERVICE"}, startTime, endTime, "DAILY")
	if err != nil {
		if msg, ok := perRequestAWSFailure(perRequest, err); ok {
			c.logger.Error().Msg(msg)
			return 0, "", errors.New(msg)
		}
		if code, ok := awsAPIErrorCode(err); ok {
			c.logger.Error().Msg(awsFailureText(err, code))
		} else {
			c.logger.Error().Err(err).Msg("Failed to get account costs")
		}
		return 0, "", fmt.Errorf("retrieving account costs: %w", err)
	}

	total, currency, err := sumDecimalCosts(costs)
	if err != nil {
		c.logger.Error().Err(err).Msg("Failed to sum account costs")
		return 0, "", err
	}
	return total, currency, nil
}

// sumDecimalCosts adds AmountExact once and converts that rational to float64.
// A nil amount is an error. Empty currency stays the historical USD default.
func sumDecimalCosts(rows []client.CostResult) (float64, string, error) {
	var sum *big.Rat
	var currency string
	for _, row := range rows {
		if row.AmountExact == nil {
			return 0, "", fmt.Errorf("%w for group %q", client.ErrAmountMissing, row.ServiceName)
		}
		if row.Currency != "" {
			if currency == "" {
				currency = row.Currency
			} else if currency != row.Currency {
				return 0, "", fmt.Errorf("%w: %s and %s", client.ErrMixedCurrency, currency, row.Currency)
			}
		}
		sum = addCost(sum, row.AmountExact)
	}
	if currency == "" {
		currency = "USD"
	}
	if sum == nil {
		return 0, currency, nil
	}
	total, _ := sum.Float64()
	return total, currency, nil
}

// actualCostIdentity prefers descriptor identity, then legacy request fields.
// Core carries a Pulumi URN in Id and the AWS identity in pulumi:cloudId.
func actualCostIdentity(req *pbc.GetActualCostRequest) (string, string) {
	resource := req.GetResource()
	if resource != nil && (resource.GetId() != "" || resource.GetArn() != "") {
		id := resource.GetId()
		if cloudID := resource.GetTags()["pulumi:cloudId"]; strings.HasPrefix(id, "urn:pulumi:") && cloudID != "" {
			id = cloudID
		}
		return id, resource.GetArn()
	}
	return req.GetResourceId(), req.GetArn()
}

// recordAccount is the billing account a commitment row's FOCUS record names
// when the caller sent none: the plugin's own account (FINFOCUS_AWS_ACCOUNT_ID
// or STS with the credentials of ce, the client that read costs). Host-supplied
// credentials never use the plugin's account. It is empty when no real account
// is found, and such a row then has no FOCUS record. The error is a failed
// lookup, which is worth trying again.
func (c *Calculator) recordAccount(ctx context.Context, logger zerolog.Logger, ce *client.Client, billingAccountID string, costs []CostEntry, perRequest bool) (string, error) {
	if billingAccountID != "" || perRequest || !namesCommitment(costs) {
		return "", nil
	}
	if account := os.Getenv(AccountIDEnv); account != "" {
		if !accountIDPattern.MatchString(account) {
			logger.Warn().Str("setting", AccountIDEnv).Msg("Setting is not a 12-digit AWS account id; commitment rows keep no FOCUS record")
			return "", nil
		}
		return account, nil
	}
	lookup := ce.CallerAccountID
	if c.accountID != nil {
		lookup = c.accountID
	}
	account, err := lookup(ctx)
	if err != nil {
		logger.Warn().Msg("No account found for commitment FOCUS records; rows keep no FOCUS record")
		return "", err
	}
	return account, nil
}

func namesCommitment(costs []CostEntry) bool {
	return slices.ContainsFunc(costs, func(cost CostEntry) bool {
		return len(appliedCommitmentIDs(cost.ReservationARN, cost.SavingsPlanARN)) > 0
	})
}

var accountIDPattern = regexp.MustCompile(`^[0-9]{12}$`)
