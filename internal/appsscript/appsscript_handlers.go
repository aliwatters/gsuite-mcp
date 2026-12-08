package appsscript

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// AppsScriptHandlerDeps carries the account resolver and service factory.
type AppsScriptHandlerDeps = common.HandlerDeps[AppsScriptService]

// InitDefaultAppsScriptHandlerDeps points the production handlers at appDeps.
func InitDefaultAppsScriptHandlerDeps(appDeps *common.Deps) {
	DefaultAppsScriptHandlerDeps = common.NewDefaultHandlerDeps(NewAppsScriptService, appDeps)
}

// DefaultAppsScriptHandlerDeps is the production dependency set.
var DefaultAppsScriptHandlerDeps = common.NewDefaultHandlerDeps(NewAppsScriptService)

// ResolveAppsScriptServiceOrError returns a service or an MCP error result.
func ResolveAppsScriptServiceOrError(ctx context.Context, request *mcp.CallToolRequest, deps *AppsScriptHandlerDeps) (AppsScriptService, *mcp.CallToolResult, bool) {
	return common.ResolveServiceOrError(ctx, request, deps, DefaultAppsScriptHandlerDeps)
}
