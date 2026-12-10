package pricing

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/stretchr/testify/require"
)

const stackVolumeID = "vol-0123456789abcdef0"

func serviceNames(e *types.Expression) []string {
	if e == nil {
		return nil
	}
	var out []string
	if e.Dimensions != nil && e.Dimensions.Key == types.DimensionService {
		out = append(out, e.Dimensions.Values...)
	}
	for i := range e.And {
		out = append(out, serviceNames(&e.And[i])...)
	}
	return out
}

func TestActualCostEBSVolumeARN(t *testing.T) {
	start, end := recentCostWindow()
	calc, mockAPI := newClassifiedCalc()
	arn := "arn:aws:ec2:us-east-1:123456789012:volume/" + stackVolumeID
	_, err := calc.GetActualCost(context.Background(), costRequest(stackVolumeID, arn, start, end, nil))
	require.NoError(t, err)
	require.Len(t, mockAPI.resourceCalls, 1)
	require.Equal(t, []string{stackVolumeID}, resourceIDs(mockAPI.resourceCalls[0].Filter))
	require.Equal(t, []string{"EC2 - Other"}, serviceNames(mockAPI.resourceCalls[0].Filter))
}
