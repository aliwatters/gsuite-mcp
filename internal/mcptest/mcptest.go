// Package mcptest provides helpers for MCP protocol-level testing.
// It creates a fully registered MCP server (without auth/credentials)
// for verifying tool registration, schemas, and protocol behavior.
package mcptest

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/analytics"
	"github.com/aliwatters/gsuite-mcp/internal/appsscript"
	"github.com/aliwatters/gsuite-mcp/internal/calendar"
	"github.com/aliwatters/gsuite-mcp/internal/chat"
	"github.com/aliwatters/gsuite-mcp/internal/config"
	"github.com/aliwatters/gsuite-mcp/internal/contacts"
	"github.com/aliwatters/gsuite-mcp/internal/docs"
	"github.com/aliwatters/gsuite-mcp/internal/drive"
	"github.com/aliwatters/gsuite-mcp/internal/driveactivity"
	"github.com/aliwatters/gsuite-mcp/internal/forms"
	"github.com/aliwatters/gsuite-mcp/internal/gmail"
	"github.com/aliwatters/gsuite-mcp/internal/meet"
	"github.com/aliwatters/gsuite-mcp/internal/searchconsole"
	"github.com/aliwatters/gsuite-mcp/internal/sheets"
	"github.com/aliwatters/gsuite-mcp/internal/slides"
	"github.com/aliwatters/gsuite-mcp/internal/tasks"
)

const (
	ServerName    = "gsuite-mcp"
	ServerVersion = "0.1.0"
)

// ServiceToolCounts maps each service to its expected tool count.
// Update these when adding/removing tools.
var ServiceToolCounts = map[string]int{
	"gmail":         57,
	"calendar":      13,
	"drive":         25,
	"docs":          29,
	"sheets":        16,
	"slides":        5,
	"forms":         5,
	"tasks":         12,
	"contacts":      12,
	"searchconsole": 5,
}

// OptionalServiceToolCounts maps opt-in services to their tool counts.
// These tools are absent unless the matching feature flag is enabled.
var OptionalServiceToolCounts = map[string]int{
	"chat":          9,
	"meet":          6,
	"driveactivity": 1,
	"appsscript":    3,
	"analytics":     3,
}

// TotalToolCount returns the sum of default (always registered) service tool counts.
func TotalToolCount() int {
	return sumCounts(ServiceToolCounts)
}

// OptionalToolCount returns the sum of opt-in service tool counts.
func OptionalToolCount() int {
	return sumCounts(OptionalServiceToolCounts)
}

func sumCounts(counts map[string]int) int {
	total := 0
	for _, count := range counts {
		total += count
	}
	return total
}

// NewTestServer creates an MCP server with the default tool set.
// Chat, Meet, Drive Activity, Apps Script, and Analytics are not registered.
// No auth manager or credentials are needed — tools are registered
// but will return auth errors when called without credentials.
func NewTestServer() *mcp.Server {
	return NewTestServerWithFeatures(config.Features{})
}

// NewTestServerWithFeatures creates a test server and registers Chat, Meet,
// Drive Activity, Apps Script, and Analytics tools only for the flags that are true.
func NewTestServerWithFeatures(features config.Features) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: ServerName, Version: ServerVersion}, nil)

	gmail.RegisterTools(s)
	calendar.RegisterTools(s)
	docs.RegisterTools(s)
	tasks.RegisterTools(s)
	drive.RegisterTools(s)
	sheets.RegisterTools(s)
	slides.RegisterTools(s)
	forms.RegisterTools(s)
	contacts.RegisterTools(s)
	searchconsole.RegisterTools(s)
	if features.Chat {
		chat.RegisterTools(s)
	}
	if features.Meet {
		meet.RegisterTools(s)
	}
	if features.DriveActivity {
		driveactivity.RegisterTools(s)
	}
	if features.AppsScript {
		appsscript.RegisterTools(s)
	}
	if features.Analytics {
		analytics.RegisterTools(s)
	}

	return s
}
