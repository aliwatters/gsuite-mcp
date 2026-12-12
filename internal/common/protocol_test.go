package common

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNewToolSchemas(t *testing.T) {
	tool := NewTool("sample",
		WithDescription("sample tool"),
		WithString("b", Required(), Description("second")),
		WithString("a", Required(), Enum("up", "down"), Description("direction")),
		WithNumber("max_results", Description("cap")),
		WithBoolean("flag", Description("toggle")),
		WithObject("filter", Description("nested filter")),
		WithArray("labels", Description("names"), WithStringItems()),
		WithArray("ranges", Description("date ranges"), WithObjectItems()),
		WithArray("values", Description("rows")),
		WithReadOnlyHint(),
	)
	schema := tool.InputSchema
	if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
		t.Fatalf("annotations = %#v, want ReadOnlyHint=true", tool.Annotations)
	}
	if SchemaType(schema) != "object" {
		t.Fatalf("type = %q", SchemaType(schema))
	}
	if strings.Join(SchemaRequired(schema), ",") != "b,a" {
		t.Fatalf("required = %#v", SchemaRequired(schema))
	}
	props := SchemaProperties(schema)
	direction := props["a"].(map[string]any)
	if direction["type"] != "string" {
		t.Fatalf("direction = %#v", direction)
	}
	enum, ok := direction["enum"].([]string)
	if !ok || strings.Join(enum, ",") != "up,down" {
		t.Fatalf("enum = %#v", direction["enum"])
	}
	if props["max_results"].(map[string]any)["type"] != "number" {
		t.Fatalf("max_results = %#v", props["max_results"])
	}
	if props["flag"].(map[string]any)["type"] != "boolean" {
		t.Fatalf("flag = %#v", props["flag"])
	}
	if props["filter"].(map[string]any)["type"] != "object" {
		t.Fatalf("filter = %#v", props["filter"])
	}
	items := props["labels"].(map[string]any)["items"].(map[string]any)
	if items["type"] != "string" {
		t.Fatalf("items = %#v", items)
	}
	rangeItems := props["ranges"].(map[string]any)["items"].(map[string]any)
	if rangeItems["type"] != "object" {
		t.Fatalf("ranges items = %#v", rangeItems)
	}
	if _, ok := props["values"].(map[string]any)["items"]; ok {
		t.Fatalf("array without items should omit items, got %#v", props["values"])
	}

	annotated := NewTool("annotated",
		WithAnnotations(&mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, Title: "Inspect"}),
	)
	if annotated.Annotations == nil || !annotated.Annotations.ReadOnlyHint || !annotated.Annotations.IdempotentHint || annotated.Annotations.Title != "Inspect" {
		t.Fatalf("annotated.Annotations = %#v", annotated.Annotations)
	}
}

func TestNewToolPublishesEmptyRequiredArray(t *testing.T) {
	tool := NewTool("sample", WithString("account"))
	data, err := json.Marshal(tool)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		InputSchema struct {
			Required json.RawMessage `json:"required"`
		} `json:"inputSchema"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire.InputSchema.Required) != "[]" {
		t.Fatalf("required = %s, want []", wire.InputSchema.Required)
	}
}

func TestParseArgs(t *testing.T) {
	t.Run("nil and null", func(t *testing.T) {
		for _, req := range []*mcp.CallToolRequest{
			nil,
			{},
			{Params: &mcp.CallToolParamsRaw{}},
			{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage("null")}},
		} {
			args, err := ParseArgs(req)
			if err != nil || len(args) != 0 {
				t.Fatalf("ParseArgs(%v) = %#v, %v", req, args, err)
			}
		}
	})

	t.Run("float64", func(t *testing.T) {
		args, err := ParseArgs(CreateMCPRequest(map[string]any{"n": 1.5, "ok": true}))
		if err != nil {
			t.Fatal(err)
		}
		if args["n"] != 1.5 || args["ok"] != true {
			t.Fatalf("args = %#v", args)
		}
	})

	t.Run("malformed and non-object", func(t *testing.T) {
		for _, raw := range []string{`{`, `[]`, `"x"`, `1`} {
			_, err := ParseArgs(&mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "demo", Arguments: json.RawMessage(raw)}})
			if err == nil {
				t.Fatalf("expected error for %s", raw)
			}
		}
	})
}

func TestArgsLogsMalformedJSON(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	args := Args(&mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "demo", Arguments: json.RawMessage(`{`)}})
	if len(args) != 0 {
		t.Fatalf("args = %#v", args)
	}
	if !strings.Contains(buf.String(), "tool demo:") || !strings.Contains(buf.String(), "invalid tool arguments") {
		t.Fatalf("log = %q", buf.String())
	}
}

func TestGuardRejectsMalformedJSON(t *testing.T) {
	handler := Guard(func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		t.Fatal("handler ran")
		return nil, nil
	})
	result, err := handler(t.Context(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "demo", Arguments: json.RawMessage(`[]`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || !result.IsError || !strings.Contains(ResultText(result), "JSON object") {
		t.Fatalf("result = %#v", result)
	}
}

func TestInMemoryToolRoundTrip(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "gsuite-mcp", Version: "test"}, nil)
	server.AddTool(NewTool("sample",
		WithDescription("round trip"),
		WithReadOnlyHint(),
		WithString("headers", Enum("summary", "raw")),
		WithNumber("n"),
	), Guard(func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		_, errResult := ParseEnumArg(Args(req), "headers", "summary", "summary", "raw")
		if errResult != nil {
			return errResult, nil
		}
		args := Args(req)
		if args["n"] != 1.5 {
			return NewToolResultError("n was not float64 1.5"), nil
		}
		return NewToolResultText(`{"ok":true}`), nil
	}))

	session, cleanup, err := DialServer(t.Context(), server)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	init := session.InitializeResult()
	if init == nil || init.ProtocolVersion != "2026-07-28" {
		t.Fatalf("initialize = %#v", init)
	}
	if init.ServerInfo == nil || init.ServerInfo.Name != "gsuite-mcp" || init.ServerInfo.Version != "test" {
		t.Fatalf("server info = %#v", init.ServerInfo)
	}
	if init.Capabilities.Tools == nil {
		t.Fatal("tools capability missing")
	}

	tools, err := ListServerTools(t.Context(), server)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "sample" || tools[0].Description != "round trip" {
		t.Fatalf("tools = %#v", tools)
	}
	if tools[0].Annotations == nil || !tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("listed annotations = %#v, want ReadOnlyHint=true", tools[0].Annotations)
	}
	if SchemaType(tools[0].InputSchema) != "object" {
		t.Fatalf("listed schema = %#v", tools[0].InputSchema)
	}

	bad, err := CallTool(t.Context(), server, "sample", map[string]any{"headers": "rawish", "n": 1.5})
	if err != nil {
		t.Fatal(err)
	}
	if !bad.IsError || !strings.Contains(ResultText(bad), `unsupported value "rawish"`) {
		t.Fatalf("enum error = %q", ResultText(bad))
	}

	first, err := CallTool(t.Context(), server, "sample", map[string]any{"headers": "raw", "n": 1.5})
	if err != nil {
		t.Fatal(err)
	}
	second, err := CallTool(t.Context(), server, "sample", map[string]any{"headers": "summary", "n": 1.5})
	if err != nil {
		t.Fatal(err)
	}
	if ResultText(first) != `{"ok":true}` || ResultText(second) != `{"ok":true}` {
		t.Fatalf("results = %q %q", ResultText(first), ResultText(second))
	}

	_, err = CallTool(t.Context(), server, "missing", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("missing tool error = %v", err)
	}
}
