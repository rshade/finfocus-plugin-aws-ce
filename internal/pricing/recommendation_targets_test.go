package pricing

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/rs/zerolog"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"github.com/stretchr/testify/require"
)

func TestRecommendationMatchesPulumiStackTarget(t *testing.T) {
	pages := rightsizingFixture()
	details := pages[0].RightsizingRecommendations[0].CurrentInstance.ResourceDetails.EC2ResourceDetails
	details.Region = aws.String("US East (N. Virginia)")
	recs := mapRightsizingRecommendations(zerolog.Nop(), pages)
	require.Len(t, recs, 1)

	target := &pbc.ResourceDescriptor{
		Id:           "urn:pulumi:dev::demo::aws:ec2/instance:Instance::web",
		Provider:     "aws",
		ResourceType: "aws:ec2/instance:Instance",
		Sku:          "m5.large",
		Region:       "us-east-1",
		Tags:         map[string]string{"pulumi:cloudId": "i-123", "instanceType": "m5.large", "tags.Name": "web"},
	}
	require.True(t, recommendationStrictMatch(recs[0], nil, []*pbc.ResourceDescriptor{target}))

	fromPreview := &pbc.ResourceDescriptor{
		Id:           "urn:pulumi:dev::demo::aws:ec2/instance:Instance::web",
		Provider:     "aws",
		ResourceType: "aws:ec2/instance:Instance",
		Region:       "us-east-1",
		Tags:         map[string]string{"id": pulumiUnknownValue, "arn": "arn:aws:ec2:us-east-1:123:instance/i-0abc123def4567890"},
	}
	pages[0].RightsizingRecommendations[0].CurrentInstance.ResourceId = aws.String("i-0abc123def4567890")
	previewRecs := mapRightsizingRecommendations(zerolog.Nop(), pages)
	require.True(t, recommendationStrictMatch(previewRecs[0], nil, []*pbc.ResourceDescriptor{fromPreview}))

	other := &pbc.ResourceDescriptor{
		Id:           "urn:pulumi:dev::demo::aws:ec2/instance:Instance::db",
		Provider:     "aws",
		ResourceType: "aws:ec2/instance:Instance",
		Tags:         map[string]string{"pulumi:cloudId": "i-456"},
	}
	require.False(t, recommendationStrictMatch(recs[0], nil, []*pbc.ResourceDescriptor{other}))
}
