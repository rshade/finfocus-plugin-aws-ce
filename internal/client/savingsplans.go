package client

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/savingsplans"
	spTypes "github.com/aws/aws-sdk-go-v2/service/savingsplans/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// SavingsPlansAPI is the Savings Plans surface this plugin calls.
type SavingsPlansAPI interface {
	DescribeSavingsPlans(ctx context.Context, params *savingsplans.DescribeSavingsPlansInput, optFns ...func(*savingsplans.Options)) (*savingsplans.DescribeSavingsPlansOutput, error)
}

// SavingsPlansClient reads Savings Plans. It does not purchase or change them.
type SavingsPlansClient struct {
	api SavingsPlansAPI
}

// savingsPlanPageSize is the page size requested from DescribeSavingsPlans.
const savingsPlanPageSize = 100

// NewSavingsPlansClient builds a Savings Plans client. BaseEndpoint selects a fake server in tests.
// The Savings Plans API is served from us-east-1, so the region is fixed there.
func NewSavingsPlansClient(ctx context.Context, cfg Config) (*SavingsPlansClient, error) {
	awsCfg, err := loadAWSConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}
	awsCfg.Region = "us-east-1"
	if cfg.RoleARN != "" {
		stsClient := sts.NewFromConfig(awsCfg)
		awsCfg = awsCfg.Copy()
		awsCfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(stsClient, cfg.RoleARN))
	}
	api := savingsplans.NewFromConfig(awsCfg, func(options *savingsplans.Options) {
		options.Retryer = aws.NopRetryer{}
		if cfg.BaseEndpoint != "" {
			options.BaseEndpoint = aws.String(cfg.BaseEndpoint)
		}
	})
	return &SavingsPlansClient{api: api}, nil
}

// NewSavingsPlansClientWithAPI uses a supplied API, for tests.
func NewSavingsPlansClientWithAPI(api SavingsPlansAPI) *SavingsPlansClient {
	return &SavingsPlansClient{api: api}
}

// commitmentStates are the Savings Plan states that can overlap a billed window.
// Plans that never took effect (payment-failed, queued-deleted, returned) are left out.
var commitmentStates = []spTypes.SavingsPlanState{
	spTypes.SavingsPlanStateActive,
	spTypes.SavingsPlanStateQueued,
	spTypes.SavingsPlanStateRetired,
	spTypes.SavingsPlanStatePendingReturn,
}

// ListSavingsPlans returns every Savings Plan page for the account.
func (s *SavingsPlansClient) ListSavingsPlans(ctx context.Context) ([]spTypes.SavingsPlan, error) {
	var all []spTypes.SavingsPlan
	var token *string
	for page := 0; page < 100; page++ {
		if err := runPageHook(ctx); err != nil {
			return nil, err
		}
		out, err := s.api.DescribeSavingsPlans(ctx, &savingsplans.DescribeSavingsPlansInput{
			States:     commitmentStates,
			MaxResults: aws.Int32(savingsPlanPageSize),
			NextToken:  token,
		})
		if err != nil {
			return nil, fmt.Errorf("describing savings plans: %w", err)
		}
		if out == nil {
			return all, nil
		}
		all = append(all, out.SavingsPlans...)
		if out.NextToken == nil || *out.NextToken == "" {
			return all, nil
		}
		token = out.NextToken
	}
	return nil, fmt.Errorf("%w; savings plans NextToken still set", ErrPageCap)
}
