package analytics

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// AnalyticsHandlerDeps carries the account resolver and Analytics service factory.
type AnalyticsHandlerDeps = common.HandlerDeps[AnalyticsService]

// DefaultAnalyticsHandlerDeps is the production dependency set for Analytics handlers.
var DefaultAnalyticsHandlerDeps = common.NewDefaultHandlerDeps(NewAnalyticsService)

// InitDefaultAnalyticsHandlerDeps points production handlers at appDeps.
func InitDefaultAnalyticsHandlerDeps(appDeps *common.Deps) {
	DefaultAnalyticsHandlerDeps = common.NewDefaultHandlerDeps(NewAnalyticsService, appDeps)
}

// ResolveAnalyticsServiceOrError resolves an authenticated AnalyticsService or returns an MCP error result.
func ResolveAnalyticsServiceOrError(ctx context.Context, request *mcp.CallToolRequest, deps *AnalyticsHandlerDeps) (AnalyticsService, *mcp.CallToolResult, bool) {
	return common.ResolveServiceOrError(ctx, request, deps, DefaultAnalyticsHandlerDeps)
}
