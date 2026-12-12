package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/analyticsdata/v1beta"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const (
	defaultPageSize int64 = 50
	minPageSize     int64 = 1
	maxPageSize     int64 = 200

	defaultReportLimit int64 = 100
	minReportLimit     int64 = 1
	maxReportLimit     int64 = 10000

	maxMinuteRangeAgo int64 = 59
)

var (
	propertyIDPattern  = regexp.MustCompile(`^[1-9][0-9]*$`)
	relativeDateFormat = regexp.MustCompile(`^(?:today|yesterday|[0-9]+daysAgo)$`)
)

func validationError(op, property, param, msg string) *mcp.CallToolResult {
	log.Printf("[analytics] validation failed op=%s property=%q param=%q err=%s", op, property, param, msg)
	return common.NewToolResultError(msg)
}

func parsePropertyArg(args map[string]any, op string) (string, *mcp.CallToolResult) {
	raw, exists := args["property"]
	if !exists || raw == nil {
		return "", validationError(op, "", "property", "property parameter is required")
	}
	rawStr, ok := raw.(string)
	if !ok {
		return "", validationError(op, "", "property", fmt.Sprintf("property: expected a string, got %T", raw))
	}
	trimmed := strings.TrimSpace(rawStr)
	if trimmed == "" {
		return "", validationError(op, rawStr, "property", "property parameter is required")
	}
	id := strings.TrimPrefix(trimmed, "properties/")
	if !propertyIDPattern.MatchString(id) {
		return "", validationError(op, rawStr, "property", fmt.Sprintf("property: invalid GA4 property %q (expected \"properties/<id>\" or a positive numeric ID)", trimmed))
	}
	return "properties/" + id, nil
}

func parseStringSliceArg(args map[string]any, key string, required bool, op, property string) ([]string, *mcp.CallToolResult) {
	raw, exists := args[key]
	if !exists || raw == nil {
		if required {
			return nil, validationError(op, property, key, key+" parameter is required")
		}
		return nil, nil
	}

	var out []string
	switch v := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			if required {
				return nil, validationError(op, property, key, key+" parameter cannot be empty")
			}
			return nil, nil
		}
		for part := range strings.SplitSeq(trimmed, ",") {
			item := strings.TrimSpace(part)
			if item == "" {
				return nil, validationError(op, property, key, key+": contains an empty entry")
			}
			out = append(out, item)
		}
	case []string:
		for i, item := range v {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				return nil, validationError(op, property, key, fmt.Sprintf("%s[%d]: name cannot be empty", key, i))
			}
			out = append(out, trimmed)
		}
	case []any:
		out = make([]string, 0, len(v))
		for i, elem := range v {
			str, ok := elem.(string)
			if !ok {
				return nil, validationError(op, property, key, fmt.Sprintf("%s[%d]: expected a string, got %T", key, i, elem))
			}
			trimmed := strings.TrimSpace(str)
			if trimmed == "" {
				return nil, validationError(op, property, key, fmt.Sprintf("%s[%d]: name cannot be empty", key, i))
			}
			out = append(out, trimmed)
		}
	default:
		return nil, validationError(op, property, key, fmt.Sprintf("%s: expected an array of strings, got %T", key, raw))
	}

	if required && len(out) == 0 {
		return nil, validationError(op, property, key, key+" must contain at least one value")
	}
	return out, nil
}

func parseBoundedIntArg(args map[string]any, key string, defaultVal, minVal, maxVal int64, op, property string) (int64, *mcp.CallToolResult) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return defaultVal, nil
	}
	num, errMsg := coerceInt64(raw)
	if errMsg != "" {
		return 0, validationError(op, property, key, fmt.Sprintf("%s: %s", key, errMsg))
	}
	if num < minVal || num > maxVal {
		if maxVal == math.MaxInt64 {
			return 0, validationError(op, property, key, fmt.Sprintf("%s: must be >= %d, got %d", key, minVal, num))
		}
		return 0, validationError(op, property, key, fmt.Sprintf("%s: must be between %d and %d, got %d", key, minVal, maxVal, num))
	}
	return num, nil
}

func coerceInt64(raw any) (int64, string) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) || v >= 9223372036854775808.0 || v < -9223372036854775808.0 {
			return 0, fmt.Sprintf("expected an integer, got %v", raw)
		}
		return int64(v), ""
	case int:
		return int64(v), ""
	case int64:
		return v, ""
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, fmt.Sprintf("expected an integer, got %q", v.String())
		}
		return n, ""
	default:
		return 0, fmt.Sprintf("expected an integer, got %T", raw)
	}
}

func parseBoolArgStrict(args map[string]any, key string, defaultVal bool, op, property string) (bool, *mcp.CallToolResult) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return defaultVal, nil
	}
	val, ok := raw.(bool)
	if !ok {
		return false, validationError(op, property, key, fmt.Sprintf("%s: expected a boolean, got %T", key, raw))
	}
	return val, nil
}

func parseOptionalStringStrict(args map[string]any, key, op, property string) (string, *mcp.CallToolResult) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return "", nil
	}
	val, ok := raw.(string)
	if !ok {
		return "", validationError(op, property, key, fmt.Sprintf("%s: expected a string, got %T", key, raw))
	}
	return strings.TrimSpace(val), nil
}

func toObjectSlice(raw any) ([]map[string]any, string) {
	switch items := raw.(type) {
	case []map[string]any:
		return items, ""
	case []any:
		out := make([]map[string]any, 0, len(items))
		for _, elem := range items {
			obj, ok := elem.(map[string]any)
			if !ok || obj == nil {
				return nil, fmt.Sprintf("each element must be a JSON object, got %T", elem)
			}
			out = append(out, obj)
		}
		return out, ""
	default:
		return nil, fmt.Sprintf("expected an array of objects, got %T", raw)
	}
}

func pickAliasArg(args map[string]any, primary, alias string) (any, bool) {
	if raw, ok := args[primary]; ok {
		return raw, true
	}
	if alias != "" {
		if raw, ok := args[alias]; ok {
			return raw, true
		}
	}
	return nil, false
}

func pickObjectFieldAlias(obj map[string]any, primary, alias string) (any, bool, bool) {
	vPrimary, okPrimary := obj[primary]
	vAlias, okAlias := obj[alias]
	if okPrimary && okAlias {
		return nil, true, true
	}
	if okPrimary {
		return vPrimary, true, false
	}
	if okAlias {
		return vAlias, true, false
	}
	return nil, false, false
}

func parseMinuteRanges(args map[string]any, op, property string) ([]*analyticsdata.MinuteRange, *mcp.CallToolResult) {
	raw, exists := pickAliasArg(args, "minute_ranges", "minuteRanges")
	if !exists || raw == nil {
		return nil, nil
	}
	objs, errMsg := toObjectSlice(raw)
	if errMsg != "" {
		return nil, validationError(op, property, "minute_ranges", "minute_ranges: "+errMsg)
	}
	if len(objs) == 0 {
		return nil, nil
	}

	out := make([]*analyticsdata.MinuteRange, 0, len(objs))
	for i, obj := range objs {
		for k := range obj {
			switch k {
			case "name", "start_minutes_ago", "startMinutesAgo", "end_minutes_ago", "endMinutesAgo":
			default:
				return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d]: unknown field %q", i, k))
			}
		}

		mr := &analyticsdata.MinuteRange{}
		if rawName, ok := obj["name"]; ok && rawName != nil {
			name, ok := rawName.(string)
			if !ok {
				return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d].name: expected a string, got %T", i, rawName))
			}
			name = strings.TrimSpace(name)
			if errMsg := validateRangeName(name); errMsg != "" {
				return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d].name: %s", i, errMsg))
			}
			mr.Name = name
		}

		startVal := int64(29)
		if rawStart, hasStart, conflict := pickObjectFieldAlias(obj, "start_minutes_ago", "startMinutesAgo"); conflict {
			return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d]: specify either start_minutes_ago or startMinutesAgo, not both", i))
		} else if hasStart && rawStart != nil {
			parsed, errMsg := coerceInt64(rawStart)
			if errMsg != "" {
				return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d].start_minutes_ago: %s", i, errMsg))
			}
			if parsed < 0 || parsed > maxMinuteRangeAgo {
				return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d].start_minutes_ago: must be between 0 and %d, got %d", i, maxMinuteRangeAgo, parsed))
			}
			startVal = parsed
			if startVal == 0 {
				mr.ForceSendFields = append(mr.ForceSendFields, "StartMinutesAgo")
			}
		}
		mr.StartMinutesAgo = startVal

		endVal := int64(0)
		if rawEnd, hasEnd, conflict := pickObjectFieldAlias(obj, "end_minutes_ago", "endMinutesAgo"); conflict {
			return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d]: specify either end_minutes_ago or endMinutesAgo, not both", i))
		} else if hasEnd && rawEnd != nil {
			parsed, errMsg := coerceInt64(rawEnd)
			if errMsg != "" {
				return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d].end_minutes_ago: %s", i, errMsg))
			}
			if parsed < 0 || parsed > maxMinuteRangeAgo {
				return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d].end_minutes_ago: must be between 0 and %d, got %d", i, maxMinuteRangeAgo, parsed))
			}
			endVal = parsed
			if endVal == 0 {
				mr.ForceSendFields = append(mr.ForceSendFields, "EndMinutesAgo")
			}
		}
		mr.EndMinutesAgo = endVal

		if mr.EndMinutesAgo > mr.StartMinutesAgo {
			return nil, validationError(op, property, "minute_ranges", fmt.Sprintf("minute_ranges[%d]: end_minutes_ago (%d) cannot exceed start_minutes_ago (%d)", i, mr.EndMinutesAgo, mr.StartMinutesAgo))
		}
		out = append(out, mr)
	}
	return out, nil
}

func parseDateRanges(args map[string]any, op, property string) ([]*analyticsdata.DateRange, *mcp.CallToolResult) {
	raw, exists := pickAliasArg(args, "date_ranges", "dateRanges")
	if !exists || raw == nil {
		return nil, validationError(op, property, "date_ranges", "date_ranges parameter is required")
	}
	objs, errMsg := toObjectSlice(raw)
	if errMsg != "" {
		return nil, validationError(op, property, "date_ranges", "date_ranges: "+errMsg)
	}
	if len(objs) == 0 {
		return nil, validationError(op, property, "date_ranges", "date_ranges must contain at least one {start_date, end_date} range")
	}

	out := make([]*analyticsdata.DateRange, 0, len(objs))
	for i, obj := range objs {
		for k := range obj {
			switch k {
			case "name", "start_date", "startDate", "end_date", "endDate":
			default:
				return nil, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d]: unknown field %q", i, k))
			}
		}

		dr := &analyticsdata.DateRange{}
		if rawName, ok := obj["name"]; ok && rawName != nil {
			name, ok := rawName.(string)
			if !ok {
				return nil, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d].name: expected a string, got %T", i, rawName))
			}
			name = strings.TrimSpace(name)
			if errMsg := validateRangeName(name); errMsg != "" {
				return nil, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d].name: %s", i, errMsg))
			}
			dr.Name = name
		}

		rawStart, hasStart, conflict := pickObjectFieldAlias(obj, "start_date", "startDate")
		if conflict {
			return nil, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d]: specify either start_date or startDate, not both", i))
		}
		startDate, startParsed, errResult := parseGA4DateField(rawStart, hasStart, i, "start_date", op, property)
		if errResult != nil {
			return nil, errResult
		}
		dr.StartDate = startDate

		rawEnd, hasEnd, conflict := pickObjectFieldAlias(obj, "end_date", "endDate")
		if conflict {
			return nil, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d]: specify either end_date or endDate, not both", i))
		}
		endDate, endParsed, errResult := parseGA4DateField(rawEnd, hasEnd, i, "end_date", op, property)
		if errResult != nil {
			return nil, errResult
		}
		dr.EndDate = endDate

		if !startParsed.IsZero() && !endParsed.IsZero() && startParsed.After(endParsed) {
			return nil, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d]: start_date %q cannot be after end_date %q", i, startDate, endDate))
		}
		out = append(out, dr)
	}
	return out, nil
}

func parseGA4DateField(raw any, present bool, idx int, field, op, property string) (string, time.Time, *mcp.CallToolResult) {
	if !present || raw == nil {
		return "", time.Time{}, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d].%s is required", idx, field))
	}
	s, ok := raw.(string)
	if !ok {
		return "", time.Time{}, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d].%s: expected a string, got %T", idx, field, raw))
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", time.Time{}, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d].%s is required", idx, field))
	}
	if relativeDateFormat.MatchString(s) {
		return s, time.Time{}, nil
	}
	parsed, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return "", time.Time{}, validationError(op, property, "date_ranges", fmt.Sprintf("date_ranges[%d].%s: invalid date %s (expected YYYY-MM-DD, \"today\", \"yesterday\", or \"NdaysAgo\")", idx, field, strconv.Quote(s)))
	}
	return s, parsed, nil
}

func validateRangeName(name string) string {
	if strings.HasPrefix(name, "date_range_") || strings.HasPrefix(name, "RESERVED_") {
		return fmt.Sprintf("cannot start with \"date_range_\" or \"RESERVED_\" (got %q)", name)
	}
	return ""
}

func parseDimensionFilter(args map[string]any, op, property string) (*analyticsdata.FilterExpression, *mcp.CallToolResult) {
	raw, exists := args["dimension_filter"]
	if !exists || raw == nil {
		return nil, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, validationError(op, property, "dimension_filter", fmt.Sprintf("dimension_filter: expected a JSON object, got %T", raw))
	}
	fe, errResult := decodeStrictJSON[*analyticsdata.FilterExpression](obj, "dimension_filter", op, property)
	if errResult != nil {
		return nil, errResult
	}
	if !hasFilterContent(fe) {
		return nil, validationError(op, property, "dimension_filter", "dimension_filter: must set at least one of filter, andGroup, orGroup, or notExpression")
	}
	return fe, nil
}

func hasFilterContent(fe *analyticsdata.FilterExpression) bool {
	if fe == nil {
		return false
	}
	if fe.Filter != nil {
		if strings.TrimSpace(fe.Filter.FieldName) == "" {
			return false
		}
		return fe.Filter.StringFilter != nil ||
			fe.Filter.InListFilter != nil ||
			fe.Filter.NumericFilter != nil ||
			fe.Filter.BetweenFilter != nil ||
			fe.Filter.EmptyFilter != nil
	}
	if fe.AndGroup != nil && len(fe.AndGroup.Expressions) > 0 {
		for _, expr := range fe.AndGroup.Expressions {
			if !hasFilterContent(expr) {
				return false
			}
		}
		return true
	}
	if fe.OrGroup != nil && len(fe.OrGroup.Expressions) > 0 {
		for _, expr := range fe.OrGroup.Expressions {
			if !hasFilterContent(expr) {
				return false
			}
		}
		return true
	}
	if fe.NotExpression != nil {
		return hasFilterContent(fe.NotExpression)
	}
	return false
}

func parseOrderBys(args map[string]any, op, property string) ([]*analyticsdata.OrderBy, *mcp.CallToolResult) {
	raw, exists := args["order_bys"]
	if !exists || raw == nil {
		return nil, nil
	}
	objs, errMsg := toObjectSlice(raw)
	if errMsg != "" {
		return nil, validationError(op, property, "order_bys", "order_bys: "+errMsg)
	}
	if len(objs) == 0 {
		return nil, nil
	}
	out := make([]*analyticsdata.OrderBy, 0, len(objs))
	for i, obj := range objs {
		item, errResult := decodeStrictJSON[*analyticsdata.OrderBy](obj, "order_bys", op, property)
		if errResult != nil {
			return nil, errResult
		}
		if item == nil || (item.Dimension == nil && item.Metric == nil && item.Pivot == nil) {
			return nil, validationError(op, property, "order_bys", fmt.Sprintf("order_bys[%d]: must specify dimension, metric, or pivot ordering", i))
		}
		if item.Dimension != nil && strings.TrimSpace(item.Dimension.DimensionName) == "" {
			return nil, validationError(op, property, "order_bys", fmt.Sprintf("order_bys[%d].dimension.dimensionName is required", i))
		}
		if item.Metric != nil && strings.TrimSpace(item.Metric.MetricName) == "" {
			return nil, validationError(op, property, "order_bys", fmt.Sprintf("order_bys[%d].metric.metricName is required", i))
		}
		out = append(out, item)
	}
	return out, nil
}

func decodeStrictJSON[T any](raw any, key, op, property string) (T, *mcp.CallToolResult) {
	var zero T
	encoded, err := json.Marshal(raw)
	if err != nil {
		return zero, validationError(op, property, key, fmt.Sprintf("%s: failed to encode JSON value: %v", key, err))
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.DisallowUnknownFields()
	var parsed T
	if err := dec.Decode(&parsed); err != nil {
		return zero, validationError(op, property, key, fmt.Sprintf("%s: invalid GA4 schema: %v", key, err))
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return zero, validationError(op, property, key, fmt.Sprintf("%s: unexpected trailing JSON data", key))
	}
	return parsed, nil
}

func buildDimensions(names []string) []*analyticsdata.Dimension {
	if len(names) == 0 {
		return nil
	}
	dims := make([]*analyticsdata.Dimension, len(names))
	for i, name := range names {
		dims[i] = &analyticsdata.Dimension{Name: name}
	}
	return dims
}

func buildMetrics(names []string) []*analyticsdata.Metric {
	if len(names) == 0 {
		return nil
	}
	metrics := make([]*analyticsdata.Metric, len(names))
	for i, name := range names {
		metrics[i] = &analyticsdata.Metric{Name: name}
	}
	return metrics
}
