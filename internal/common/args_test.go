package common

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

func TestRequireStringArg(t *testing.T) {
	tests := []struct {
		name      string
		args      map[string]any
		key       string
		wantVal   string
		wantError bool
	}{
		{
			name:    "present and non-empty",
			args:    map[string]any{"key": "value"},
			key:     "key",
			wantVal: "value",
		},
		{
			name:      "missing key",
			args:      map[string]any{},
			key:       "key",
			wantError: true,
		},
		{
			name:      "empty string",
			args:      map[string]any{"key": ""},
			key:       "key",
			wantError: true,
		},
		{
			name:      "wrong type",
			args:      map[string]any{"key": 123},
			key:       "key",
			wantError: true,
		},
		{
			name:      "nil args",
			args:      nil,
			key:       "key",
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			val, errResult := RequireStringArg(tt.args, tt.key)
			if tt.wantError {
				if errResult == nil {
					t.Error("expected error result, got nil")
				}
				if val != "" {
					t.Errorf("expected empty string on error, got %q", val)
				}
			} else {
				if errResult != nil {
					t.Errorf("unexpected error result: %v", errResult)
				}
				if val != tt.wantVal {
					t.Errorf("got %q, want %q", val, tt.wantVal)
				}
			}
		})
	}
}

func TestParseStringArg(t *testing.T) {
	args := map[string]any{"name": "alice", "empty": ""}
	if got := ParseStringArg(args, "name", "default"); got != "alice" {
		t.Errorf("got %q, want %q", got, "alice")
	}
	if got := ParseStringArg(args, "missing", "default"); got != "default" {
		t.Errorf("got %q, want %q", got, "default")
	}
	if got := ParseStringArg(args, "empty", "default"); got != "default" {
		t.Errorf("got %q, want %q", got, "default")
	}
}

func TestParseBoolArg(t *testing.T) {
	args := map[string]any{"flag": true}
	if got := ParseBoolArg(args, "flag", false); got != true {
		t.Errorf("got %v, want true", got)
	}
	if got := ParseBoolArg(args, "missing", true); got != true {
		t.Errorf("got %v, want true", got)
	}
}

func TestParseEnumArg(t *testing.T) {
	accepted := []string{"text", "html", "full"}
	tests := []struct {
		name     string
		args     map[string]any
		want     string
		errParts []string
	}{
		{name: "nil args", args: nil, want: "text"},
		{name: "missing", args: map[string]any{}, want: "text"},
		{name: "nil value", args: map[string]any{"body_format": nil}, want: "text"},
		{name: "empty", args: map[string]any{"body_format": ""}, want: "text"},
		{name: "whitespace", args: map[string]any{"body_format": "  \t"}, want: "text"},
		{name: "valid text", args: map[string]any{"body_format": "text"}, want: "text"},
		{name: "trimmed valid", args: map[string]any{"body_format": " html "}, want: "html"},
		{name: "valid full", args: map[string]any{"body_format": "full"}, want: "full"},
		{
			name:     "invalid string",
			args:     map[string]any{"body_format": "plain"},
			errParts: []string{"body_format", "plain", "text", "html", "full"},
		},
		{
			name:     "wrong case is rejected",
			args:     map[string]any{"body_format": "TEXT"},
			errParts: []string{"body_format", "TEXT", "text", "html", "full"},
		},
		{
			name:     "wrong type int",
			args:     map[string]any{"body_format": 123},
			errParts: []string{"body_format", "expected a string", "int"},
		},
		{
			name:     "wrong type bool",
			args:     map[string]any{"body_format": true},
			errParts: []string{"body_format", "bool"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errResult := ParseEnumArg(tt.args, "body_format", "text", accepted...)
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
			assertToolError(t, errResult, tt.errParts...)
		})
	}
}

func TestParseEnumArgNormalized(t *testing.T) {
	tests := []struct {
		name     string
		args     map[string]any
		want     string
		errParts []string
	}{
		{name: "missing", args: map[string]any{}, want: "USER_ENTERED"},
		{name: "empty", args: map[string]any{"value_input_option": ""}, want: "USER_ENTERED"},
		{name: "whitespace", args: map[string]any{"value_input_option": " "}, want: "USER_ENTERED"},
		{name: "lower raw", args: map[string]any{"value_input_option": "raw"}, want: "RAW"},
		{name: "mixed user entered", args: map[string]any{"value_input_option": " User_Entered "}, want: "USER_ENTERED"},
		{name: "canonical", args: map[string]any{"value_input_option": "RAW"}, want: "RAW"},
		{
			name:     "invalid string",
			args:     map[string]any{"value_input_option": "nope"},
			errParts: []string{"value_input_option", "nope", "RAW", "USER_ENTERED"},
		},
		{
			name:     "wrong type",
			args:     map[string]any{"value_input_option": 1.5},
			errParts: []string{"value_input_option", "float64"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errResult := ParseEnumArgNormalized(tt.args, "value_input_option", "USER_ENTERED", strings.ToUpper, "RAW", "USER_ENTERED")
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
			assertToolError(t, errResult, tt.errParts...)
		})
	}
}

func TestParseEnumArgLogsRejection(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	if _, errResult := ParseEnumArg(nil, "headers", "summary", "summary", "raw"); errResult != nil {
		t.Fatalf("missing arg returned error: %v", errResult.Content)
	}
	if buf.Len() != 0 {
		t.Fatalf("missing arg logged %q", buf.String())
	}

	_, errResult := ParseEnumArg(map[string]any{"headers": "rawish"}, "headers", "summary", "summary", "raw")
	assertToolError(t, errResult, "headers", "rawish", "summary", "raw")
	logged := buf.String()
	for _, part := range []string{"enum argument rejected", "headers", "rawish", "summary", "raw"} {
		if !strings.Contains(logged, part) {
			t.Errorf("log %q does not contain %q", logged, part)
		}
	}

	buf.Reset()
	_, errResult = ParseEnumArg(map[string]any{"headers": 123}, "headers", "summary", "summary", "raw")
	assertToolError(t, errResult, "headers", "int")
	if !strings.Contains(buf.String(), "int") {
		t.Fatalf("type rejection was not logged: %q", buf.String())
	}
}

func assertToolError(t *testing.T, result *mcp.CallToolResult, parts ...string) {
	t.Helper()
	if result == nil {
		t.Fatal("expected tool error, got nil")
	}
	if !result.IsError {
		t.Fatal("expected IsError")
	}
	text := fmt.Sprint(result.Content)
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("error %q does not contain %q", text, part)
		}
	}
}

func TestParseMaxResults(t *testing.T) {
	args := map[string]any{"max_results": float64(50)}
	if got := ParseMaxResults(args, 10, 100); got != 50 {
		t.Errorf("got %d, want 50", got)
	}
	if got := ParseMaxResults(args, 10, 30); got != 30 {
		t.Errorf("got %d, want 30 (capped)", got)
	}
	if got := ParseMaxResults(map[string]any{}, 10, 100); got != 10 {
		t.Errorf("got %d, want 10 (default)", got)
	}
}
