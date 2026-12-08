package forms

import (
	"context"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/forms/v1"
	"google.golang.org/api/option"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// Type alias using generic types from common package.
type FormsHandlerDeps = common.HandlerDeps[FormsService]

// NewFormsService creates a FormsService from an authenticated HTTP client.
func NewFormsService(ctx context.Context, client *http.Client) (FormsService, error) {
	srv, err := forms.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("creating forms service: %w", err)
	}
	return NewRealFormsService(srv), nil
}

// InitDefaultFormsHandlerDeps initializes the default Forms handler deps with explicit deps.
func InitDefaultFormsHandlerDeps(appDeps *common.Deps) {
	DefaultFormsHandlerDeps = common.NewDefaultHandlerDeps(NewFormsService, appDeps)
}

// DefaultFormsHandlerDeps holds the default dependencies for production use.
var DefaultFormsHandlerDeps = common.NewDefaultHandlerDeps(NewFormsService)

// ResolveFormsServiceOrError resolves a Forms service, returning an MCP error result on failure.
func ResolveFormsServiceOrError(ctx context.Context, request *mcp.CallToolRequest, deps *FormsHandlerDeps) (FormsService, *mcp.CallToolResult, bool) {
	return common.ResolveServiceOrError(ctx, request, deps, DefaultFormsHandlerDeps)
}
