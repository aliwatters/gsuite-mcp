package common

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// NewCallToolRequest encodes args as a JSON object on an official CallToolRequest.
// A nil args map becomes an empty object. Arguments that cannot be encoded are returned as an error.
func NewCallToolRequest(name string, args map[string]any) (*mcp.CallToolRequest, error) {
	raw, err := marshalArgs(args)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{
			Name:      name,
			Arguments: raw,
		},
	}, nil
}

// CreateMCPRequest encodes args for handler tests. Args that cannot be encoded
// are a programmer error and panic.
func CreateMCPRequest(args map[string]any) *mcp.CallToolRequest {
	return MustCallToolRequest("", args)
}

// MustCallToolRequest is [NewCallToolRequest] for call sites that already
// hold a map and treat an encode failure as a programmer error.
func MustCallToolRequest(name string, args map[string]any) *mcp.CallToolRequest {
	request, err := NewCallToolRequest(name, args)
	if err != nil {
		panic(err)
	}
	return request
}

func marshalArgs(args map[string]any) (json.RawMessage, error) {
	if args == nil {
		return json.RawMessage("{}"), nil
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("encode tool arguments: %w", err)
	}
	return raw, nil
}

// ParseArgs unmarshals CallTool arguments into a map.
// Missing arguments, empty input, and JSON null become an empty map.
// Any other non-object JSON value, and any invalid JSON, returns an error.
// Numbers use encoding/json's default float64 representation so existing
// numeric argument checks keep working.
func ParseArgs(req *mcp.CallToolRequest) (map[string]any, error) {
	if req == nil || req.Params == nil {
		return map[string]any{}, nil
	}
	raw := bytes.TrimSpace(req.Params.Arguments)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return map[string]any{}, nil
	}
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("invalid tool arguments: %w", err)
	}
	args, ok := payload.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("tool arguments must be a JSON object")
	}
	return args, nil
}

// Args returns tool arguments for handlers that read a map.
// Malformed JSON is logged and reported as an empty map so missing-argument
// checks still run. [Guard] returns that parse error to the client before the
// handler runs; direct test calls use this helper.
func Args(req *mcp.CallToolRequest) map[string]any {
	args, err := ParseArgs(req)
	if err != nil {
		log.Printf("tool %s: %v", requestToolName(req), err)
		return map[string]any{}
	}
	return args
}

func requestToolName(req *mcp.CallToolRequest) string {
	if req == nil || req.Params == nil || req.Params.Name == "" {
		return "(unnamed)"
	}
	return req.Params.Name
}
