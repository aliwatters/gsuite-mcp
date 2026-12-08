package gmail

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestParseBodyFormat(t *testing.T) {
	tests := []struct {
		name     string
		args     map[string]any
		want     BodyFormat
		errParts []string
	}{
		{name: "nil args", args: nil, want: BodyFormatText},
		{name: "missing", args: map[string]any{}, want: BodyFormatText},
		{name: "nil value", args: map[string]any{"body_format": nil}, want: BodyFormatText},
		{name: "empty", args: map[string]any{"body_format": ""}, want: BodyFormatText},
		{name: "text", args: map[string]any{"body_format": "text"}, want: BodyFormatText},
		{name: "trimmed html", args: map[string]any{"body_format": " html "}, want: BodyFormatHTML},
		{name: "full", args: map[string]any{"body_format": "full"}, want: BodyFormatFull},
		{
			name:     "invalid string",
			args:     map[string]any{"body_format": "plain"},
			errParts: []string{"body_format", "plain", "text", "html", "full"},
		},
		{
			name:     "wrong type",
			args:     map[string]any{"body_format": 123},
			errParts: []string{"body_format", "int", "text", "html", "full"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errResult := parseBodyFormat(tt.args)
			if len(tt.errParts) == 0 {
				if errResult != nil {
					t.Fatalf("unexpected error: %v", errResult.Content)
				}
				if got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
				return
			}
			if got != "" {
				t.Fatalf("got %q on error, want empty", got)
			}
			assertEnumError(t, errResult, tt.errParts...)
		})
	}
}

func TestParseHeaderMode(t *testing.T) {
	tests := []struct {
		name     string
		args     map[string]any
		want     HeaderMode
		errParts []string
	}{
		{name: "nil args", args: nil, want: HeaderModeSummary},
		{name: "missing", args: map[string]any{}, want: HeaderModeSummary},
		{name: "nil value", args: map[string]any{"headers": nil}, want: HeaderModeSummary},
		{name: "empty", args: map[string]any{"headers": ""}, want: HeaderModeSummary},
		{name: "summary", args: map[string]any{"headers": "summary"}, want: HeaderModeSummary},
		{name: "trimmed raw", args: map[string]any{"headers": " raw "}, want: HeaderModeRaw},
		{
			name:     "invalid string",
			args:     map[string]any{"headers": "rawish"},
			errParts: []string{"headers", "rawish", "summary", "raw"},
		},
		{
			name:     "wrong type",
			args:     map[string]any{"headers": true},
			errParts: []string{"headers", "bool", "summary", "raw"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errResult := parseHeaderMode(tt.args)
			if len(tt.errParts) == 0 {
				if errResult != nil {
					t.Fatalf("unexpected error: %v", errResult.Content)
				}
				if got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
				return
			}
			if got != "" {
				t.Fatalf("got %q on error, want empty", got)
			}
			assertEnumError(t, errResult, tt.errParts...)
		})
	}
}

func assertEnumError(t *testing.T, result *mcp.CallToolResult, parts ...string) {
	t.Helper()
	if result == nil || !result.IsError {
		t.Fatalf("expected tool error, got %#v", result)
	}
	text := common.ResultText(result)
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("error %q does not contain %q", text, part)
		}
	}
}
