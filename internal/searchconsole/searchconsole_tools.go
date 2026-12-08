package searchconsole

import "github.com/aliwatters/gsuite-mcp/internal/common"

var (
	HandleSearchConsoleListSites      = common.WrapHandler[SearchConsoleService](TestableSearchConsoleListSites)
	HandleSearchConsoleListSitemaps   = common.WrapHandler[SearchConsoleService](TestableSearchConsoleListSitemaps)
	HandleSearchConsoleSubmitSitemap  = common.WrapHandler[SearchConsoleService](TestableSearchConsoleSubmitSitemap)
	HandleSearchConsoleQueryAnalytics = common.WrapHandler[SearchConsoleService](TestableSearchConsoleQueryAnalytics)
	HandleSearchConsoleInspectURL     = common.WrapHandler[SearchConsoleService](TestableSearchConsoleInspectURL)
)
