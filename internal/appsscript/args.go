package appsscript

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

var (
	scriptIDPattern       = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
	userSymbolPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	serviceIDPattern      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]*$`)
	serviceVersionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	knownProcessTypes     = []string{"PROCESS_TYPE_UNSPECIFIED", "ADD_ON", "EXECUTION_API", "TIME_DRIVEN", "TRIGGER", "WEBAPP", "EDITOR", "SIMPLE_TRIGGER", "MENU", "BATCH_TASK"}
	knownProcessStatuses  = []string{"PROCESS_STATUS_UNSPECIFIED", "RUNNING", "PAUSED", "COMPLETED", "CANCELED", "FAILED", "TIMED_OUT", "UNKNOWN", "DELAYED", "EXECUTION_DISABLED"}
)

func explicitAccount(request *mcp.CallToolRequest) (string, *mcp.CallToolResult) {
	args := common.Args(request)
	if args == nil {
		return "", accountRequiredError()
	}
	raw, ok := args["account"]
	if !ok || raw == nil {
		return "", accountRequiredError()
	}
	account, ok := raw.(string)
	if !ok {
		return "", common.NewToolResultError("account must be a string. Pass the mailbox explicitly, for example user@example.com. Apps Script tools do not fall back to the default account.")
	}
	account = strings.TrimSpace(account)
	if account == "" {
		return "", accountRequiredError()
	}
	return account, nil
}

func accountRequiredError() *mcp.CallToolResult {
	return common.NewToolResultError("account parameter is required. Pass the mailbox explicitly, for example user@example.com. Apps Script tools do not fall back to the default account.")
}

func parseProvisionRequest(args map[string]any) (recipeRequest, *mcp.CallToolResult) {
	var req recipeRequest
	var errResult *mcp.CallToolResult
	req.Recipe, _, errResult = optionalString(args, "recipe")
	if errResult != nil {
		return recipeRequest{}, errResult
	}
	if _, present := args["recipe"]; present && strings.TrimSpace(stringArg(args, "recipe")) == "" && args["recipe"] != nil {
		if _, ok := args["recipe"].(string); ok {
			return recipeRequest{}, common.NewToolResultError("recipe must not be empty")
		}
	}
	title, titleSet, errResult := optionalString(args, "title")
	if errResult != nil {
		return recipeRequest{}, errResult
	}
	req.Title = title
	req.TitleSet = titleSet
	req.TimeZone, _, errResult = optionalString(args, "time_zone")
	if errResult != nil {
		return recipeRequest{}, errResult
	}
	scriptID, scriptSet, errResult := optionalString(args, "script_id")
	if errResult != nil {
		return recipeRequest{}, errResult
	}
	if scriptSet {
		validated, err := validateScriptID(scriptID, true)
		if err != nil {
			return recipeRequest{}, common.NewToolResultError(err.Error())
		}
		req.ScriptID = validated
	}
	var err error
	req.ConfirmUpdateActive, err = parseBool(args, "confirm_update_active", false)
	if err != nil {
		return recipeRequest{}, common.NewToolResultError(err.Error())
	}
	req.DryRun, err = parseBool(args, "dry_run", false)
	if err != nil {
		return recipeRequest{}, common.NewToolResultError(err.Error())
	}
	source, sourceSet, errResult := rawString(args, "source")
	if errResult != nil {
		return recipeRequest{}, errResult
	}
	req.SourceSet = sourceSet
	req.Source = source
	if sourceSet && source == "" {
		return recipeRequest{}, common.NewToolResultError("source must not be empty")
	}
	if _, ok := args["files"]; ok && args["files"] != nil {
		files, err := parseFiles(args["files"])
		if err != nil {
			return recipeRequest{}, common.NewToolResultError(err.Error())
		}
		req.Files = files
		req.FilesSet = true
	}
	if _, ok := args["advanced_services"]; ok && args["advanced_services"] != nil {
		services, err := parseAdvanced(args["advanced_services"])
		if err != nil {
			return recipeRequest{}, common.NewToolResultError(err.Error())
		}
		if len(services) == 0 {
			return recipeRequest{}, common.NewToolResultError("advanced_services must not be empty")
		}
		req.Services = services
		req.ServicesSet = true
	}
	return req, nil
}

func rawString(args map[string]any, key string) (string, bool, *mcp.CallToolResult) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", true, common.NewToolResultError(key + " must be a string")
	}
	return value, true, nil
}

func stringArg(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return value
}

func optionalString(args map[string]any, key string) (string, bool, *mcp.CallToolResult) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", true, common.NewToolResultError(key + " must be a string")
	}
	return strings.TrimSpace(value), true, nil
}

func parseBool(args map[string]any, key string, fallback bool) (bool, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return fallback, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be a boolean", key)
	}
	return value, nil
}

func validateScriptID(id string, required bool) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		if required {
			return "", fmt.Errorf("script_id parameter is required")
		}
		return "", nil
	}
	if !scriptIDPattern.MatchString(id) {
		return "", fmt.Errorf("script_id must be the Apps Script project id, for example script-id-123")
	}
	return id, nil
}

func parsePageSize(args map[string]any) (int64, error) {
	raw, ok := args["page_size"]
	if !ok || raw == nil {
		return 20, nil
	}
	var n int64
	switch value := raw.(type) {
	case float64:
		if value != math.Trunc(value) {
			return 0, fmt.Errorf("page_size must be an integer from 1 to 200")
		}
		n = int64(value)
	case int:
		n = int64(value)
	case int64:
		n = value
	case json.Number:
		parsed, err := value.Int64()
		if err != nil {
			return 0, fmt.Errorf("page_size must be an integer from 1 to 200")
		}
		n = parsed
	default:
		return 0, fmt.Errorf("page_size must be an integer from 1 to 200")
	}
	if n < 1 || n > 200 {
		return 0, fmt.Errorf("page_size must be from 1 to 200")
	}
	return n, nil
}

func parseOptionalEnumList(args map[string]any, key string, allowed []string) ([]string, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, nil
	}
	items, err := parseStringList(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	for _, item := range items {
		if !slices.Contains(allowed, item) {
			return nil, fmt.Errorf("%s: unsupported value %q", key, item)
		}
	}
	return items, nil
}

func parseStringList(raw any) ([]string, error) {
	switch value := raw.(type) {
	case string:
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("must not be empty")
		}
		var items []string
		for part := range strings.SplitSeq(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			items = append(items, part)
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("must not be empty")
		}
		return items, nil
	case []string:
		return append([]string(nil), value...), nil
	case []any:
		if len(value) == 0 {
			return nil, fmt.Errorf("must not be empty")
		}
		items := make([]string, 0, len(value))
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("entries must be strings")
			}
			text = strings.TrimSpace(text)
			if text == "" {
				return nil, fmt.Errorf("entries must not be empty")
			}
			items = append(items, text)
		}
		return items, nil
	default:
		return nil, fmt.Errorf("must be an array of strings or a comma-separated string")
	}
}

func parseFiles(raw any) ([]inputFile, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("files must be an array of {name, type, source}")
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("files must not be empty")
	}
	out := make([]inputFile, 0, len(items))
	for _, item := range items {
		fields, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("files entries must be objects with name, type, and source")
		}
		name, _ := fields["name"].(string)
		fileType, _ := fields["type"].(string)
		source, ok := fields["source"].(string)
		if !ok {
			return nil, fmt.Errorf("file %q is missing string source", strings.TrimSpace(name))
		}
		out = append(out, inputFile{Name: name, Type: fileType, Source: source})
	}
	return out, nil
}

func parseAdvanced(raw any) ([]serviceSpec, error) {
	switch value := raw.(type) {
	case string:
		return parseAdvancedString(value)
	case map[string]any:
		spec, err := serviceFromMap(value)
		if err != nil {
			return nil, err
		}
		return []serviceSpec{spec}, nil
	case []any:
		if len(value) == 0 {
			return nil, fmt.Errorf("advanced_services must not be empty")
		}
		specs := make([]serviceSpec, 0, len(value))
		for _, item := range value {
			switch entry := item.(type) {
			case string:
				spec, err := parseAdvancedEntry(entry)
				if err != nil {
					return nil, err
				}
				specs = append(specs, spec)
			case map[string]any:
				spec, err := serviceFromMap(entry)
				if err != nil {
					return nil, err
				}
				specs = append(specs, spec)
			default:
				return nil, fmt.Errorf("advanced_services entries must be objects or userSymbol:serviceId:version strings")
			}
		}
		return specs, nil
	default:
		return nil, fmt.Errorf("advanced_services must be a JSON array or a comma-separated userSymbol:serviceId:version list")
	}
}

func parseAdvancedString(raw string) ([]serviceSpec, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, fmt.Errorf("advanced_services must not be empty")
	}
	if strings.HasPrefix(text, "[") || strings.HasPrefix(text, "{") {
		var parsed any
		if err := json.Unmarshal([]byte(text), &parsed); err != nil {
			return nil, fmt.Errorf("advanced_services is not valid JSON: %w", err)
		}
		return parseAdvanced(parsed)
	}
	var specs []serviceSpec
	for part := range strings.SplitSeq(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		spec, err := parseAdvancedEntry(part)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("advanced_services must not be empty")
	}
	return specs, nil
}

func parseAdvancedEntry(raw string) (serviceSpec, error) {
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		return serviceSpec{}, fmt.Errorf("advanced service %q must be userSymbol:serviceId:version", raw)
	}
	return serviceSpec{
		UserSymbol: strings.TrimSpace(parts[0]),
		ServiceID:  strings.TrimSpace(parts[1]),
		Version:    strings.TrimSpace(parts[2]),
	}, nil
}

func serviceFromMap(fields map[string]any) (serviceSpec, error) {
	spec := serviceSpec{
		UserSymbol: mapString(fields, "user_symbol", "userSymbol"),
		ServiceID:  mapString(fields, "service_id", "serviceId"),
		Version:    mapString(fields, "version"),
	}
	if spec.UserSymbol == "" || spec.ServiceID == "" || spec.Version == "" {
		return serviceSpec{}, fmt.Errorf("advanced service entries require user_symbol, service_id, and version")
	}
	return spec, nil
}

func mapString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		raw, ok := fields[key]
		if !ok || raw == nil {
			continue
		}
		value, ok := raw.(string)
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}
