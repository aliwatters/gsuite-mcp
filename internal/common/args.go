package common

import (
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RequireStringArg extracts a required string argument from the request.
// Returns the value and nil on success, or empty string and an error result if missing/empty.
func RequireStringArg(args map[string]any, key string) (string, *mcp.CallToolResult) {
	if val, ok := args[key].(string); ok && val != "" {
		return val, nil
	}
	return "", NewToolResultError(key + " parameter is required")
}

// ParseStringArg extracts a string argument from the request.
// Returns defaultVal if the argument is missing or empty.
func ParseStringArg(args map[string]any, key string, defaultVal string) string {
	if val, ok := args[key].(string); ok && val != "" {
		return val
	}
	return defaultVal
}

// ParseBoolArg extracts a boolean argument.
// Returns defaultVal if the argument is missing or invalid.
func ParseBoolArg(args map[string]any, key string, defaultVal bool) bool {
	if val, ok := args[key].(bool); ok {
		return val
	}
	return defaultVal
}

// ParseEnumArg reads a string enum from args.
//
// A missing key, JSON null, or empty string (after trimming space) returns
// defaultVal and a nil tool result. Comparison is case-sensitive: callers
// whose accepted values are already lowercase tokens (body_format, headers)
// use this form. A non-string value returns a tool error naming the argument
// and the Go type. An unrecognized string returns a tool error naming the
// argument, the rejected value, and the accepted values, and the rejection is
// logged. On error the returned string is empty; callers must not use it.
func ParseEnumArg(args map[string]any, key, defaultVal string, accepted ...string) (string, *mcp.CallToolResult) {
	return parseEnumArg(args, key, defaultVal, nil, accepted)
}

// ParseEnumArgNormalized is ParseEnumArg after applying normalize to a
// non-empty trimmed string. Accepted values must already be in normalized form.
// value_input_option uses strings.ToUpper. A nil normalize function matches
// exactly, like ParseEnumArg. The value returned on success is the normalized
// form; the error names the original string the caller supplied.
func ParseEnumArgNormalized(args map[string]any, key, defaultVal string, normalize func(string) string, accepted ...string) (string, *mcp.CallToolResult) {
	return parseEnumArg(args, key, defaultVal, normalize, accepted)
}

func parseEnumArg(args map[string]any, key, defaultVal string, normalize func(string) string, accepted []string) (string, *mcp.CallToolResult) {
	raw, present := args[key]
	if !present || raw == nil {
		return defaultVal, nil
	}

	supplied, ok := raw.(string)
	if !ok {
		return "", enumArgError(fmt.Sprintf("%s: expected a string (%s), got %T", key, quoteList(accepted), raw))
	}
	supplied = strings.TrimSpace(supplied)
	if supplied == "" {
		return defaultVal, nil
	}

	compared := supplied
	if normalize != nil {
		compared = normalize(supplied)
	}
	if compared != "" && slices.Contains(accepted, compared) {
		return compared, nil
	}

	return "", enumArgError(fmt.Sprintf("%s: unsupported value %q (expected %s)", key, supplied, quoteList(accepted)))
}

func enumArgError(detail string) *mcp.CallToolResult {
	log.Printf("enum argument rejected: %s", detail)
	return NewToolResultError(detail)
}

func quoteList(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = strconv.Quote(value)
	}
	switch len(quoted) {
	case 0:
		return ""
	case 1:
		return quoted[0]
	case 2:
		return quoted[0] + " or " + quoted[1]
	default:
		return strings.Join(quoted[:len(quoted)-1], ", ") + ", or " + quoted[len(quoted)-1]
	}
}

// ParseMaxResults extracts 'max_results' argument and enforces limits.
func ParseMaxResults(args map[string]any, defaultVal, maxLimit int64) int64 {
	maxResults := defaultVal
	if max, ok := args["max_results"].(float64); ok && max > 0 {
		maxResults = int64(max)
		if maxResults > maxLimit {
			maxResults = maxLimit
		}
	}
	return maxResults
}
