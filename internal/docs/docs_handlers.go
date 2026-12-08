package docs

import (
	"context"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/docs/v1"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// Type alias using generic types from common package.
type DocsHandlerDeps = common.HandlerDeps[DocsService]

// NewDocsService creates a DocsService from an authenticated HTTP client.
func NewDocsService(ctx context.Context, client *http.Client) (DocsService, error) {
	srv, err := docs.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("creating docs service: %w", err)
	}
	driveSrv, err := drive.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("creating drive service for docs: %w", err)
	}
	return NewRealDocsServiceWithHTTP(srv, driveSrv, client), nil
}

// InitDefaultDocsHandlerDeps initializes the default Docs handler deps with explicit deps,
// avoiding reliance on the global singleton at call time.
func InitDefaultDocsHandlerDeps(appDeps *common.Deps) {
	DefaultDocsHandlerDeps = common.NewDefaultHandlerDeps(NewDocsService, appDeps)
}

// DefaultDocsHandlerDeps holds the default dependencies for production use.
// Initialize with InitDefaultDocsHandlerDeps after SetDeps to pass deps explicitly.
var DefaultDocsHandlerDeps = common.NewDefaultHandlerDeps(NewDocsService)

// ResolveDocsServiceOrError resolves a Docs service, returning an MCP error result on failure.
func ResolveDocsServiceOrError(ctx context.Context, request *mcp.CallToolRequest, deps *DocsHandlerDeps) (DocsService, *mcp.CallToolResult, bool) {
	return common.ResolveServiceOrError(ctx, request, deps, DefaultDocsHandlerDeps)
}
