package pricing

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/savingsplans"
	spTypes "github.com/aws/aws-sdk-go-v2/service/savingsplans/types"
	"github.com/aws/smithy-go"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeSavingsPlans struct {
	plans []spTypes.SavingsPlan
	err   error
	calls int
}

func (f *fakeSavingsPlans) ListSavingsPlans(context.Context) ([]spTypes.SavingsPlan, error) {
	f.calls++
	return f.plans, f.err
}

func savingsPlan(n int, state spTypes.SavingsPlanState, start, end string) spTypes.SavingsPlan {
	return spTypes.SavingsPlan{
		SavingsPlanArn:        aws.String(fmt.Sprintf("arn:aws:savingsplans::123456789012:savingsplan/sp-%03d", n)),
		Start:                 aws.String(start),
		End:                   aws.String(end),
		Commitment:            aws.String("2.50"),
		Currency:              spTypes.CurrencyCodeUsd,
		State:                 state,
		PaymentOption:         spTypes.SavingsPlanPaymentOptionNoUpfront,
		SavingsPlanType:       spTypes.SavingsPlanTypeCompute,
		Description:           aws.String("Compute plan"),
		TermDurationInSeconds: 31536000,
	}
}

func commitmentCalc(plans ...spTypes.SavingsPlan) (*Calculator, *fakeSavingsPlans) {
	fake := &fakeSavingsPlans{plans: plans}
	calc := NewCalculator()
	calc.savingsPlans = fake
	return calc, fake
}

func TestGetContractCommitmentsMapsSavingsPlan(t *testing.T) {
	calc, _ := commitmentCalc(savingsPlan(1, spTypes.SavingsPlanStateActive, "2026-01-01T00:00:00.000Z", "2026-12-31T23:59:59.000Z"))
	resp, err := calc.GetContractCommitments(context.Background(), &pbc.GetContractCommitmentsRequest{})
	require.NoError(t, err)
	require.Len(t, resp.GetCommitments(), 1)
	assert.Equal(t, int32(1), resp.GetTotalCount())
	assert.Empty(t, resp.GetNextPageToken())

	got := resp.GetCommitments()[0]
	assert.Equal(t, "arn:aws:savingsplans::123456789012:savingsplan/sp-001", got.GetContractCommitmentId())
	assert.Equal(t, "Savings Plan", got.GetContractCommitmentType())
	assert.Equal(t, pbc.FocusContractCommitmentCategory_FOCUS_CONTRACT_COMMITMENT_CATEGORY_SPEND, got.GetContractCommitmentCategory())
	assert.Equal(t, time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC), got.GetContractCommitmentPeriodEnd().AsTime())
	assert.Equal(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), got.GetContractCommitmentPeriodStart().AsTime())
	assert.Equal(t, "USD", got.GetBillingCurrency())
	assert.InDelta(t, 2.5*365*24, got.GetContractCommitmentCost(), 1e-6)
	assert.Equal(t, pbc.FocusContractCommitmentLifecycleStatus_FOCUS_CONTRACT_COMMITMENT_LIFECYCLE_STATUS_ACTIVE, got.GetContractCommitmentLifecycleStatus())
	assert.Equal(t, "1 Year", got.GetContractCommitmentDurationType())
	assert.JSONEq(t, `{"IsGlobalScope":true}`, got.GetContractCommitmentApplicability())
	assert.Equal(t, pbc.FocusContractCommitmentPaymentModel_FOCUS_CONTRACT_COMMITMENT_PAYMENT_MODEL_NO_UPFRONT, got.GetContractCommitmentPaymentModel())
	assert.Equal(t, "Amazon Web Services", got.GetServiceProviderName())
	require.NoError(t, pluginsdk.ValidateContractCommitment(got))
	require.NoError(t, pluginsdk.ValidateGetContractCommitmentsResponse(&pbc.GetContractCommitmentsRequest{}, resp))
}

func TestGetContractCommitmentsFiltersByWindow(t *testing.T) {
	calc, _ := commitmentCalc(
		savingsPlan(1, spTypes.SavingsPlanStateRetired, "2024-01-01T00:00:00Z", "2025-01-01T00:00:00Z"),
		savingsPlan(2, spTypes.SavingsPlanStateActive, "2026-01-01T00:00:00Z", "2027-01-01T00:00:00Z"),
	)
	req := &pbc.GetContractCommitmentsRequest{
		Start: timestamppb.New(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)),
		End:   timestamppb.New(time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)),
	}
	resp, err := calc.GetContractCommitments(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, resp.GetCommitments(), 1)
	assert.Contains(t, resp.GetCommitments()[0].GetContractCommitmentId(), "sp-002")
	assert.Equal(t, int32(1), resp.GetTotalCount())
}

func TestGetContractCommitmentsPagesWithUniqueIDs(t *testing.T) {
	var plans []spTypes.SavingsPlan
	for _, n := range []int{5, 3, 1, 4, 2} {
		plans = append(plans, savingsPlan(n, spTypes.SavingsPlanStateActive, "2026-01-01T00:00:00Z", "2027-01-01T00:00:00Z"))
	}
	plans = append(plans, plans[0])
	calc, _ := commitmentCalc(plans...)

	seen := map[string]bool{}
	var order []string
	token := ""
	for pages := 0; pages < 10; pages++ {
		req := &pbc.GetContractCommitmentsRequest{PageSize: 2, PageToken: token}
		resp, err := calc.GetContractCommitments(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, int32(5), resp.GetTotalCount())
		for _, c := range resp.GetCommitments() {
			assert.False(t, seen[c.GetContractCommitmentId()], "duplicate %s", c.GetContractCommitmentId())
			seen[c.GetContractCommitmentId()] = true
			order = append(order, c.GetContractCommitmentId())
		}
		token = resp.GetNextPageToken()
		if token == "" {
			break
		}
	}
	require.Len(t, order, 5)
	assert.IsIncreasing(t, order)
}

func TestGetContractCommitmentsSkipsPlanThatCannotBeMapped(t *testing.T) {
	broken := savingsPlan(9, spTypes.SavingsPlanStateActive, "not-a-time", "2027-01-01T00:00:00Z")
	calc, _ := commitmentCalc(broken, savingsPlan(1, spTypes.SavingsPlanStateActive, "2026-01-01T00:00:00Z", "2027-01-01T00:00:00Z"))
	resp, err := calc.GetContractCommitments(context.Background(), &pbc.GetContractCommitmentsRequest{})
	require.NoError(t, err)
	require.Len(t, resp.GetCommitments(), 1)
	assert.Contains(t, resp.GetCommitments()[0].GetContractCommitmentId(), "sp-001")
}

func TestGetContractCommitmentsRejectsHalfOpenWindow(t *testing.T) {
	calc, fake := commitmentCalc()
	_, err := calc.GetContractCommitments(context.Background(), &pbc.GetContractCommitmentsRequest{Start: timestamppb.Now()})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Zero(t, fake.calls, "an invalid request must not reach AWS")
}

func TestGetContractCommitmentsMapsAWSFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want codes.Code
	}{
		{"access denied", fmt.Errorf("describing savings plans: %w", &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "role arn:aws:iam::1:role/secret"}), codes.PermissionDenied},
		{"expired token", &smithy.GenericAPIError{Code: "ExpiredToken"}, codes.Unauthenticated},
		{"throttled", fmt.Errorf("describing savings plans: %w", &smithy.GenericAPIError{Code: "ThrottlingException", Message: "secret"}), codes.ResourceExhausted},
		{"too many requests", &smithy.GenericAPIError{Code: "TooManyRequestsException"}, codes.ResourceExhausted},
		{"other", errors.New("boom secret-detail"), codes.Internal},
		{"canceled", context.Canceled, codes.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calc, fake := commitmentCalc()
			fake.err = tc.err
			_, err := calc.GetContractCommitments(context.Background(), &pbc.GetContractCommitmentsRequest{})
			assert.Equal(t, tc.want, status.Code(err))
			assert.NotContains(t, err.Error(), "secret")
		})
	}
}

func TestSavingsPlanPaymentOptions(t *testing.T) {
	base := savingsPlan(1, spTypes.SavingsPlanStateActive, "2026-01-01T00:00:00Z", "2027-01-01T00:00:00Z")
	total := 2.5 * 365 * 24

	for _, tc := range []struct {
		name    string
		option  spTypes.SavingsPlanPaymentOption
		upfront string
		model   pbc.FocusContractCommitmentPaymentModel
		share   float64
		wantErr bool
	}{
		{name: "all upfront", option: spTypes.SavingsPlanPaymentOptionAllUpfront, model: pbc.FocusContractCommitmentPaymentModel_FOCUS_CONTRACT_COMMITMENT_PAYMENT_MODEL_ALL_UPFRONT, share: 1},
		{name: "partial upfront", option: spTypes.SavingsPlanPaymentOptionPartialUpfront, upfront: fmt.Sprintf("%f", total/2), model: pbc.FocusContractCommitmentPaymentModel_FOCUS_CONTRACT_COMMITMENT_PAYMENT_MODEL_PARTIAL_UPFRONT, share: 0.5},
		{name: "partial upfront without an amount", option: spTypes.SavingsPlanPaymentOptionPartialUpfront, wantErr: true},
		{name: "unknown option", option: "Quarterly", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := base
			plan.PaymentOption = tc.option
			if tc.upfront != "" {
				plan.UpfrontPaymentAmount = aws.String(tc.upfront)
			}
			got, err := savingsPlanCommitment(plan)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.model, got.GetContractCommitmentPaymentModel())
			assert.InDelta(t, tc.share, got.GetContractCommitmentPaymentUpfrontPercentage(), 1e-6)
		})
	}
}

func TestSavingsPlanDuration(t *testing.T) {
	day := 24 * time.Hour
	assert.Equal(t, "1 Year", savingsPlanDuration(365*day))
	assert.Equal(t, "3 Years", savingsPlanDuration(3*365*day))
	assert.Equal(t, "90 Days", savingsPlanDuration(90*day))
}

type endlessSavingsPlansAPI struct{ calls int }

func (f *endlessSavingsPlansAPI) DescribeSavingsPlans(context.Context, *savingsplans.DescribeSavingsPlansInput, ...func(*savingsplans.Options)) (*savingsplans.DescribeSavingsPlansOutput, error) {
	f.calls++
	return &savingsplans.DescribeSavingsPlansOutput{
		SavingsPlans: []spTypes.SavingsPlan{savingsPlan(f.calls, spTypes.SavingsPlanStateActive, "2026-01-01T00:00:00Z", "2027-01-01T00:00:00Z")},
		NextToken:    aws.String("next"),
	}, nil
}

func TestGetContractCommitmentsSharesTheRequestBudget(t *testing.T) {
	api := &endlessSavingsPlansAPI{}
	calc := NewCalculator()
	calc.maxRequestsPerMinute = 3
	calc.maxWait = 0
	calc.savingsPlans = client.NewSavingsPlansClientWithAPI(api)

	for range 2 {
		_, err := calc.GetContractCommitments(context.Background(), &pbc.GetContractCommitmentsRequest{})
		assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	}
	assert.Equal(t, 3, api.calls, "the limit covers every page and every call")
}
