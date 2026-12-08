package searchconsole

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	scapi "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const (
	defaultRowLimit = 100
	minRowLimit     = 1
	maxRowLimit     = 25000
	maxStartRow     = 1_000_000_000
)

var (
	domainProperty = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,}$`)
	countryCode    = regexp.MustCompile(`^[A-Za-z]{3}$`)
	bcp47          = regexp.MustCompile(`^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$`)
)

var (
	analyticsDimensions = []string{"query", "page", "country", "device", "date", "searchAppearance"}
	filterDimensions    = []string{"query", "page", "country", "device", "searchAppearance"}
	filterOperators     = []string{"equals", "not_equals", "contains", "not_contains", "including_regex", "excluding_regex"}
	searchTypes         = []string{"web", "image", "video", "news", "discover", "googleNews"}
	dataStates          = []string{"all", "final"}
	deviceFilters       = []string{"desktop", "mobile", "tablet"}
)

var dimensionAPI = map[string]string{
	"query":            "QUERY",
	"page":             "PAGE",
	"country":          "COUNTRY",
	"device":           "DEVICE",
	"date":             "DATE",
	"searchAppearance": "SEARCH_APPEARANCE",
}

var operatorAPI = map[string]string{
	"equals":          "EQUALS",
	"not_equals":      "NOT_EQUALS",
	"contains":        "CONTAINS",
	"not_contains":    "NOT_CONTAINS",
	"including_regex": "INCLUDING_REGEX",
	"excluding_regex": "EXCLUDING_REGEX",
}

var searchTypeAPI = map[string]string{
	"web":        "WEB",
	"image":      "IMAGE",
	"video":      "VIDEO",
	"news":       "NEWS",
	"discover":   "DISCOVER",
	"googleNews": "GOOGLE_NEWS",
}

var dataStateAPI = map[string]string{
	"all":   "ALL",
	"final": "FINAL",
}

var deviceAPI = map[string]string{
	"desktop": "DESKTOP",
	"mobile":  "MOBILE",
	"tablet":  "TABLET",
}

func validateSiteURL(raw string) (string, *mcp.CallToolResult) {
	site := strings.TrimSpace(raw)
	if site == "" {
		return "", common.NewToolResultError("site_url parameter is required")
	}
	if domain, ok := strings.CutPrefix(site, "sc-domain:"); ok {
		if !domainProperty.MatchString(domain) {
			return "", common.NewToolResultError("site_url domain property must look like sc-domain:example.com")
		}
		return site, nil
	}
	if _, errResult := validateHTTPURL(site, "site_url"); errResult != nil {
		return "", common.NewToolResultError("site_url must be an absolute http(s) URL or a sc-domain:example.com property")
	}
	return site, nil
}

func validateFeedpath(raw string) (string, *mcp.CallToolResult) {
	return validateURLOrPath(raw, "feedpath")
}

func validateOptionalLocation(raw, key string) (string, *mcp.CallToolResult) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return validateURLOrPath(raw, key)
}

func validateURLOrPath(raw, key string) (string, *mcp.CallToolResult) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", common.NewToolResultError(key + " parameter is required")
	}
	if strings.HasPrefix(value, "/") && !strings.ContainsAny(value, " \t\r\n") && !strings.Contains(value, "://") {
		return value, nil
	}
	if _, errResult := validateHTTPURL(value, key); errResult != nil {
		return "", common.NewToolResultError(key + " must be an absolute http(s) URL or a path starting with /")
	}
	return value, nil
}

func validateHTTPURL(raw, key string) (string, *mcp.CallToolResult) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", common.NewToolResultError(key + " parameter is required")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", common.NewToolResultError(key + " must be an absolute http(s) URL")
	}
	return value, nil
}

func validateLanguageCode(raw string) (string, *mcp.CallToolResult) {
	code := strings.TrimSpace(raw)
	if code == "" {
		return "", nil
	}
	if !bcp47.MatchString(code) {
		return "", common.NewToolResultError("language_code must be a BCP-47 tag such as en or en-US")
	}
	return code, nil
}

func parseSearchDate(value, key string) (time.Time, *mcp.CallToolResult) {
	parsed, err := time.Parse(time.DateOnly, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, common.NewToolResultError(fmt.Sprintf("%s must be YYYY-MM-DD, got %s", key, displayValue(value)))
	}
	return parsed, nil
}

func displayValue(value string) string {
	if len(value) > 80 {
		value = value[:80] + "..."
	}
	return strconv.Quote(value)
}

func optionalString(args map[string]any, key string) (string, *mcp.CallToolResult) {
	if args == nil {
		return "", nil
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return "", nil
	}
	text, ok := raw.(string)
	if !ok {
		return "", common.NewToolResultError(fmt.Sprintf("%s: expected a string, got %T", key, raw))
	}
	return strings.TrimSpace(text), nil
}

func parseBoundedInt(args map[string]any, key string, defaultVal, minVal, maxVal int64) (int64, *mcp.CallToolResult) {
	if args == nil {
		return defaultVal, nil
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return defaultVal, nil
	}
	number, ok, detail := coerceInt(raw)
	if !ok {
		return 0, common.NewToolResultError(fmt.Sprintf("%s: %s", key, detail))
	}
	if number < minVal || number > maxVal {
		return 0, common.NewToolResultError(fmt.Sprintf("%s: must be between %d and %d, got %d", key, minVal, maxVal, number))
	}
	return number, nil
}

func coerceInt(raw any) (int64, bool, string) {
	switch value := raw.(type) {
	case float64:
		if math.IsNaN(value) || math.IsInf(value, 0) || value != math.Trunc(value) || value > math.MaxInt64 || value < math.MinInt64 {
			return 0, false, fmt.Sprintf("expected an integer, got %v", raw)
		}
		return int64(value), true, ""
	case int:
		return int64(value), true, ""
	case int64:
		return value, true, ""
	case json.Number:
		number, err := value.Int64()
		if err != nil {
			return 0, false, fmt.Sprintf("expected an integer, got %s", displayValue(value.String()))
		}
		return number, true, ""
	case string:
		number, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return 0, false, fmt.Sprintf("expected an integer, got %s", displayValue(value))
		}
		return number, true, ""
	default:
		return 0, false, fmt.Sprintf("expected an integer, got %T", raw)
	}
}

func parseDimensions(args map[string]any) ([]string, *mcp.CallToolResult) {
	if args == nil {
		return nil, nil
	}
	raw, ok := args["dimensions"]
	if !ok || raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, common.NewToolResultError(fmt.Sprintf("dimensions: expected an array of strings, got %T", raw))
	}
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, common.NewToolResultError(fmt.Sprintf("dimensions: expected a string, got %T", item))
		}
		if strings.TrimSpace(text) == "" {
			return nil, common.NewToolResultError("dimensions: expected " + quoteAccepted(analyticsDimensions))
		}
		token, errResult := common.ParseEnumArg(map[string]any{"dimensions": text}, "dimensions", "", analyticsDimensions...)
		if errResult != nil {
			return nil, errResult
		}
		apiValue, errResult := mappedToken("dimensions", token, dimensionAPI)
		if errResult != nil {
			return nil, errResult
		}
		out = append(out, apiValue)
	}
	return out, nil
}

func buildAnalyticsRequest(args map[string]any) (string, *scapi.SearchAnalyticsQueryRequest, *mcp.CallToolResult) {
	siteRaw, errResult := common.RequireStringArg(args, "site_url")
	if errResult != nil {
		return "", nil, errResult
	}
	siteURL, errResult := validateSiteURL(siteRaw)
	if errResult != nil {
		return "", nil, errResult
	}
	startRaw, errResult := common.RequireStringArg(args, "start_date")
	if errResult != nil {
		return "", nil, errResult
	}
	endRaw, errResult := common.RequireStringArg(args, "end_date")
	if errResult != nil {
		return "", nil, errResult
	}
	start, errResult := parseSearchDate(startRaw, "start_date")
	if errResult != nil {
		return "", nil, errResult
	}
	end, errResult := parseSearchDate(endRaw, "end_date")
	if errResult != nil {
		return "", nil, errResult
	}
	if start.After(end) {
		return "", nil, common.NewToolResultError("start_date must be on or before end_date")
	}

	dimensions, errResult := parseDimensions(args)
	if errResult != nil {
		return "", nil, errResult
	}
	searchType, errResult := common.ParseEnumArg(args, "type", "", searchTypes...)
	if errResult != nil {
		return "", nil, errResult
	}
	dataState, errResult := common.ParseEnumArg(args, "data_state", "", dataStates...)
	if errResult != nil {
		return "", nil, errResult
	}
	rowLimit, errResult := parseBoundedInt(args, "row_limit", defaultRowLimit, minRowLimit, maxRowLimit)
	if errResult != nil {
		return "", nil, errResult
	}
	startRow, errResult := parseBoundedInt(args, "start_row", 0, 0, maxStartRow)
	if errResult != nil {
		return "", nil, errResult
	}
	groups, errResult := buildFilterGroups(args)
	if errResult != nil {
		return "", nil, errResult
	}

	req := &scapi.SearchAnalyticsQueryRequest{
		StartDate:             start.Format(time.DateOnly),
		EndDate:               end.Format(time.DateOnly),
		Dimensions:            dimensions,
		RowLimit:              rowLimit,
		StartRow:              startRow,
		DimensionFilterGroups: groups,
	}
	if searchType != "" {
		apiType, errResult := mappedToken("type", searchType, searchTypeAPI)
		if errResult != nil {
			return "", nil, errResult
		}
		req.Type = apiType
		req.SearchType = apiType
	}
	if dataState != "" {
		apiState, errResult := mappedToken("data_state", dataState, dataStateAPI)
		if errResult != nil {
			return "", nil, errResult
		}
		req.DataState = apiState
	}
	return siteURL, req, nil
}

func buildFilterGroups(args map[string]any) ([]*scapi.ApiDimensionFilterGroup, *mcp.CallToolResult) {
	var groups []*scapi.ApiDimensionFilterGroup
	if args != nil {
		if raw, ok := args["dimension_filter_groups"]; ok {
			parsed, errResult := parseFilterGroups(raw)
			if errResult != nil {
				return nil, errResult
			}
			groups = append(groups, parsed...)
		}
	}
	clean, errResult := cleanFilters(args)
	if errResult != nil {
		return nil, errResult
	}
	if len(clean) > 0 {
		groups = append(groups, &scapi.ApiDimensionFilterGroup{
			GroupType: "AND",
			Filters:   clean,
		})
	}
	return groups, nil
}

func cleanFilters(args map[string]any) ([]*scapi.ApiDimensionFilter, *mcp.CallToolResult) {
	query, errResult := optionalString(args, "query_filter")
	if errResult != nil {
		return nil, errResult
	}
	page, errResult := optionalString(args, "page_filter")
	if errResult != nil {
		return nil, errResult
	}
	country, errResult := optionalString(args, "country_filter")
	if errResult != nil {
		return nil, errResult
	}
	device, errResult := optionalString(args, "device_filter")
	if errResult != nil {
		return nil, errResult
	}

	var filters []*scapi.ApiDimensionFilter
	if query != "" {
		filters = append(filters, &scapi.ApiDimensionFilter{Dimension: "QUERY", Operator: "CONTAINS", Expression: query})
	}
	if page != "" {
		filters = append(filters, &scapi.ApiDimensionFilter{Dimension: "PAGE", Operator: "CONTAINS", Expression: page})
	}
	if country != "" {
		if !countryCode.MatchString(country) {
			return nil, common.NewToolResultError("country_filter must be a 3-letter ISO 3166-1 alpha-3 code")
		}
		filters = append(filters, &scapi.ApiDimensionFilter{Dimension: "COUNTRY", Operator: "EQUALS", Expression: strings.ToUpper(country)})
	}
	if device != "" {
		token, errResult := common.ParseEnumArg(map[string]any{"device_filter": device}, "device_filter", "", deviceFilters...)
		if errResult != nil {
			return nil, errResult
		}
		deviceValue, errResult := mappedToken("device_filter", token, deviceAPI)
		if errResult != nil {
			return nil, errResult
		}
		filters = append(filters, &scapi.ApiDimensionFilter{Dimension: "DEVICE", Operator: "EQUALS", Expression: deviceValue})
	}
	return filters, nil
}

func parseFilterGroups(raw any) ([]*scapi.ApiDimensionFilterGroup, *mcp.CallToolResult) {
	if raw == nil {
		return nil, nil
	}
	var items []any
	switch value := raw.(type) {
	case []any:
		items = value
	case string:
		if strings.TrimSpace(value) == "" {
			return nil, nil
		}
		if err := json.Unmarshal([]byte(value), &items); err != nil {
			return nil, common.NewToolResultError("dimension_filter_groups: expected an array of {filters:[{dimension, operator, expression}]} objects")
		}
	default:
		return nil, common.NewToolResultError(fmt.Sprintf("dimension_filter_groups: expected an array, got %T", raw))
	}
	groups := make([]*scapi.ApiDimensionFilterGroup, 0, len(items))
	for i, item := range items {
		group, errResult := parseFilterGroup(item, i)
		if errResult != nil {
			return nil, errResult
		}
		groups = append(groups, group)
	}
	return groups, nil
}

func parseFilterGroup(raw any, index int) (*scapi.ApiDimensionFilterGroup, *mcp.CallToolResult) {
	group, ok := raw.(map[string]any)
	if !ok {
		return nil, common.NewToolResultError(fmt.Sprintf("dimension_filter_groups: group %d must be an object", index))
	}
	if rawType, ok := group["group_type"]; ok && rawType != nil {
		text, ok := rawType.(string)
		if !ok {
			return nil, common.NewToolResultError(fmt.Sprintf("dimension_filter_groups: group %d group_type must be a string", index))
		}
		if _, errResult := common.ParseEnumArg(map[string]any{"group_type": text}, "group_type", "", "and"); errResult != nil {
			return nil, errResult
		}
	}
	filtersRaw, ok := group["filters"]
	if !ok || filtersRaw == nil {
		return nil, common.NewToolResultError(fmt.Sprintf("dimension_filter_groups: group %d needs a filters array", index))
	}
	filters, ok := filtersRaw.([]any)
	if !ok {
		return nil, common.NewToolResultError(fmt.Sprintf("dimension_filter_groups: group %d filters must be an array", index))
	}
	if len(filters) == 0 {
		return nil, common.NewToolResultError(fmt.Sprintf("dimension_filter_groups: group %d needs at least one filter", index))
	}
	out := make([]*scapi.ApiDimensionFilter, 0, len(filters))
	for _, item := range filters {
		filter, errResult := parseOneFilter(item)
		if errResult != nil {
			return nil, errResult
		}
		out = append(out, filter)
	}
	return &scapi.ApiDimensionFilterGroup{GroupType: "AND", Filters: out}, nil
}

func parseOneFilter(raw any) (*scapi.ApiDimensionFilter, *mcp.CallToolResult) {
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, common.NewToolResultError("dimension_filter_groups: each filter must be an object with dimension, operator, and expression")
	}
	dimension, errResult := requiredEnumField(fields, "dimension", filterDimensions...)
	if errResult != nil {
		return nil, errResult
	}
	operator, errResult := requiredEnumField(fields, "operator", filterOperators...)
	if errResult != nil {
		return nil, errResult
	}
	expression, errResult := requiredFilterString(fields, "expression")
	if errResult != nil {
		return nil, errResult
	}
	dimensionValue, errResult := mappedToken("dimension", dimension, dimensionAPI)
	if errResult != nil {
		return nil, errResult
	}
	operatorValue, errResult := mappedToken("operator", operator, operatorAPI)
	if errResult != nil {
		return nil, errResult
	}
	return &scapi.ApiDimensionFilter{
		Dimension:  dimensionValue,
		Operator:   operatorValue,
		Expression: expression,
	}, nil
}

// mappedToken turns a validated tool token into the Search Console API enum.
// A missing mapping is logged and returned as a tool error instead of sending
// an empty enum that Google would reject with an unstructured message.
func mappedToken(label, token string, table map[string]string) (string, *mcp.CallToolResult) {
	value, ok := table[token]
	if !ok || value == "" {
		log.Printf("searchconsole: %s value %q has no Search Console API mapping", label, token)
		return "", common.NewToolResultError(fmt.Sprintf("%s: unsupported value %s", label, strconv.Quote(token)))
	}
	return value, nil
}

func requiredEnumField(fields map[string]any, key string, accepted ...string) (string, *mcp.CallToolResult) {
	text, errResult := requiredFilterString(fields, key)
	if errResult != nil {
		return "", errResult
	}
	return common.ParseEnumArg(map[string]any{key: text}, key, "", accepted...)
}

func requiredFilterString(fields map[string]any, key string) (string, *mcp.CallToolResult) {
	raw, ok := fields[key]
	if !ok || raw == nil {
		return "", common.NewToolResultError(key + " parameter is required")
	}
	text, ok := raw.(string)
	if !ok {
		return "", common.NewToolResultError(fmt.Sprintf("%s: expected a string, got %T", key, raw))
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", common.NewToolResultError(key + " parameter is required")
	}
	return text, nil
}

func quoteAccepted(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = strconv.Quote(value)
	}
	return strings.Join(quoted, ", ")
}
