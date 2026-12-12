package analytics

import "github.com/aliwatters/gsuite-mcp/internal/common"

// Production tool handlers registered with MCP.
var (
	HandleAnalyticsListProperties    = common.WrapHandler[AnalyticsService](TestableAnalyticsListProperties)
	HandleAnalyticsRunRealtimeReport = common.WrapHandler[AnalyticsService](TestableAnalyticsRunRealtimeReport)
	HandleAnalyticsRunReport         = common.WrapHandler[AnalyticsService](TestableAnalyticsRunReport)
)
