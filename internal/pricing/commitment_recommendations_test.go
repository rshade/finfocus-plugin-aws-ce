package pricing

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/aws/smithy-go"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCommitmentRecommendationOffers(t *testing.T) {
	for _, tc := range []struct {
		resourceType     string
		planCalls        int
		reservationCalls int
		savings          string
	}{
		{resourceType: "savingsplans:Account", planCalls: 2, savings: "300"},
		{resourceType: "rds:Account", reservationCalls: 1, savings: "25.50"},
	} {
		t.Run(tc.resourceType, func(t *testing.T) {
			api := &reservationTestAPI{fetch: func(in *costexplorer.GetReservationPurchaseRecommendationInput) (*costexplorer.GetReservationPurchaseRecommendationOutput, error) {
				page := reservationFixture()[0]
				page.Recommendations[0].TermInYears = in.TermInYears
				page.Recommendations[0].PaymentOption = in.PaymentOption
				return &page, nil
			}}
			calc := NewCalculatorWithClient(client.NewClientWithAPI(api, "us-east-1"))
			req := &pbc.GetRecommendationsRequest{Filter: &pbc.RecommendationFilter{ResourceType: tc.resourceType}}
			baseline, err := calc.GetRecommendations(context.Background(), req)
			require.NoError(t, err)
			sourceCount := tc.planCalls + tc.reservationCalls
			require.Len(t, baseline.GetRecommendations(), sourceCount)
			require.Len(t, api.planInputs, tc.planCalls)
			require.Len(t, api.inputs, tc.reservationCalls)
			api.planInputs, api.inputs = nil, nil

			configure, err := ConfigureCommitmentRecommendations(
				[]string{"1y", "3y", "3y"}, []string{"NO_UPFRONT", "ALL_UPFRONT", "NO_UPFRONT"},
			)
			require.NoError(t, err)
			configure(calc)
			server := pluginsdk.NewTestServer(t, calc)
			t.Cleanup(server.Close)
			resp, err := server.Client().GetRecommendations(context.Background(), req)
			require.NoError(t, err)
			require.Len(t, resp.GetRecommendations(), 4*sourceCount)

			requested := map[[2]string]int{}
			for _, input := range api.planInputs {
				requested[[2]string{string(input.TermInYears), string(input.PaymentOption)}]++
			}
			for _, input := range api.inputs {
				requested[[2]string{string(input.TermInYears), string(input.PaymentOption)}]++
			}
			want := map[[2]string]int{
				{"ONE_YEAR", "NO_UPFRONT"}: sourceCount, {"ONE_YEAR", "ALL_UPFRONT"}: sourceCount,
				{"THREE_YEARS", "NO_UPFRONT"}: sourceCount, {"THREE_YEARS", "ALL_UPFRONT"}: sourceCount,
			}
			require.Equal(t, want, requested)

			ids := make(map[string]bool)
			returned := map[[2]string]int{}
			for _, rec := range resp.GetRecommendations() {
				require.False(t, ids[rec.GetId()], "duplicate ID %q", rec.GetId())
				ids[rec.GetId()] = true
				term, payment := rec.GetCommitment().GetTerm(), rec.GetCommitment().GetPaymentOption()
				returned[[2]string{term, payment}]++
				require.Equal(t, term, rec.GetMetadata()["term"])
				require.Equal(t, payment, rec.GetMetadata()["payment_option"])
				require.Equal(t, tc.savings, rec.GetMetadata()["monthly_savings"])
			}
			require.Equal(t, want, returned)
			for _, rec := range baseline.GetRecommendations() {
				require.Contains(t, ids, rec.GetId(), "default recommendation IDs must stay stable")
			}
		})
	}
}

func TestCommitmentOfferFailureAndPagination(t *testing.T) {
	api := &reservationTestAPI{fetch: func(in *costexplorer.GetReservationPurchaseRecommendationInput) (*costexplorer.GetReservationPurchaseRecommendationOutput, error) {
		if in.TermInYears == types.TermInYearsThreeYears {
			return nil, &smithy.GenericAPIError{Code: "DataUnavailableException"}
		}
		page := reservationFixture()[0]
		page.Recommendations[0].PaymentOption = in.PaymentOption
		return &page, nil
	}}
	calc := NewCalculatorWithClient(client.NewClientWithAPI(api, "us-east-1"))
	configure, err := ConfigureCommitmentRecommendations([]string{"1y", "3y"}, []string{"NO_UPFRONT", "PARTIAL_UPFRONT"})
	require.NoError(t, err)
	configure(calc)

	req := &pbc.GetRecommendationsRequest{Filter: &pbc.RecommendationFilter{ResourceType: "rds:Account"}}
	resp, err := calc.GetRecommendations(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, resp.GetRecommendations(), 2)
	require.Empty(t, resp.GetNextPageToken())

	req.PageSize = 1
	resp, err = calc.GetRecommendations(context.Background(), req)
	require.Nil(t, resp)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func TestCommitmentIDStableWhenAWSOmitsOfferFields(t *testing.T) {
	includeOffer := true
	api := &reservationTestAPI{fetch: func(in *costexplorer.GetReservationPurchaseRecommendationInput) (*costexplorer.GetReservationPurchaseRecommendationOutput, error) {
		page := reservationFixture()[0]
		group := &page.Recommendations[0]
		if includeOffer {
			group.TermInYears, group.PaymentOption = in.TermInYears, in.PaymentOption
		} else {
			group.TermInYears, group.PaymentOption = "", ""
		}
		return &page, nil
	}}
	calc := NewCalculatorWithClient(client.NewClientWithAPI(api, "us-east-1"))
	configure, err := ConfigureCommitmentRecommendations([]string{"3y"}, nil)
	require.NoError(t, err)
	configure(calc)

	req := &pbc.GetRecommendationsRequest{Filter: &pbc.RecommendationFilter{ResourceType: "rds:Account"}}
	first, err := calc.GetRecommendations(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, first.GetRecommendations(), 1)

	includeOffer = false
	next, err := calc.GetRecommendations(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, next.GetRecommendations(), 1)
	require.Equal(t, "THREE_YEARS", next.GetRecommendations()[0].GetCommitment().GetTerm())
	require.Equal(t, first.GetRecommendations()[0].GetId(), next.GetRecommendations()[0].GetId())
}
