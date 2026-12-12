package mcptest_test

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/aliwatters/gsuite-mcp/internal/config"
	"github.com/aliwatters/gsuite-mcp/internal/mcptest"
)

// TestMCPInitialize verifies the server negotiates protocol 2026-07-28.
func TestMCPInitialize(t *testing.T) {
	s := mcptest.NewTestServer()
	session, cleanup, err := common.DialServer(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	result := session.InitializeResult()
	if result == nil {
		t.Fatal("missing initialize result")
	}
	if result.ProtocolVersion != "2026-07-28" {
		t.Errorf("protocol version = %q, want %q", result.ProtocolVersion, "2026-07-28")
	}
	if result.ServerInfo == nil || result.ServerInfo.Name != mcptest.ServerName {
		t.Errorf("server name = %#v, want %q", result.ServerInfo, mcptest.ServerName)
	}
	if result.ServerInfo == nil || result.ServerInfo.Version != mcptest.ServerVersion {
		t.Errorf("server version = %#v, want %q", result.ServerInfo, mcptest.ServerVersion)
	}
	if result.Capabilities.Tools == nil {
		t.Error("capabilities.tools should not be nil")
	}
}

// TestMCPToolCount verifies the total number of registered tools hasn't changed unexpectedly.
// This is a regression guard — update mcptest.ServiceToolCounts when adding/removing tools.
func TestMCPToolCount(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)
	expected := mcptest.TotalToolCount()

	if len(tools) != expected {
		t.Errorf("tool count = %d, want %d", len(tools), expected)

		if len(tools) > expected {
			t.Log("New tools detected — update mcptest.ServiceToolCounts")
		} else {
			t.Log("Missing tools detected — a RegisterTools function may have a bug")
		}
	}
}

// TestMCPOptionalToolsDisabledByDefault verifies Chat, Meet, and Drive Activity
// are absent from the default test server.
func TestMCPOptionalToolsDisabledByDefault(t *testing.T) {
	tools := listTools(t, mcptest.NewTestServer())
	if len(tools) != mcptest.TotalToolCount() {
		t.Errorf("tool count = %d, want %d", len(tools), mcptest.TotalToolCount())
	}
	for _, tool := range tools {
		if _, opt := mcptest.OptionalServiceToolCounts[toolServicePrefix(tool.Name)]; opt {
			t.Errorf("default server registered optional tool %q", tool.Name)
		}
	}
}

// TestMCPOptionalToolsRegisteredWhenEnabled verifies each opt-in service
// registers its exact tool count, and the default services stay unchanged.
func TestMCPOptionalToolsRegisteredWhenEnabled(t *testing.T) {
	s := mcptest.NewTestServerWithFeatures(config.Features{
		Chat:          true,
		Meet:          true,
		DriveActivity: true,
		AppsScript:    true,
		Analytics:     true,
	})
	tools := listTools(t, s)
	wantTotal := mcptest.TotalToolCount() + mcptest.OptionalToolCount()
	if len(tools) != wantTotal {
		t.Errorf("tool count = %d, want %d", len(tools), wantTotal)
	}

	counts := make(map[string]int)
	for _, tool := range tools {
		counts[toolServicePrefix(tool.Name)]++
		if toolServicePrefix(tool.Name) == "analytics" {
			if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
				t.Errorf("optional tool %q missing ReadOnlyHint=true annotation: %#v", tool.Name, tool.Annotations)
			}
			if _, hasAccount := common.SchemaProperties(tool.InputSchema)["account"]; !hasAccount {
				t.Errorf("optional tool %q missing 'account' parameter", tool.Name)
			}
		}
	}
	for service, expected := range mcptest.ServiceToolCounts {
		if counts[service] != expected {
			t.Errorf("service %q: tool count = %d, want %d", service, counts[service], expected)
		}
	}
	for service, expected := range mcptest.OptionalServiceToolCounts {
		if counts[service] != expected {
			t.Errorf("service %q: tool count = %d, want %d", service, counts[service], expected)
		}
	}
}

// TestMCPToolCountByService verifies each service registers the expected number of tools.
func TestMCPToolCountByService(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)

	counts := make(map[string]int)
	for _, tool := range tools {
		prefix := toolServicePrefix(tool.Name)
		counts[prefix]++
	}

	for service, expected := range mcptest.ServiceToolCounts {
		got := counts[service]
		if got != expected {
			t.Errorf("service %q: tool count = %d, want %d", service, got, expected)
		}
	}

	for prefix, count := range counts {
		if _, ok := mcptest.ServiceToolCounts[prefix]; !ok {
			t.Errorf("unknown tool prefix %q with %d tools — add to ServiceToolCounts", prefix, count)
		}
	}
}

// TestMCPToolsHaveDescriptions verifies every tool has a non-empty description.
func TestMCPToolsHaveDescriptions(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)

	for _, tool := range tools {
		if tool.Description == "" {
			t.Errorf("tool %q has empty description", tool.Name)
		}
	}
}

// TestMCPToolsHaveAccountParam verifies every tool accepts the "account" parameter.
func TestMCPToolsHaveAccountParam(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)

	for _, tool := range tools {
		if _, hasAccount := common.SchemaProperties(tool.InputSchema)["account"]; !hasAccount {
			t.Errorf("tool %q missing required 'account' parameter", tool.Name)
		}
	}
}

// TestMCPToolNamesAreUnique verifies no duplicate tool names.
func TestMCPToolNamesAreUnique(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)

	seen := make(map[string]bool)
	for _, tool := range tools {
		if seen[tool.Name] {
			t.Errorf("duplicate tool name: %q", tool.Name)
		}
		seen[tool.Name] = true
	}
}

// TestMCPToolNamesFollowConvention verifies all tool names use the service_action format.
func TestMCPToolNamesFollowConvention(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)

	validPrefixes := make(map[string]bool)
	for prefix := range mcptest.ServiceToolCounts {
		validPrefixes[prefix] = true
	}

	for _, tool := range tools {
		parts := strings.SplitN(tool.Name, "_", 2)
		if len(parts) < 2 {
			t.Errorf("tool %q does not follow service_action naming convention", tool.Name)
			continue
		}
		if !validPrefixes[parts[0]] {
			t.Errorf("tool %q has unknown service prefix %q", tool.Name, parts[0])
		}
	}
}

// TestMCPToolSchemasAreValid verifies tool schemas have correct JSON Schema structure.
func TestMCPToolSchemasAreValid(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)

	for _, tool := range tools {
		if common.SchemaType(tool.InputSchema) != "object" {
			t.Errorf("tool %q: InputSchema.Type = %q, want %q", tool.Name, common.SchemaType(tool.InputSchema), "object")
		}

		props := common.SchemaProperties(tool.InputSchema)

		for propName, propVal := range props {
			propMap, ok := propVal.(map[string]any)
			if !ok {
				t.Errorf("tool %q property %q: value is not a map", tool.Name, propName)
				continue
			}
			_, hasType := propMap["type"]
			_, hasDesc := propMap["description"]
			if !hasType && !hasDesc {
				t.Errorf("tool %q property %q: has neither type nor description", tool.Name, propName)
			}
			items, hasItems := propMap["items"]
			if hasItems {
				if _, ok := items.(map[string]any); !ok {
					t.Errorf("tool %q property %q: items is not a schema object", tool.Name, propName)
				}
			}
		}

		for _, req := range common.SchemaRequired(tool.InputSchema) {
			if _, ok := props[req]; !ok {
				t.Errorf("tool %q: required field %q not found in properties", tool.Name, req)
			}
		}
	}
}

// TestMCPToolCallWithoutCredentials verifies tools return clean MCP errors (not Go panics)
// when called without authentication configured.
func TestMCPToolCallWithoutCredentials(t *testing.T) {
	s := mcptest.NewTestServer()

	testCases := []struct {
		name string
		args string
	}{
		{"gmail_search", `{"query": "test", "account": "test@example.com"}`},
		{"calendar_list_calendars", `{"account": "test@example.com"}`},
		{"drive_list", `{"account": "test@example.com"}`},
		{"docs_get", `{"document_id": "abc", "account": "test@example.com"}`},
		{"sheets_get", `{"spreadsheet_id": "abc", "account": "test@example.com"}`},
		{"tasks_list_tasklists", `{"account": "test@example.com"}`},
		{"contacts_list", `{"account": "test@example.com"}`},
		{"slides_get_presentation", `{"presentation_id": "abc", "account": "test@example.com"}`},
		{"forms_get", `{"form_id": "abc", "account": "test@example.com"}`},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var args map[string]any
			if err := json.Unmarshal([]byte(tc.args), &args); err != nil {
				t.Fatal(err)
			}
			result, err := common.CallTool(t.Context(), s, tc.name, args)
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if result == nil || !result.IsError {
				t.Fatalf("expected tool error, got %#v", result)
			}
			if common.ResultText(result) == "" {
				t.Error("error message is empty")
			}
		})
	}
}

// TestMCPInvalidToolCall verifies the server handles calls to non-existent tools gracefully.
func TestMCPInvalidToolCall(t *testing.T) {
	s := mcptest.NewTestServer()
	_, err := common.CallTool(t.Context(), s, "nonexistent_tool", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("err = %v, want unknown tool", err)
	}
}

// TestMCPSequentialToolCalls verifies several tool calls can run on one server.
func TestMCPSequentialToolCalls(t *testing.T) {
	s := mcptest.NewTestServer()
	for _, name := range []string{"gmail_search", "drive_list"} {
		args := map[string]any{"account": "test@example.com"}
		if name == "gmail_search" {
			args["query"] = "test"
		}
		result, err := common.CallTool(t.Context(), s, name, args)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result == nil || !result.IsError || common.ResultText(result) == "" {
			t.Fatalf("%s result = %#v", name, result)
		}
	}
}

// TestMCPToolListIsSorted verifies tools are returned in a consistent order.
func TestMCPToolListIsSorted(t *testing.T) {
	s := mcptest.NewTestServer()

	tools := listTools(t, s)

	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}

	if !sort.StringsAreSorted(names) {
		t.Log("tools are not alphabetically sorted (informational)")
	}

	lastPrefix := ""
	seenPrefixes := make(map[string]bool)
	for _, name := range names {
		prefix := toolServicePrefix(name)
		if prefix != lastPrefix {
			if seenPrefixes[prefix] {
				t.Errorf("tools for service %q are not grouped together", prefix)
			}
			seenPrefixes[prefix] = true
			lastPrefix = prefix
		}
	}
}

func listTools(t *testing.T, s *mcp.Server) []*mcp.Tool {
	t.Helper()
	tools, err := common.ListServerTools(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func toolServicePrefix(name string) string {
	parts := strings.SplitN(name, "_", 2)
	return parts[0]
}
