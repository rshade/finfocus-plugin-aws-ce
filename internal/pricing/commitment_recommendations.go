package pricing

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/rs/zerolog"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type commitmentOffer struct {
	term    types.TermInYears
	payment types.PaymentOption
}

func defaultCommitmentOffer() commitmentOffer {
	return commitmentOffer{term: types.TermInYearsOneYear, payment: types.PaymentOptionNoUpfront}
}

// ConfigureCommitmentRecommendations validates terms and payments and returns a
// calculator option that queries each distinct pair. Empty lists use defaults.
func ConfigureCommitmentRecommendations(terms, payments []string) (CalculatorOption, error) {
	defaults := defaultCommitmentOffer()
	awsTerms := make([]types.TermInYears, 0, len(terms))
	for _, term := range terms {
		var value types.TermInYears
		switch term {
		case "1y":
			value = types.TermInYearsOneYear
		case "3y":
			value = types.TermInYearsThreeYears
		default:
			return nil, fmt.Errorf("%s accepts only 1y and 3y", CommitmentTermsEnv)
		}
		if !slices.Contains(awsTerms, value) {
			awsTerms = append(awsTerms, value)
		}
	}
	if len(awsTerms) == 0 {
		awsTerms = append(awsTerms, defaults.term)
	}

	awsPayments := make([]types.PaymentOption, 0, len(payments))
	for _, payment := range payments {
		value := types.PaymentOption(payment)
		switch value {
		case types.PaymentOptionNoUpfront, types.PaymentOptionPartialUpfront, types.PaymentOptionAllUpfront:
		default:
			return nil, fmt.Errorf("%s accepts only NO_UPFRONT, PARTIAL_UPFRONT, and ALL_UPFRONT", CommitmentPaymentOptionsEnv)
		}
		if !slices.Contains(awsPayments, value) {
			awsPayments = append(awsPayments, value)
		}
	}
	if len(awsPayments) == 0 {
		awsPayments = append(awsPayments, defaults.payment)
	}

	offers := make([]commitmentOffer, 0, len(awsTerms)*len(awsPayments))
	for _, term := range awsTerms {
		for _, payment := range awsPayments {
			offers = append(offers, commitmentOffer{term: term, payment: payment})
		}
	}
	return func(c *Calculator) { c.commitmentOffers = offers }, nil
}

func (o commitmentOffer) sourceSuffix() string {
	return " " + string(o.term) + " " + string(o.payment)
}

func (o commitmentOffer) savingsPlans(ctx context.Context, logger zerolog.Logger, api *client.Client, kind types.SupportedSavingsPlansType, filter *pbc.RecommendationFilter) ([]*pbc.Recommendation, error) {
	pages, err := api.ListSavingsPlansRecommendations(ctx, costexplorer.GetSavingsPlansPurchaseRecommendationInput{
		SavingsPlansType: kind, LookbackPeriodInDays: types.LookbackPeriodInDaysThirtyDays,
		TermInYears: o.term, PaymentOption: o.payment, AccountScope: types.AccountScopePayer,
		Filter: recommendationAWSFilter(filter),
	})
	if err != nil {
		return nil, recommendationFailure(err)
	}
	rows, err := mapSavingsPlansRecommendations(pages, o)
	if err != nil {
		logger.Error().Err(err).Str("plan_type", string(kind)).Msg("invalid AWS Savings Plans recommendation data")
		return nil, status.Error(codes.DataLoss, "invalid AWS recommendation data: Savings Plans")
	}
	o.completeRows(rows, string(kind))
	return rows, nil
}

func (o commitmentOffer) reservations(ctx context.Context, logger zerolog.Logger, api *client.Client, service reservationService, account string) ([]*pbc.Recommendation, error) {
	in := costexplorer.GetReservationPurchaseRecommendationInput{
		Service: aws.String(service.name), AccountScope: types.AccountScopePayer,
		LookbackPeriodInDays: types.LookbackPeriodInDaysThirtyDays,
		TermInYears:          o.term, PaymentOption: o.payment,
	}
	// The reservation API takes the account directly.
	if account != "" {
		in.AccountId = aws.String(account)
	}
	pages, err := api.ListReservationRecommendations(ctx, in)
	if err != nil {
		return nil, recommendationFailure(err)
	}
	rows, err := mapReservationRecommendations(service.code, pages, o)
	if err != nil {
		logger.Error().Err(err).Str("service", service.code).Msg("invalid AWS reservation recommendation data")
		return nil, status.Error(codes.DataLoss, "invalid AWS recommendation data: reservations")
	}
	o.completeRows(rows, service.code)
	return rows, nil
}

// identityTerms keeps legacy IDs for the default offer. Alternate offer IDs
// use the query values because AWS can omit them from the response.
func (o commitmentOffer) identityTerms(term types.TermInYears, payment types.PaymentOption) (string, string) {
	if o != defaultCommitmentOffer() {
		return string(o.term), string(o.payment)
	}
	return string(term), string(payment)
}

// completeRows fills optional AWS response fields from the request. The
// default pair keeps its historical IDs so saved exclusions still apply.
func (o commitmentOffer) completeRows(rows []*pbc.Recommendation, source string) {
	for _, row := range rows {
		action := row.GetCommitment()
		if action.GetTerm() == "" {
			action.Term = string(o.term)
			row.Metadata["term"] = action.Term
		}
		if action.GetPaymentOption() == "" {
			action.PaymentOption = string(o.payment)
			row.Metadata["payment_option"] = action.PaymentOption
		}
		if o != defaultCommitmentOffer() {
			row.Id = recommendationID("commitment_offer", source, row.Id, string(o.term), string(o.payment))
		}
	}
}
