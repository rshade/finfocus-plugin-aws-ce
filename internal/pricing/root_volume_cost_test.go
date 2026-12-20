package pricing

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/aws/smithy-go"
	"github.com/rs/zerolog"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type rootVolumeMockCE struct {
	mu           sync.Mutex
	calls        []*costexplorer.GetCostAndUsageWithResourcesInput
	amountsByID  map[string]string
	errByService map[string]error
	blockService map[string]chan struct{}
}

func (m *rootVolumeMockCE) GetCostAndUsage(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
	return &costexplorer.GetCostAndUsageOutput{}, nil
}

func (m *rootVolumeMockCE) GetCostAndUsageWithResources(ctx context.Context, in *costexplorer.GetCostAndUsageWithResourcesInput, _ ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageWithResourcesOutput, error) {
	m.mu.Lock()
	m.calls = append(m.calls, in)
	m.mu.Unlock()

	for _, svc := range serviceNames(in.Filter) {
		if err := m.errByService[svc]; err != nil {
			return nil, err
		}
		if release := m.blockService[svc]; release != nil {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}

	var groups []types.Group
	for _, id := range resourceIDs(in.Filter) {
		amt, ok := m.amountsByID[id]
		if !ok {
			continue
		}
		groups = append(groups, types.Group{
			Keys: []string{id},
			Metrics: map[string]types.MetricValue{
				"UnblendedCost": {Amount: aws.String(amt), Unit: aws.String("USD")},
			},
		})
	}
	return &costexplorer.GetCostAndUsageWithResourcesOutput{
		ResultsByTime: []types.ResultByTime{{
			TimePeriod: &types.DateInterval{
				Start: in.TimePeriod.Start,
				End:   in.TimePeriod.End,
			},
			Groups: groups,
		}},
	}, nil
}

func (m *rootVolumeMockCE) GetDimensionValues(context.Context, *costexplorer.GetDimensionValuesInput, ...func(*costexplorer.Options)) (*costexplorer.GetDimensionValuesOutput, error) {
	return &costexplorer.GetDimensionValuesOutput{}, nil
}

func (m *rootVolumeMockCE) GetCostForecast(context.Context, *costexplorer.GetCostForecastInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostForecastOutput, error) {
	return &costexplorer.GetCostForecastOutput{}, nil
}

func (m *rootVolumeMockCE) GetAnomalies(context.Context, *costexplorer.GetAnomaliesInput, ...func(*costexplorer.Options)) (*costexplorer.GetAnomaliesOutput, error) {
	return &costexplorer.GetAnomaliesOutput{}, nil
}

func newRootVolumeTestCalc(mock *rootVolumeMockCE) *Calculator {
	calc := NewCalculatorWithClient(client.NewClientWithAPI(mock, "us-east-1"))
	calc.logger = zerolog.New(io.Discard)
	calc.batcher = newResourceBatcher(0)
	return calc
}

func sumActualCost(results []*pbc.ActualCostResult) float64 {
	var total float64
	for _, r := range results {
		total += r.GetCost()
	}
	return total
}

func attrsFromMap(t *testing.T, m map[string]any) *structpb.Struct {
	t.Helper()
	s, err := structpb.NewStruct(m)
	require.NoError(t, err)
	return s
}

func TestActualCostIncludesRootVolume(t *testing.T) {
	const (
		instID = "i-01111111111111111"
		volID  = "vol-02222222222222222"
	)
	start, end := recentCostWindow()

	for _, tc := range []struct {
		name  string
		attrs map[string]any
	}{
		{
			name: "object",
			attrs: map[string]any{
				"rootBlockDevice": map[string]any{"volumeId": volID},
			},
		},
		{
			name: "one_item_list",
			attrs: map[string]any{
				"rootBlockDevice": []any{map[string]any{"volumeId": volID}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &rootVolumeMockCE{
				amountsByID: map[string]string{
					instID: "2.4960",
					volID:  "0.2581",
				},
			}
			calc := newRootVolumeTestCalc(mock)
			req := &pbc.GetActualCostRequest{
				ResourceId:       instID,
				Start:            timestamppb.New(start),
				End:              timestamppb.New(end),
				BillingAccountId: "123456789012",
				Resource: &pbc.ResourceDescriptor{
					Provider:     "aws",
					ResourceType: pulumiEC2InstanceType,
					Id:           instID,
					Attributes:   attrsFromMap(t, tc.attrs),
				},
			}
			resp, err := calc.GetActualCost(context.Background(), req)
			require.NoError(t, err)
			require.InDelta(t, 2.7541, sumActualCost(resp.GetResults()), 1e-6)
			require.Len(t, resp.GetResults(), 2)

			var gotInst, gotVol *pbc.ActualCostResult
			for _, row := range resp.GetResults() {
				switch row.GetSource() {
				case PluginName:
					gotInst = row
				case rootVolumeSource:
					gotVol = row
				}
			}
			require.NotNil(t, gotInst)
			require.NotNil(t, gotVol)
			require.InDelta(t, 2.4960, gotInst.GetCost(), 1e-6)
			require.InDelta(t, 0.2581, gotVol.GetCost(), 1e-6)
			require.Equal(t, ebsVolumeServiceName, gotVol.GetFocusRecord().GetServiceName())
			require.Equal(t, "aws:ebs/volume:Volume", gotVol.GetFocusRecord().GetResourceType())
			require.Equal(t, volID, gotVol.GetFocusRecord().GetResourceId())

			calls := len(mock.calls)
			cached, err := calc.GetActualCost(context.Background(), req)
			require.NoError(t, err)
			require.Len(t, mock.calls, calls, "second call must be a cache hit")
			require.True(t, proto.Equal(resp, cached), "cache hit must tag rows like a miss")
		})
	}
}

func TestActualCostRootVolumeUnchangedInputs(t *testing.T) {
	const instID = "i-01111111111111111"
	start, end := recentCostWindow()

	for _, tc := range []struct {
		name  string
		tags  map[string]string
		attrs map[string]any
	}{
		{name: "no_attributes"},
		{
			name:  "non_vol_id",
			attrs: map[string]any{"rootBlockDevice": map[string]any{"volumeId": "snap-0123456789abcdef0"}},
		},
		{
			name: "multi_item_list",
			attrs: map[string]any{"rootBlockDevice": []any{
				map[string]any{"volumeId": "vol-01111111111111111"},
				map[string]any{"volumeId": "vol-02222222222222222"},
			}},
		},
		{
			name:  "collapsed_tag_string_ignored",
			tags:  map[string]string{"rootBlockDevice": "{volumeId:vol-0123456789abcdef0}"},
			attrs: nil,
		},
		{
			name: "ebs_block_devices_ignored",
			attrs: map[string]any{
				"ebsBlockDevices": []any{map[string]any{"volumeId": "vol-03333333333333333"}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &rootVolumeMockCE{amountsByID: map[string]string{instID: "2.4960"}}
			calc := newRootVolumeTestCalc(mock)
			var attrs *structpb.Struct
			if tc.attrs != nil {
				attrs = attrsFromMap(t, tc.attrs)
			}
			req := &pbc.GetActualCostRequest{
				ResourceId: instID,
				Start:      timestamppb.New(start),
				End:        timestamppb.New(end),
				Tags:       tc.tags,
				Resource: &pbc.ResourceDescriptor{
					Provider:     "aws",
					ResourceType: pulumiEC2InstanceType,
					Id:           instID,
					Tags:         tc.tags,
					Attributes:   attrs,
				},
			}
			resp, err := calc.GetActualCost(context.Background(), req)
			require.NoError(t, err)
			require.InDelta(t, 2.4960, sumActualCost(resp.GetResults()), 1e-6)
			require.Len(t, mock.calls, 1)
			require.Equal(t, []string{"Amazon Elastic Compute Cloud - Compute"}, serviceNames(mock.calls[0].Filter))
		})
	}
}

func TestActualCostStoppedInstanceReturnsVolumeOnly(t *testing.T) {
	const (
		instID = "i-01111111111111111"
		volID  = "vol-02222222222222222"
	)
	start, end := recentCostWindow()
	mock := &rootVolumeMockCE{
		amountsByID: map[string]string{
			volID: "0.2581",
		},
	}
	calc := newRootVolumeTestCalc(mock)
	req := &pbc.GetActualCostRequest{
		ResourceId: instID,
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
		Resource: &pbc.ResourceDescriptor{
			Provider:     "aws",
			ResourceType: pulumiEC2InstanceType,
			Id:           instID,
			Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": volID}}),
		},
	}
	resp, err := calc.GetActualCost(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, resp.GetResults(), 1)
	require.Equal(t, rootVolumeSource, resp.GetResults()[0].GetSource())
	require.InDelta(t, 0.2581, resp.GetResults()[0].GetCost(), 1e-6)
}

func TestActualCostRootVolumeFailureNotCached(t *testing.T) {
	const (
		instID = "i-01111111111111111"
		volID  = "vol-02222222222222222"
	)
	for name, failing := range map[string]string{
		"volume":  ebsVolumeServiceName,
		"compute": "Amazon Elastic Compute Cloud - Compute",
	} {
		t.Run(name, func(t *testing.T) {
			start, end := recentCostWindow()
			mock := &rootVolumeMockCE{
				amountsByID: map[string]string{
					instID: "2.4960",
					volID:  "0.2581",
				},
				errByService: map[string]error{failing: errors.New("boom")},
			}
			calc := newRootVolumeTestCalc(mock)
			req := &pbc.GetActualCostRequest{
				ResourceId: instID,
				Start:      timestamppb.New(start),
				End:        timestamppb.New(end),
				Resource: &pbc.ResourceDescriptor{
					Provider:     "aws",
					ResourceType: pulumiEC2InstanceType,
					Id:           instID,
					Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": volID}}),
				},
			}
			_, err := calc.GetActualCost(context.Background(), req)
			require.Error(t, err)
			if failing == ebsVolumeServiceName {
				require.ErrorContains(t, err, volID)
			}

			// Retry after the transient failure clears: it must hit AWS and return the full total.
			mock.errByService = nil
			resp, err := calc.GetActualCost(context.Background(), req)
			require.NoError(t, err)
			require.InDelta(t, 2.7541, sumActualCost(resp.GetResults()), 1e-6)
			require.Len(t, mock.calls, 4)
		})
	}
}

func TestActualCostRootVolumeNoData(t *testing.T) {
	const (
		instID = "i-01111111111111111"
		volID  = "vol-02222222222222222"
	)
	tests := map[string]struct {
		amounts map[string]string
		want    float64
		wantErr codes.Code
	}{
		"volume has no rows": {amounts: map[string]string{instID: "2.4960"}, want: 2.4960},
		"neither has rows":   {amounts: map[string]string{}, wantErr: codes.NotFound},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			start, end := recentCostWindow()
			calc := newRootVolumeTestCalc(&rootVolumeMockCE{amountsByID: tc.amounts})
			resp, err := calc.GetActualCost(context.Background(), &pbc.GetActualCostRequest{
				ResourceId: instID,
				Start:      timestamppb.New(start),
				End:        timestamppb.New(end),
				Resource: &pbc.ResourceDescriptor{
					Provider:     "aws",
					ResourceType: pulumiEC2InstanceType,
					Id:           instID,
					Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": volID}}),
				},
			})
			if tc.wantErr != codes.OK {
				require.Equal(t, tc.wantErr, status.Code(err))
				return
			}
			require.NoError(t, err)
			require.Len(t, resp.GetResults(), 1)
			require.Equal(t, PluginName, resp.GetResults()[0].GetSource())
			require.InDelta(t, tc.want, resp.GetResults()[0].GetCost(), 1e-6)
		})
	}
}

func TestActualCostRootVolumeKeepsARNAccount(t *testing.T) {
	const (
		account = "123456789012"
		instID  = "i-01111111111111111"
		volID   = "vol-02222222222222222"
	)
	start, end := recentCostWindow()
	mock := &rootVolumeMockCE{amountsByID: map[string]string{instID: "2.4960", volID: "0.2581"}}
	calc := newRootVolumeTestCalc(mock)
	resp, err := calc.GetActualCost(context.Background(), &pbc.GetActualCostRequest{
		ResourceId: instID,
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
		Resource: &pbc.ResourceDescriptor{
			Provider:     "aws",
			ResourceType: pulumiEC2InstanceType,
			Id:           instID,
			Arn:          "arn:aws:ec2:us-east-1:" + account + ":instance/" + instID,
			Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": volID}}),
		},
	})
	require.NoError(t, err)
	require.InDelta(t, 2.7541, sumActualCost(resp.GetResults()), 1e-6)
	require.Len(t, mock.calls, 2)
	for _, call := range mock.calls {
		require.Contains(t, dimensionValuesOf(call.Filter, types.DimensionLinkedAccount), account)
	}
}

func TestActualCostCacheKeyIncludesRootVolumeID(t *testing.T) {
	const (
		instID = "i-01111111111111111"
		volA   = "vol-0aaaaaaaaaaaaaaaa"
		volB   = "vol-0bbbbbbbbbbbbbbbb"
	)
	start, end := recentCostWindow()
	mkReq := func(vol string) *pbc.GetActualCostRequest {
		var attrs *structpb.Struct
		if vol != "" {
			attrs = attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": vol}})
		}
		return &pbc.GetActualCostRequest{
			ResourceId: instID,
			Start:      timestamppb.New(start),
			End:        timestamppb.New(end),
			Resource: &pbc.ResourceDescriptor{
				Provider:     "aws",
				ResourceType: pulumiEC2InstanceType,
				Id:           instID,
				Attributes:   attrs,
			},
		}
	}
	calc := NewCalculator()
	planNone, err := calc.planCostQuery(zerolog.Nop(), mkReq(""))
	require.NoError(t, err)
	planA, err := calc.planCostQuery(zerolog.Nop(), mkReq(volA))
	require.NoError(t, err)
	planB, err := calc.planCostQuery(zerolog.Nop(), mkReq(volB))
	require.NoError(t, err)

	keyNone := actualCostCacheKey(planNone, mkReq(""))
	keyA := actualCostCacheKey(planA, mkReq(volA))
	keyB := actualCostCacheKey(planB, mkReq(volB))
	require.NotEqual(t, keyNone, keyA)
	require.NotEqual(t, keyA, keyB)
	require.Contains(t, keyA, volA)
	require.Contains(t, keyB, volB)
}

func TestBatchCostRootVolumeMatchesSingleAndSharesQuery(t *testing.T) {
	const (
		inst1 = "i-01111111111111111"
		vol1  = "vol-01111111111111111"
		inst2 = "i-02222222222222222"
		vol2  = "vol-02222222222222222"
	)
	start, end := recentCostWindow()
	mock := &rootVolumeMockCE{
		amountsByID: map[string]string{
			inst1: "2.4960",
			vol1:  "0.2581",
			inst2: "2.7840",
			vol2:  "0.2581",
		},
	}
	calc := NewCalculatorWithClient(client.NewClientWithAPI(mock, "us-east-1"))
	calc.cache = nil
	calc.logger = zerolog.New(io.Discard)
	calc.batcher = newResourceBatcher(100 * time.Millisecond)

	desc1 := &pbc.ResourceDescriptor{
		Provider:     "aws",
		ResourceType: pulumiEC2InstanceType,
		Id:           inst1,
		Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": vol1}}),
	}
	desc2 := &pbc.ResourceDescriptor{
		Provider:     "aws",
		ResourceType: pulumiEC2InstanceType,
		Id:           inst2,
		Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": []any{map[string]any{"volumeId": vol2}}}),
	}

	srv := pluginsdk.NewTestServer(t, calc)
	defer srv.Close()

	batchResp, err := srv.Client().BatchCost(context.Background(), &pbc.BatchCostRequest{
		QueryType: pbc.CostQueryType_COST_QUERY_TYPE_ACTUAL,
		Start:     timestamppb.New(start),
		End:       timestamppb.New(end),
		Resources: []*pbc.ResourceDescriptor{desc1, desc2},
	})
	require.NoError(t, err)
	require.Len(t, batchResp.GetResults(), 2)
	for _, r := range batchResp.GetResults() {
		require.Nil(t, r.GetError())
	}
	require.InDelta(t, 2.7541, sumActualCost(batchResp.GetResults()[0].GetCostData().GetActualCost().GetResults()), 1e-6)
	require.InDelta(t, 3.0421, sumActualCost(batchResp.GetResults()[1].GetCostData().GetActualCost().GetResults()), 1e-6)

	var computeQueries, volumeQueries atomic.Int32
	mock.mu.Lock()
	for _, c := range mock.calls {
		for _, svc := range serviceNames(c.Filter) {
			switch svc {
			case "Amazon Elastic Compute Cloud - Compute":
				computeQueries.Add(1)
				require.ElementsMatch(t, []string{inst1, inst2}, resourceIDs(c.Filter))
			case ebsVolumeServiceName:
				volumeQueries.Add(1)
				require.ElementsMatch(t, []string{vol1, vol2}, resourceIDs(c.Filter))
			}
		}
	}
	mock.mu.Unlock()
	require.Equal(t, int32(1), computeQueries.Load())
	require.Equal(t, int32(1), volumeQueries.Load())

	// Single-resource path returns the exact same total.
	singleCalc := newRootVolumeTestCalc(mock)
	singleResp, err := singleCalc.GetActualCost(context.Background(), &pbc.GetActualCostRequest{
		ResourceId: inst1,
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
		Resource:   desc1,
	})
	require.NoError(t, err)
	require.InDelta(t,
		sumActualCost(batchResp.GetResults()[0].GetCostData().GetActualCost().GetResults()),
		sumActualCost(singleResp.GetResults()),
		1e-6,
	)
}

func TestActualCostRootVolumeTypedErrorNamesVolume(t *testing.T) {
	const (
		instID = "i-01111111111111111"
		volID  = "vol-02222222222222222"
	)
	start, end := recentCostWindow()
	calc := newRootVolumeTestCalc(&rootVolumeMockCE{
		amountsByID:  map[string]string{instID: "2.4960", volID: "0.2581"},
		errByService: map[string]error{ebsVolumeServiceName: &smithy.GenericAPIError{Code: "DataUnavailableException", Message: "secret detail"}},
	})
	_, err := calc.GetActualCost(context.Background(), &pbc.GetActualCostRequest{
		ResourceId: instID,
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
		Resource: &pbc.ResourceDescriptor{
			Provider:     "aws",
			ResourceType: pulumiEC2InstanceType,
			Id:           instID,
			Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": volID}}),
		},
	})
	require.Equal(t, codes.NotFound, status.Code(err))
	require.ErrorContains(t, err, volID)
	require.NotContains(t, err.Error(), "secret detail")
}

func TestActualCostRootVolumeMalformedARNFallback(t *testing.T) {
	const (
		instID = "i-01111111111111111"
		volID  = "vol-02222222222222222"
	)
	start, end := recentCostWindow()
	mock := &rootVolumeMockCE{amountsByID: map[string]string{instID: "2.4960", volID: "0.2581"}}
	resp, err := newRootVolumeTestCalc(mock).GetActualCost(context.Background(), &pbc.GetActualCostRequest{
		ResourceId: instID,
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
		Resource: &pbc.ResourceDescriptor{
			Provider:     "aws",
			ResourceType: pulumiEC2InstanceType,
			Id:           instID,
			Arn:          "not-an-arn",
			Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": volID}}),
		},
	})
	require.NoError(t, err)
	require.InDelta(t, 2.7541, sumActualCost(resp.GetResults()), 1e-6)
	require.Len(t, mock.calls, 2)
}

func TestActualCostStandaloneVolumeIgnoresRootDeviceAttributes(t *testing.T) {
	const (
		volID   = "vol-0aaaaaaaaaaaaaaaa"
		otherID = "vol-0bbbbbbbbbbbbbbbb"
	)
	start, end := recentCostWindow()
	mock := &rootVolumeMockCE{amountsByID: map[string]string{volID: "0.2581", otherID: "9.9999"}}
	resp, err := newRootVolumeTestCalc(mock).GetActualCost(context.Background(), &pbc.GetActualCostRequest{
		ResourceId: volID,
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
		Resource: &pbc.ResourceDescriptor{
			Provider:     "aws",
			ResourceType: "aws:ebs/volume:Volume",
			Id:           volID,
			Arn:          "arn:aws:ec2:us-east-1:123456789012:volume/" + volID,
			Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": otherID}}),
		},
	})
	require.NoError(t, err)
	require.Len(t, mock.calls, 1)
	require.Equal(t, []string{volID}, resourceIDs(mock.calls[0].Filter))
	require.Len(t, resp.GetResults(), 1)
	require.Equal(t, PluginName, resp.GetResults()[0].GetSource())
	require.InDelta(t, 0.2581, resp.GetResults()[0].GetCost(), 1e-6)
}

func TestActualCostRootVolumeFailureCancelsSibling(t *testing.T) {
	const (
		instID  = "i-01111111111111111"
		volID   = "vol-02222222222222222"
		compute = "Amazon Elastic Compute Cloud - Compute"
	)
	tests := map[string]struct {
		failing, blocked string
		want             []string
	}{
		"compute fails while volume hangs": {failing: compute, blocked: ebsVolumeServiceName, want: []string{"compute down"}},
		"volume fails while compute hangs": {failing: ebsVolumeServiceName, blocked: compute, want: []string{"volume down", volID}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			start, end := recentCostWindow()
			calc := newRootVolumeTestCalc(&rootVolumeMockCE{
				amountsByID:  map[string]string{instID: "2.4960", volID: "0.2581"},
				errByService: map[string]error{tc.failing: errors.New(map[string]string{compute: "compute down", ebsVolumeServiceName: "volume down"}[tc.failing])},
				blockService: map[string]chan struct{}{tc.blocked: release},
			})
			done := make(chan error, 1)
			go func() {
				_, err := calc.GetActualCost(context.Background(), &pbc.GetActualCostRequest{
					ResourceId: instID,
					Start:      timestamppb.New(start),
					End:        timestamppb.New(end),
					Resource: &pbc.ResourceDescriptor{
						Provider:     "aws",
						ResourceType: pulumiEC2InstanceType,
						Id:           instID,
						Attributes:   attrsFromMap(t, map[string]any{"rootBlockDevice": map[string]any{"volumeId": volID}}),
					},
				})
				done <- err
			}()
			select {
			case err := <-done:
				for _, want := range tc.want {
					require.ErrorContains(t, err, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("a failed lookup must not wait for its sibling")
			}
		})
	}
}

func TestPerRequestGenericFailureNamesRootVolume(t *testing.T) {
	const volID = "vol-02222222222222222"
	msg, ok := perRequestAWSFailure(true, &rootVolumeError{volumeID: volID, err: errors.New("dial tcp: role arn:aws:iam::123456789012:role/x")})
	require.True(t, ok)
	require.Equal(t, "retrieving costs failed for root volume "+volID, msg)
}
