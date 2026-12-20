package pricing

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestActualCostEC2FocusIdentity(t *testing.T) {
	page := strings.ReplaceAll(okPage, `"Amazon Simple Storage Service"`, `"`+bareInstanceID+`"`)
	f := newFakeCE(t, []json.RawMessage{json.RawMessage(page)})
	ce, err := client.NewClient(context.Background(), client.Config{Region: "us-east-1", BaseEndpoint: f.srv.URL, AccessKeyID: "test", SecretAccessKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	server := pluginsdk.NewTestServer(t, NewCalculatorWithClient(ce))
	defer server.Close()
	start, end := recentCostWindow()
	req := costRequest(bareInstanceID, resourceQueryEC2ARN, start, end, nil)
	req.BillingAccountId = "123456789012"
	// Both the fresh response and cache hit must retain the same identities.
	for range 2 {
		resp, callErr := server.Client().GetActualCost(context.Background(), req)
		if callErr != nil {
			t.Fatal(callErr)
		}
		record := resp.GetResults()[0].GetFocusRecord()
		if record.GetServiceName() != "Amazon Elastic Compute Cloud - Compute" {
			t.Errorf("service name = %q", record.GetServiceName())
		}
		if record.GetResourceId() != bareInstanceID || record.GetExtendedColumns()["group_key"] != bareInstanceID {
			t.Errorf("lost EC2 identity: %v", record)
		}
		if err := pluginsdk.ValidateFocusRecord(record); err != nil {
			t.Fatal(err)
		}
	}
}

func TestActualCostRejectsInvalidFocusInput(t *testing.T) {
	for _, tc := range []struct{ name, page, resourceID string }{
		{"missing currency", strings.ReplaceAll(okPage, `"Unit":"USD"`, `"Unit":""`), "contract-focus"},
		{"missing group identity", strings.ReplaceAll(okPage, `"Keys":["Amazon Simple Storage Service"]`, `"Keys":[]`), "contract-focus"},
		{"missing EC2 group identity", strings.ReplaceAll(okPage, `"Keys":["Amazon Simple Storage Service"]`, `"Keys":[]`), bareInstanceID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeCE(t, []json.RawMessage{json.RawMessage(tc.page)})
			ce, err := client.NewClient(context.Background(), client.Config{Region: "us-east-1", BaseEndpoint: f.srv.URL, AccessKeyID: "test", SecretAccessKey: "test"})
			if err != nil {
				t.Fatal(err)
			}
			server := pluginsdk.NewTestServer(t, NewCalculatorWithClient(ce))
			defer server.Close()
			start, end := recentCostWindow()
			req := costRequest(tc.resourceID, "", start, end, nil)
			req.BillingAccountId = "123456789012"
			resp, err := server.Client().GetActualCost(context.Background(), req)
			if status.Code(err) != codes.Internal || resp != nil {
				t.Fatalf("invalid FOCUS data must fail: response=%v error=%v", resp, err)
			}
			if !strings.Contains(status.Convert(err).Message(), "FOCUS") {
				t.Fatalf("missing translation error context: %v", err)
			}
		})
	}
}

func TestFocusRecordDescribesTheQueriedResource(t *testing.T) {
	const functionARN = "arn:aws:lambda:us-east-1:123456789012:function:web"
	start, end := recentCostWindow()
	for _, tc := range []struct {
		name         string
		arn          string
		resourceType string
		wantService  string
		wantType     string
	}{
		{name: "EC2 instance", arn: resourceQueryEC2ARN, wantService: "Amazon Elastic Compute Cloud - Compute", wantType: "aws:ec2/instance:Instance"},
		{name: "EBS volume", arn: "arn:aws:ec2:us-east-1:123456789012:volume/" + stackVolumeID, wantService: "EC2 - Other", wantType: "aws:ebs/volume:Volume"},
		{name: "Lambda function", arn: functionARN, resourceType: "aws:lambda/function:Function", wantService: "AWS Lambda", wantType: "aws:lambda/function:Function"},
		{name: "Lambda function without a type", arn: functionARN, wantService: "AWS Lambda"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calc := NewCalculator()
			req := costRequest("", tc.arn, start, end, nil)
			if tc.resourceType != "" {
				req.Resource = &pbc.ResourceDescriptor{Provider: "aws", ResourceType: tc.resourceType}
			}
			plan, err := calc.planCostQuery(zerolog.Nop(), req)
			require.NoError(t, err)

			entry := CostEntry{Timestamp: start, PeriodEnd: end, Amount: 2.5, Currency: "USD", Service: plan.resourceID, SavingsPlanARN: savingsPlanKey}
			resp, err := calc.buildResponse([]CostEntry{entry}, end, focusAccounts{plugin: "210987654321", resource: plan.accountID}, plan)
			require.NoError(t, err)

			record := resp.GetResults()[0].GetFocusRecord()
			require.NoError(t, pluginsdk.ValidateFocusRecord(record))
			assert.Equal(t, tc.wantService, record.GetServiceName())
			assert.Equal(t, tc.wantType, record.GetResourceType())
			assert.Equal(t, plan.resourceID, record.GetResourceId())
		})
	}
}
