package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/savingsplans"
	spTypes "github.com/aws/aws-sdk-go-v2/service/savingsplans/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pagedSavingsPlansAPI struct {
	inputs []*savingsplans.DescribeSavingsPlansInput
}

func (f *pagedSavingsPlansAPI) DescribeSavingsPlans(_ context.Context, in *savingsplans.DescribeSavingsPlansInput, _ ...func(*savingsplans.Options)) (*savingsplans.DescribeSavingsPlansOutput, error) {
	f.inputs = append(f.inputs, in)
	if in.NextToken == nil {
		return &savingsplans.DescribeSavingsPlansOutput{
			SavingsPlans: []spTypes.SavingsPlan{{SavingsPlanArn: aws.String("a")}},
			NextToken:    aws.String("next"),
		}, nil
	}
	return &savingsplans.DescribeSavingsPlansOutput{SavingsPlans: []spTypes.SavingsPlan{{SavingsPlanArn: aws.String("b")}}}, nil
}

func TestListSavingsPlansPagesAndFiltersStates(t *testing.T) {
	api := &pagedSavingsPlansAPI{}
	plans, err := NewSavingsPlansClientWithAPI(api).ListSavingsPlans(context.Background())
	require.NoError(t, err)
	assert.Len(t, plans, 2)
	require.Len(t, api.inputs, 2)
	for _, in := range api.inputs {
		assert.Equal(t, commitmentStates, in.States)
	}
}

func TestNewSavingsPlansClientAssumesRequestedRole(t *testing.T) {
	var assumed atomic.Int32
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assumed.Add(1)
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult><Credentials><AccessKeyId>ASIAASSUMED</AccessKeyId><SecretAccessKey>secret</SecretAccessKey><SessionToken>token</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleResult></AssumeRoleResponse>`))
	}))
	defer sts.Close()
	var auth atomic.Value
	sp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"savingsPlans":[]}`))
	}))
	defer sp.Close()
	t.Setenv("AWS_ENDPOINT_URL_STS", sts.URL)

	c, err := NewSavingsPlansClient(context.Background(), Config{
		Region: "us-east-1", AccessKeyID: "AKIASOURCE", SecretAccessKey: "s",
		RoleARN: "arn:aws:iam::123456789012:role/finfocus", BaseEndpoint: sp.URL,
	})
	require.NoError(t, err)
	_, err = c.ListSavingsPlans(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int32(1), assumed.Load())
	assert.Contains(t, auth.Load(), "ASIAASSUMED")
}
