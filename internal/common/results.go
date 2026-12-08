package common

import (
	"context"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// NewToolResultText returns a successful tool result whose content is text.
func NewToolResultText(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

// NewToolResultError returns a tool error result. The error is reported inside
// the result with IsError set, not as a protocol error, so the caller can read it.
func NewToolResultError(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		IsError: true,
	}
}

// ResultText returns the first text block of a tool result.
func ResultText(result *mcp.CallToolResult) string {
	if result == nil {
		return ""
	}
	for _, content := range result.Content {
		text, ok := content.(*mcp.TextContent)
		if ok && text != nil {
			return text.Text
		}
	}
	return ""
}

// Guard rejects tool arguments that are not a JSON object before next runs.
// Malformed JSON is logged and returned as a tool error.
func Guard(next mcp.ToolHandler) mcp.ToolHandler {
	if next == nil {
		panic("nil tool handler")
	}
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, err := ParseArgs(req); err != nil {
			log.Printf("tool %s: %v", requestToolName(req), err)
			return NewToolResultError(err.Error()), nil
		}
		return next(ctx, req)
	}
}
