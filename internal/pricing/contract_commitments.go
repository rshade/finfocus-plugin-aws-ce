package pricing

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	spTypes "github.com/aws/aws-sdk-go-v2/service/savingsplans/types"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	savingsPlanCommitmentType = "Savings Plan"
	commitmentProviderName    = "Amazon Web Services"
)

type savingsPlanLister interface {
	ListSavingsPlans(ctx context.Context) ([]spTypes.SavingsPlan, error)
}

// GetContractCommitments serves the account's Savings Plans as FOCUS contract
// commitments. Each id is the Savings Plan ARN, the same value Cost Explorer
// reports as SAVINGS_PLAN_ARN and that GetActualCost puts in a day bucket's
// commitment_discount_id and contract_applied, so a host can join a billed
// rate to the commitment's end date. Reserved Instances are not served.
func (c *Calculator) GetContractCommitments(ctx context.Context, req *pbc.GetContractCommitmentsRequest) (*pbc.GetContractCommitmentsResponse, error) {
	logger := c.traceLogger(ctx)
	done := pluginsdk.LogOperation(logger, "GetContractCommitments")
	defer done()

	if err := pluginsdk.ValidateGetContractCommitmentsRequest(req); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	lister, err := c.savingsPlanListerFor(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := lister.ListSavingsPlans(c.withCostBudget(ctx, nil))
	if err != nil {
		return nil, savingsPlansError(err)
	}

	commitments := make([]*pbc.ContractCommitment, 0, len(plans))
	seen := make(map[string]bool, len(plans))
	for _, plan := range plans {
		commitment, err := savingsPlanCommitment(plan)
		if err != nil {
			logger.Warn().Err(err).Msg("Skipping a Savings Plan that cannot be mapped to a contract commitment")
			continue
		}
		if seen[commitment.GetContractCommitmentId()] {
			continue
		}
		seen[commitment.GetContractCommitmentId()] = true
		if pluginsdk.ContractCommitmentMatchesWindow(commitment, req.GetStart(), req.GetEnd()) {
			commitments = append(commitments, commitment)
		}
	}
	sort.Slice(commitments, func(i, j int) bool {
		return commitments[i].GetContractCommitmentId() < commitments[j].GetContractCommitmentId()
	})

	page, next, total, err := pluginsdk.PaginateContractCommitments(commitments, req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	return &pbc.GetContractCommitmentsResponse{Commitments: page, NextPageToken: next, TotalCount: total}, nil
}

func (c *Calculator) savingsPlanListerFor(ctx context.Context) (savingsPlanLister, error) {
	creds, err := pluginsdk.ExtractCredentials(ctx)
	if err != nil {
		return nil, invalidCredentials(err)
	}
	if c.savingsPlans != nil && creds.Len() == 0 {
		return c.savingsPlans, nil
	}
	cfg := client.Config{}
	if creds.Len() > 0 {
		cfg, err = configFromCredentials(creds)
		if err != nil {
			return nil, invalidCredentials(err)
		}
	}
	spClient, err := client.NewSavingsPlansClient(ctx, cfg)
	if err != nil {
		return nil, status.Error(codes.Internal, "savings plans client initialization failed")
	}
	return spClient, nil
}

func savingsPlansError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	if errors.Is(err, client.ErrRateLimited) {
		return statusWithDetail(codes.ResourceExhausted, "savings plans request budget exhausted", pbc.ErrorCode_ERROR_CODE_RATE_LIMITED)
	}
	// The Savings Plans API reports throttling with the generic AWS codes, which
	// the shared Cost Explorer mapping does not list.
	if code, ok := awsAPIErrorCode(err); ok {
		switch code {
		case "ThrottlingException", "Throttling", "TooManyRequestsException":
			return statusWithDetail(codes.ResourceExhausted, awsFailureText(err, code), pbc.ErrorCode_ERROR_CODE_RATE_LIMITED)
		}
	}
	if mapped, ok := mapAWSAPIError(err); ok {
		return mapped
	}
	return status.Error(codes.Internal, "describing savings plans failed")
}

// savingsPlanCommitment maps one plan. The commitment is a SPEND commitment of
// the plan's hourly amount over its term, in the plan's billing currency. The
// API reports no purchase time or discount rate, so created and last updated
// are the plan's start and the benefit category is OTHER rather than a made-up
// percentage.
func savingsPlanCommitment(plan spTypes.SavingsPlan) (*pbc.ContractCommitment, error) {
	id := aws.ToString(plan.SavingsPlanArn)
	if id == "" {
		return nil, errors.New("savings plan has no ARN")
	}
	start, err := parseSavingsPlanTime(aws.ToString(plan.Start))
	if err != nil {
		return nil, fmt.Errorf("savings plan start: %w", err)
	}
	end, err := parseSavingsPlanTime(aws.ToString(plan.End))
	if err != nil {
		return nil, fmt.Errorf("savings plan end: %w", err)
	}
	hourly, err := strconv.ParseFloat(aws.ToString(plan.Commitment), 64)
	if err != nil || math.IsNaN(hourly) || math.IsInf(hourly, 0) || hourly < 0 {
		return nil, errors.New("savings plan commitment is not a decimal amount")
	}
	term := time.Duration(plan.TermDurationInSeconds) * time.Second
	if term <= 0 {
		term = end.Sub(start)
	}
	total := hourly * term.Hours()
	model, interval, upfront, err := savingsPlanPayment(plan, total)
	if err != nil {
		return nil, err
	}
	builder := pluginsdk.NewContractCommitmentBuilder().
		WithIdentity(id, id).
		WithCategory(pbc.FocusContractCommitmentCategory_FOCUS_CONTRACT_COMMITMENT_CATEGORY_SPEND).
		WithType(savingsPlanCommitmentType).
		WithCommitmentPeriod(start, end).
		WithContractPeriod(start, end).
		WithFinancials(total, 0, "", string(plan.Currency)).
		WithApplicability(fmt.Sprintf(`{"IsGlobalScope":%t}`, plan.SavingsPlanType == spTypes.SavingsPlanTypeCompute)).
		WithBenefitCategory(pbc.FocusContractCommitmentBenefitCategory_FOCUS_CONTRACT_COMMITMENT_BENEFIT_CATEGORY_OTHER).
		WithCreated(start).
		WithLastUpdated(start).
		WithDurationType(savingsPlanDuration(term)).
		WithFulfillmentInterval(pbc.FocusContractCommitmentFulfillmentInterval_FOCUS_CONTRACT_COMMITMENT_FULFILLMENT_INTERVAL_HOURLY).
		WithLifecycleStatus(savingsPlanLifecycle(plan.State)).
		WithModel(pbc.FocusContractCommitmentModel_FOCUS_CONTRACT_COMMITMENT_MODEL_CONTINUOUS).
		WithOfferCategory(pbc.FocusContractCommitmentOfferCategory_FOCUS_CONTRACT_COMMITMENT_OFFER_CATEGORY_PUBLIC).
		WithPaymentInterval(interval).
		WithPaymentModel(model).
		WithPaymentUpfrontPercentage(upfront).
		WithInvoiceIssuerName(commitmentProviderName).
		WithServiceProviderName(commitmentProviderName)
	if description := aws.ToString(plan.Description); description != "" {
		builder = builder.WithDescription(description)
	}
	return builder.BuildFocus14()
}

// savingsPlanPayment reads the plan's payment option. A partial upfront plan
// states its upfront share as the upfront amount over the whole commitment.
func savingsPlanPayment(plan spTypes.SavingsPlan, total float64) (pbc.FocusContractCommitmentPaymentModel, pbc.FocusContractCommitmentPaymentInterval, float64, error) {
	switch plan.PaymentOption {
	case spTypes.SavingsPlanPaymentOptionAllUpfront:
		return pbc.FocusContractCommitmentPaymentModel_FOCUS_CONTRACT_COMMITMENT_PAYMENT_MODEL_ALL_UPFRONT,
			pbc.FocusContractCommitmentPaymentInterval_FOCUS_CONTRACT_COMMITMENT_PAYMENT_INTERVAL_ONE_TIME, 1, nil
	case spTypes.SavingsPlanPaymentOptionNoUpfront:
		return pbc.FocusContractCommitmentPaymentModel_FOCUS_CONTRACT_COMMITMENT_PAYMENT_MODEL_NO_UPFRONT,
			pbc.FocusContractCommitmentPaymentInterval_FOCUS_CONTRACT_COMMITMENT_PAYMENT_INTERVAL_MONTHLY, 0, nil
	case spTypes.SavingsPlanPaymentOptionPartialUpfront:
		upfront, err := strconv.ParseFloat(aws.ToString(plan.UpfrontPaymentAmount), 64)
		share := upfront / total
		if err != nil || total <= 0 || math.IsNaN(share) || share <= 0 || share >= 1 {
			return 0, 0, 0, errors.New("partial upfront savings plan has no usable upfront amount")
		}
		return pbc.FocusContractCommitmentPaymentModel_FOCUS_CONTRACT_COMMITMENT_PAYMENT_MODEL_PARTIAL_UPFRONT,
			pbc.FocusContractCommitmentPaymentInterval_FOCUS_CONTRACT_COMMITMENT_PAYMENT_INTERVAL_MONTHLY, share, nil
	default:
		return 0, 0, 0, fmt.Errorf("savings plan payment option %q is not recognized", plan.PaymentOption)
	}
}

// savingsPlanDuration names the term in the FOCUS "<n> <unit>" form, in whole
// years when the term is a whole number of them and in days otherwise.
func savingsPlanDuration(term time.Duration) string {
	const year = 365 * 24 * time.Hour
	if years := term / year; years > 0 && term%year == 0 {
		if years == 1 {
			return "1 Year"
		}
		return fmt.Sprintf("%d Years", years)
	}
	days := max(1, int64(term.Round(24*time.Hour)/(24*time.Hour)))
	return fmt.Sprintf("%d Days", days)
}

func savingsPlanLifecycle(state spTypes.SavingsPlanState) pbc.FocusContractCommitmentLifecycleStatus {
	switch state {
	case spTypes.SavingsPlanStateActive, spTypes.SavingsPlanStatePendingReturn:
		return pbc.FocusContractCommitmentLifecycleStatus_FOCUS_CONTRACT_COMMITMENT_LIFECYCLE_STATUS_ACTIVE
	case spTypes.SavingsPlanStateQueued, spTypes.SavingsPlanStatePaymentPending:
		return pbc.FocusContractCommitmentLifecycleStatus_FOCUS_CONTRACT_COMMITMENT_LIFECYCLE_STATUS_PENDING
	case spTypes.SavingsPlanStateRetired:
		return pbc.FocusContractCommitmentLifecycleStatus_FOCUS_CONTRACT_COMMITMENT_LIFECYCLE_STATUS_EXPIRED
	case spTypes.SavingsPlanStateReturned, spTypes.SavingsPlanStateQueuedDeleted:
		return pbc.FocusContractCommitmentLifecycleStatus_FOCUS_CONTRACT_COMMITMENT_LIFECYCLE_STATUS_CANCELED
	default:
		return pbc.FocusContractCommitmentLifecycleStatus_FOCUS_CONTRACT_COMMITMENT_LIFECYCLE_STATUS_UNSPECIFIED
	}
}

// parseSavingsPlanTime reads the RFC 3339 instants the Savings Plans API returns.
func parseSavingsPlanTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, errors.New("missing")
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}
