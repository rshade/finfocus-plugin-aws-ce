package pricing

import (
	"context"
	"testing"

	"github.com/rshade/finfocus-plugin-aws-public/pkg/typeregistry"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
)

// Core caches a resolution by Terraform type alone, so aws-ce must answer with
// exactly the table aws-public serves.
func TestResolveResourceTypes_ServesSharedTable(t *testing.T) {
	t.Parallel()

	srv := pluginsdk.NewTestServer(t, NewCalculator())
	t.Cleanup(srv.Close)

	want := typeregistry.TerraformMappings()
	sourceTypes := make([]string, 0, len(want)+1)
	for tfType := range want {
		sourceTypes = append(sourceTypes, tfType)
	}
	sourceTypes = append(sourceTypes, "aws_not_a_real_type")

	resp, err := srv.Client().ResolveResourceTypes(context.Background(), &pbc.ResolveResourceTypesRequest{
		SourceFormat: pbc.SourceFormat_SOURCE_FORMAT_TERRAFORM,
		SourceTypes:  sourceTypes,
	})
	if err != nil {
		t.Fatalf("ResolveResourceTypes rpc: %v", err)
	}

	got := resp.GetMappings()
	if len(got) != len(want) {
		t.Fatalf("resolved %d types, want %d", len(got), len(want))
	}
	for tfType, token := range want {
		if got[tfType].GetPulumiToken() != token {
			t.Errorf("%s resolved to %q, want %q", tfType, got[tfType].GetPulumiToken(), token)
		}
	}
	if _, ok := got["aws_not_a_real_type"]; ok {
		t.Error("an unknown type was resolved; core should fall back for it")
	}
	if resp.GetExpiresAt() == nil {
		t.Error("expires_at caching hint is missing")
	}
}
