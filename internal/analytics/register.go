package analytics

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers read-only Google Analytics 4 tools with the MCP server.
// Call this only when features.analytics is enabled.
func RegisterTools(s *mcp.Server) {
	s.AddTool(common.NewTool("analytics_list_properties",
		common.WithReadOnlyHint(),
		common.WithDescription("List accessible Google Analytics 4 account summaries and property IDs. Returns account_summaries with property resource names (for example properties/200001), display_name, property_type, count, and next_page_token."),
		common.WithAccountParam(),
		common.WithNumber("page_size", common.Description("Maximum account summaries per page (1-200). Default 50.")),
		common.WithPageToken(),
	), common.Guard(HandleAnalyticsListProperties))

	s.AddTool(common.NewTool("analytics_run_realtime_report",
		common.WithReadOnlyHint(),
		common.WithDescription("Run a read-only Google Analytics 4 realtime report for recent event activity (up to 30 minutes for standard properties, 60 minutes for 360). Accepts property, metrics, optional dimensions, minute_ranges, dimension_filter, limit, and return_property_quota."),
		common.WithAccountParam(),
		common.WithString("property", common.Required(), common.Description("GA4 property resource name or numeric ID (for example \"properties/200001\" or \"200001\").")),
		common.WithArray("dimensions", common.Description("Optional GA4 realtime dimension names (for example [\"unifiedScreenName\", \"country\", \"deviceCategory\"])."), common.WithStringItems()),
		common.WithArray("metrics", common.Required(), common.Description("Required GA4 realtime metric names (for example [\"screenPageViews\", \"activeUsers\"])."), common.WithStringItems()),
		common.WithArray("minute_ranges", common.Description("Optional array of {name, start_minutes_ago, end_minutes_ago} objects (also accepts startMinutesAgo/endMinutesAgo)."), common.WithObjectItems()),
		common.WithObject("dimension_filter", common.Description("Optional GA4 FilterExpression JSON object for filtering dimensions.")),
		common.WithNumber("limit", common.Description("Maximum rows to return (1-10000). Default 100.")),
		common.WithBoolean("return_property_quota", common.Description("Include GA4 property quota status in the response. Default false.")),
	), common.Guard(HandleAnalyticsRunRealtimeReport))

	s.AddTool(common.NewTool("analytics_run_report",
		common.WithReadOnlyHint(),
		common.WithDescription("Run a read-only Google Analytics 4 report over historical date ranges. Accepts property, date_ranges, metrics, optional dimensions, dimension_filter, order_bys, limit, offset, and return_property_quota."),
		common.WithAccountParam(),
		common.WithString("property", common.Required(), common.Description("GA4 property resource name or numeric ID (for example \"properties/200001\" or \"200001\").")),
		common.WithArray("date_ranges", common.Required(), common.Description("Required array of {start_date, end_date, name} objects (also accepts startDate/endDate) using YYYY-MM-DD, \"today\", \"yesterday\", or \"NdaysAgo\"."), common.WithObjectItems()),
		common.WithArray("dimensions", common.Description("Optional GA4 dimension names (for example [\"pagePath\", \"country\"])."), common.WithStringItems()),
		common.WithArray("metrics", common.Required(), common.Description("Required GA4 metric names (for example [\"screenPageViews\", \"sessions\"])."), common.WithStringItems()),
		common.WithObject("dimension_filter", common.Description("Optional GA4 FilterExpression JSON object for filtering dimensions.")),
		common.WithArray("order_bys", common.Description("Optional array of GA4 OrderBy JSON objects (dimension/metric/pivot sorting and desc)."), common.WithObjectItems()),
		common.WithNumber("limit", common.Description("Maximum rows to return (1-10000). Default 100.")),
		common.WithNumber("offset", common.Description("Zero-based row offset for pagination (>= 0). Default 0.")),
		common.WithBoolean("return_property_quota", common.Description("Include GA4 property quota status in the response. Default false.")),
	), common.Guard(HandleAnalyticsRunReport))
}
