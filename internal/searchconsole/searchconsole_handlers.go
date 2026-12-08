package searchconsole

import (
	"context"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/option"
	scapi "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// SearchConsoleHandlerDeps carries the account resolver and service factory.
type SearchConsoleHandlerDeps = common.HandlerDeps[SearchConsoleService]

// NewSearchConsoleService builds a Search Console client from an authenticated HTTP client.
func NewSearchConsoleService(ctx context.Context, client *http.Client) (SearchConsoleService, error) {
	srv, err := scapi.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("creating search console service: %w", err)
	}
	return NewRealSearchConsoleService(srv), nil
}

// InitDefaultSearchConsoleHandlerDeps points the production handlers at appDeps.
func InitDefaultSearchConsoleHandlerDeps(appDeps *common.Deps) {
	DefaultSearchConsoleHandlerDeps = common.NewDefaultHandlerDeps(NewSearchConsoleService, appDeps)
}

// DefaultSearchConsoleHandlerDeps is the production dependency set.
var DefaultSearchConsoleHandlerDeps = common.NewDefaultHandlerDeps(NewSearchConsoleService)

// ResolveSearchConsoleServiceOrError returns a service or an MCP error result.
func ResolveSearchConsoleServiceOrError(ctx context.Context, request *mcp.CallToolRequest, deps *SearchConsoleHandlerDeps) (SearchConsoleService, *mcp.CallToolResult, bool) {
	return common.ResolveServiceOrError(ctx, request, deps, DefaultSearchConsoleHandlerDeps)
}
