package analytics

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
)

var safeAccountArg = regexp.MustCompile(`^[A-Za-z0-9._%+\-@]+$`)

// AccessGuidance explains how to enable Google Analytics 4 APIs and grant the
// required read-only OAuth scope.
func AccessGuidance(account string) string {
	cmd := "gsuite-mcp auth"
	if account != "" && safeAccountArg.MatchString(account) {
		cmd = "gsuite-mcp auth " + account
	}
	return "Enable analyticsdata.googleapis.com and analyticsadmin.googleapis.com in your GCP project, set features.analytics to true in config.json (or enable analytics for this account), and re-authenticate with: " + cmd
}

var apiFieldToToolParam = []struct {
	token string
	param string
}{
	{"dimension_filter", "dimension_filter"},
	{"dimensionfilter", "dimension_filter"},
	{"order_bys", "order_bys"},
	{"orderbys", "order_bys"},
	{"orderby", "order_bys"},
	{"date_ranges", "date_ranges"},
	{"dateranges", "date_ranges"},
	{"daterange", "date_ranges"},
	{"startdate", "date_ranges"},
	{"enddate", "date_ranges"},
	{"minute_ranges", "minute_ranges"},
	{"minuteranges", "minute_ranges"},
	{"minuterange", "minute_ranges"},
	{"minutesago", "minute_ranges"},
	{"dimensions", "dimensions"},
	{"dimension", "dimensions"},
	{"metrics", "metrics"},
	{"metric", "metrics"},
	{"property", "property"},
	{"limit", "limit"},
	{"offset", "offset"},
	{"page_size", "page_size"},
	{"pagesize", "page_size"},
	{"page_token", "page_token"},
	{"pagetoken", "page_token"},
}

func formatAPIError(op, account, property, fallbackParam string, err error) *mcp.CallToolResult {
	apiErr, hasAPI := errors.AsType[*googleapi.Error](err)
	statusCode := 0
	apiStatus := ""
	param := fallbackParam
	detailMsg := err.Error()

	if hasAPI {
		statusCode = apiErr.Code
		apiStatus = extractGoogleAPIStatus(apiErr)
		if extracted := extractAPIParameter(apiErr); extracted != "" {
			param = extracted
		}
		if strings.TrimSpace(apiErr.Message) != "" {
			detailMsg = apiErr.Message
		}
	}

	if param == "" {
		param = inferParamFromText(detailMsg)
	}

	log.Printf("[analytics] API error op=%s property=%q param=%q status=%d api_status=%q err=%v", op, property, param, statusCode, apiStatus, err)

	var b strings.Builder
	fmt.Fprintf(&b, "Analytics API error during %s", op)
	if statusCode > 0 {
		if apiStatus != "" {
			fmt.Fprintf(&b, " (status %d (%s))", statusCode, apiStatus)
		} else {
			fmt.Fprintf(&b, " (status %d)", statusCode)
		}
	}
	if property != "" {
		fmt.Fprintf(&b, " for property %s", property)
	}
	if param != "" {
		fmt.Fprintf(&b, " [parameter %q]", param)
	}
	fmt.Fprintf(&b, ": %s", detailMsg)

	if scopeMsg, ok := auth.InsufficientScopeMessage(account, auth.ScopeAnalyticsReadonly, err); ok {
		fmt.Fprintf(&b, ". %s %s", scopeMsg, AccessGuidance(account))
	} else if isAccessOrPermissionError(apiErr, err) {
		fmt.Fprintf(&b, ". %s", AccessGuidance(account))
	}

	return common.NewToolResultError(b.String())
}

func nilAPIResponse(op, property string) *mcp.CallToolResult {
	log.Printf("[analytics] API returned empty response op=%s property=%q", op, property)
	if property != "" {
		return common.NewToolResultError(fmt.Sprintf("Analytics API returned an empty response during %s for property %s", op, property))
	}
	return common.NewToolResultError(fmt.Sprintf("Analytics API returned an empty response during %s", op))
}

func extractGoogleAPIStatus(apiErr *googleapi.Error) string {
	if apiErr == nil {
		return ""
	}
	if apiErr.Body != "" {
		var envelope struct {
			Error struct {
				Status string `json:"status"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(apiErr.Body), &envelope) == nil && envelope.Error.Status != "" {
			return envelope.Error.Status
		}
	}
	for _, item := range apiErr.Errors {
		if item.Reason != "" {
			return item.Reason
		}
	}
	if apiErr.Code > 0 {
		return strings.ToUpper(strings.ReplaceAll(http.StatusText(apiErr.Code), " ", "_"))
	}
	return ""
}

func extractAPIParameter(apiErr *googleapi.Error) string {
	if apiErr == nil {
		return ""
	}
	for _, rawDetail := range apiErr.Details {
		m, ok := rawDetail.(map[string]any)
		if !ok {
			continue
		}
		violations, ok := m["fieldViolations"].([]any)
		if !ok {
			continue
		}
		for _, v := range violations {
			entry, ok := v.(map[string]any)
			if !ok {
				continue
			}
			field, _ := entry["field"].(string)
			if param := inferParamFromText(field); param != "" {
				return param
			}
			if trimmed := strings.TrimSpace(field); trimmed != "" {
				return trimmed
			}
		}
	}
	if param := inferParamFromText(apiErr.Message); param != "" {
		return param
	}
	return inferParamFromText(apiErr.Body)
}

func inferParamFromText(text string) string {
	lower := strings.ToLower(text)
	for _, candidate := range apiFieldToToolParam {
		if strings.Contains(lower, candidate.token) {
			return candidate.param
		}
	}
	return ""
}

func isAccessOrPermissionError(apiErr *googleapi.Error, err error) bool {
	if apiErr != nil && apiErr.Code == http.StatusForbidden {
		return true
	}
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "403") && (strings.Contains(lower, "permission") ||
		strings.Contains(lower, "disabled") ||
		strings.Contains(lower, "has not been used") ||
		strings.Contains(lower, "insufficient"))
}
