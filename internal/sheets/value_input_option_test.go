package sheets

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestParseValueInputOption(t *testing.T) {
	tests := []struct {
		name     string
		args     map[string]any
		want     string
		errParts []string
	}{
		{name: "nil args", args: nil, want: common.ValueInputUserEntered},
		{name: "missing", args: map[string]any{}, want: common.ValueInputUserEntered},
		{name: "nil value", args: map[string]any{"value_input_option": nil}, want: common.ValueInputUserEntered},
		{name: "empty", args: map[string]any{"value_input_option": ""}, want: common.ValueInputUserEntered},
		{name: "raw", args: map[string]any{"value_input_option": "raw"}, want: common.ValueInputRaw},
		{name: "trimmed mixed case", args: map[string]any{"value_input_option": " User_Entered "}, want: common.ValueInputUserEntered},
		{
			name:     "invalid string",
			args:     map[string]any{"value_input_option": "INPUT"},
			errParts: []string{"value_input_option", "INPUT", common.ValueInputRaw, common.ValueInputUserEntered},
		},
		{
			name:     "wrong type",
			args:     map[string]any{"value_input_option": 123},
			errParts: []string{"value_input_option", "int"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errResult := parseValueInputOption(tt.args)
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
			assertValueInputError(t, errResult, tt.errParts...)
		})
	}
}

func TestValueInputOptionCallSites(t *testing.T) {
	values := []any{[]any{"Name"}}

	type site struct {
		name string
		call func(t *testing.T, fixtures *SheetsTestFixtures, option any, set bool) (*mcp.CallToolResult, string)
	}
	sites := []site{
		{
			name: "write",
			call: func(t *testing.T, fixtures *SheetsTestFixtures, option any, set bool) (*mcp.CallToolResult, string) {
				args := map[string]any{
					"spreadsheet_id": "test-sheet-1",
					"range":          "Sheet1!A1",
					"values":         values,
				}
				if set {
					args["value_input_option"] = option
				}
				result, err := TestableSheetsWrite(t.Context(), makeRequest(args), fixtures.Deps)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(fixtures.MockService.Calls.UpdateValues) == 0 {
					return result, ""
				}
				return result, fixtures.MockService.Calls.UpdateValues[0].ValueInputOption
			},
		},
		{
			name: "append",
			call: func(t *testing.T, fixtures *SheetsTestFixtures, option any, set bool) (*mcp.CallToolResult, string) {
				args := map[string]any{
					"spreadsheet_id": "test-sheet-1",
					"range":          "Sheet1!A:A",
					"values":         values,
				}
				if set {
					args["value_input_option"] = option
				}
				result, err := TestableSheetsAppend(t.Context(), makeRequest(args), fixtures.Deps)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(fixtures.MockService.Calls.AppendValues) == 0 {
					return result, ""
				}
				return result, fixtures.MockService.Calls.AppendValues[0].ValueInputOption
			},
		},
		{
			name: "batch write",
			call: func(t *testing.T, fixtures *SheetsTestFixtures, option any, set bool) (*mcp.CallToolResult, string) {
				args := map[string]any{
					"spreadsheet_id": "test-sheet-1",
					"data": []any{map[string]any{
						"range":  "Sheet1!A1",
						"values": values,
					}},
				}
				if set {
					args["value_input_option"] = option
				}
				result, err := TestableSheetsBatchWrite(t.Context(), makeRequest(args), fixtures.Deps)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if len(fixtures.MockService.Calls.BatchUpdateValues) == 0 {
					return result, ""
				}
				return result, fixtures.MockService.Calls.BatchUpdateValues[0].ValueInputOption
			},
		},
	}

	cases := []struct {
		name     string
		option   any
		set      bool
		want     string
		errParts []string
	}{
		{name: "missing defaults to USER_ENTERED", want: common.ValueInputUserEntered},
		{name: "valid raw", option: "raw", set: true, want: common.ValueInputRaw},
		{name: "valid USER_ENTERED", option: "USER_ENTERED", set: true, want: common.ValueInputUserEntered},
		{name: "invalid string", option: "INPUT", set: true, errParts: []string{"value_input_option", "INPUT", "RAW", "USER_ENTERED"}},
		{name: "wrong type", option: false, set: true, errParts: []string{"value_input_option", "bool"}},
	}

	for _, site := range sites {
		for _, tc := range cases {
			t.Run(site.name+"/"+tc.name, func(t *testing.T) {
				fixtures := NewSheetsTestFixtures()
				result, got := site.call(t, fixtures, tc.option, tc.set)
				if len(tc.errParts) == 0 {
					if isErrorResult(result) {
						t.Fatalf("expected success, got %v", result.Content)
					}
					if got != tc.want {
						t.Fatalf("service received %q, want %q", got, tc.want)
					}
					return
				}
				if !isErrorResult(result) {
					t.Fatal("expected tool error")
				}
				if got != "" {
					t.Fatalf("API was called with %q", got)
				}
				assertValueInputError(t, result, tc.errParts...)
			})
		}
	}
}

func assertValueInputError(t *testing.T, result *mcp.CallToolResult, parts ...string) {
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
