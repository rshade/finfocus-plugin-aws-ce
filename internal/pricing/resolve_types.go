package pricing

import (
	"context"

	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
)

var _ pluginsdk.ResolveResourceTypesProvider = (*Calculator)(nil)

// ResolveResourceTypes translates Terraform resource types into Pulumi type
// tokens from aws-public's shared table. Core asks the first plugin that both
// supports aws and advertises the capability, and caches the answer by
// Terraform type alone, so aws-ce answers exactly as aws-public does. Unknown
// types are omitted, and core falls back to its own conversion for them.
func (c *Calculator) ResolveResourceTypes(
	ctx context.Context,
	req *pbc.ResolveResourceTypesRequest,
) (*pbc.ResolveResourceTypesResponse, error) {
	logger := c.traceLogger(ctx)
	done := pluginsdk.LogOperation(logger, "ResolveResourceTypes")
	defer done()
	return c.typeRegistry.Resolve(req), nil
}
