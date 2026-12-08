package searchconsole

import (
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
)

// SearchConsoleTestFixtures wires a mock service into handler deps.
type SearchConsoleTestFixtures struct {
	MockService *MockSearchConsoleService
	Deps        *SearchConsoleHandlerDeps
}

// NewSearchConsoleTestFixtures returns a mock-backed handler dependency set.
func NewSearchConsoleTestFixtures() *SearchConsoleTestFixtures {
	mockService := &MockSearchConsoleService{}
	fixtures := common.NewTestFixtures[SearchConsoleService](mockService)
	return &SearchConsoleTestFixtures{
		MockService: mockService,
		Deps:        fixtures.Deps,
	}
}

func getTextContent(result *mcp.CallToolResult) string {
	if result == nil || len(result.Content) == 0 {
		return ""
	}
	if textContent, ok := result.Content[0].(mcp.TextContent); ok {
		return textContent.Text
	}
	return ""
}
