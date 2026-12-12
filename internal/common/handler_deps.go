package common

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ServiceFactory creates services of type S for a given email.
type ServiceFactory[S any] interface {
	CreateService(ctx context.Context, email string) (S, error)
}

// HandlerDeps contains dependencies for tool handlers, parameterized by service type.
// This allows for dependency injection in tests.
type HandlerDeps[S any] struct {
	EmailResolver  func(request *mcp.CallToolRequest) (string, error)
	ServiceFactory ServiceFactory[S]
}

// getServiceWithDeps resolves the email from the request and creates a service.
func getServiceWithDeps[S any](ctx context.Context, request *mcp.CallToolRequest, deps *HandlerDeps[S], defaultDeps *HandlerDeps[S]) (S, error) {
	if deps == nil {
		deps = defaultDeps
	}

	email, err := deps.EmailResolver(request)
	if err != nil {
		var zero S
		return zero, err
	}

	return deps.ServiceFactory.CreateService(ctx, email)
}

// MarshalToolResult marshals the result to JSON and returns an MCP tool result.
func MarshalToolResult(result any) (*mcp.CallToolResult, error) {
	jsonData, err := json.Marshal(result)
	if err != nil {
		return NewToolResultError(fmt.Sprintf("Error encoding response: %v", err)), nil
	}

	return NewToolResultText(string(jsonData)), nil
}

// ServiceConstructor creates a service S from a context and HTTP client.
type ServiceConstructor[S any] func(ctx context.Context, client *http.Client) (S, error)

// NewDefaultHandlerDeps creates production HandlerDeps using ResolveAccountFromRequest
// and a serviceFactory backed by the provided deps. If deps is nil, the factory
// falls back to GetDeps() at call time for backward compatibility.
func NewDefaultHandlerDeps[S any](constructor ServiceConstructor[S], appDeps ...*Deps) *HandlerDeps[S] {
	return NewServiceHandlerDeps(inferServiceFromType[S](), constructor, appDeps...)
}

// NewServiceHandlerDeps creates production HandlerDeps tagged with an explicit service name.
func NewServiceHandlerDeps[S any](serviceName string, constructor ServiceConstructor[S], appDeps ...*Deps) *HandlerDeps[S] {
	var d *Deps
	if len(appDeps) > 0 {
		d = appDeps[0]
	}
	return &HandlerDeps[S]{
		EmailResolver: ResolveAccountFromRequest,
		ServiceFactory: &explicitServiceFactory[S]{
			Constructor: constructor,
			Deps:        d,
			ServiceName: serviceName,
		},
	}
}

// explicitServiceFactory uses an explicitly-provided *Deps rather than the global singleton.
// When Deps is nil it falls back to GetDeps() so existing callers are unaffected.
type explicitServiceFactory[S any] struct {
	Constructor ServiceConstructor[S]
	Deps        *Deps
	ServiceName string
}

func (f *explicitServiceFactory[S]) CreateService(ctx context.Context, email string) (S, error) {
	d := f.Deps
	if d == nil {
		d = GetDeps()
	}
	if d == nil || d.AuthManager == nil {
		var zero S
		return zero, fmt.Errorf("authentication subsystem not initialized; restart gsuite-mcp and check server startup logs")
	}
	requiredServices := RequiredServicesForPackage(f.ServiceName)
	client, err := d.AuthManager.GetClientOrAuthenticateForServices(ctx, email, requiredServices, false)
	if err != nil {
		var zero S
		return zero, err
	}
	return f.Constructor(ctx, client)
}

// ResolveServiceOrError resolves a service from the request and deps, returning
// an MCP error result if resolution fails. Returns (service, nil, true) on success
// or (zero, errorResult, false) on failure.
func ResolveServiceOrError[S any](ctx context.Context, request *mcp.CallToolRequest, deps *HandlerDeps[S], defaultDeps *HandlerDeps[S]) (S, *mcp.CallToolResult, bool) {
	svc, err := getServiceWithDeps(ctx, request, deps, defaultDeps)
	if err != nil {
		var zero S
		return zero, NewToolResultError(err.Error()), false
	}
	return svc, nil, true
}

// MockServiceFactory creates mock services for testing.
type MockServiceFactory[S any] struct {
	MockService S
}

// CreateService returns the mock service.
func (f *MockServiceFactory[S]) CreateService(ctx context.Context, email string) (S, error) {
	return f.MockService, nil
}

// testableFunc is a handler function that accepts deps for dependency injection.
type testableFunc[S any] func(ctx context.Context, request *mcp.CallToolRequest, deps *HandlerDeps[S]) (*mcp.CallToolResult, error)

// WrapHandler wraps a testableFunc into a standard MCP handler by passing nil deps,
// which causes the testable function to resolve production dependencies.
func WrapHandler[S any](fn testableFunc[S]) mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return fn(ctx, request, nil)
	}
}

// TestEmail is the default email used across all test fixtures.
const TestEmail = "test@example.com"

// TestFixtures contains the common test fixture components for any service type.
type TestFixtures[S any] struct {
	DefaultEmail string
	MockService  S
	Deps         *HandlerDeps[S]
}

// NewTestFixtures creates test fixtures with a standard email resolver and mock service factory.
func NewTestFixtures[S any](mockService S) *TestFixtures[S] {
	defaultEmail := TestEmail
	emailResolver := func(request *mcp.CallToolRequest) (string, error) {
		if accountParam, ok := Args(request)["account"].(string); ok && accountParam != "" {
			return accountParam, nil
		}
		return defaultEmail, nil
	}

	deps := &HandlerDeps[S]{
		EmailResolver: emailResolver,
		ServiceFactory: &MockServiceFactory[S]{
			MockService: mockService,
		},
	}

	return &TestFixtures[S]{
		DefaultEmail: defaultEmail,
		MockService:  mockService,
		Deps:         deps,
	}
}
