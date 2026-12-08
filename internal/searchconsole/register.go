// Package searchconsole implements Google Search Console MCP tools.
package searchconsole

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers Search Console tools with the MCP server.
// These tools are part of the default set and use the webmasters scope.
func RegisterTools(s *mcp.Server) {
	s.AddTool(common.NewTool("searchconsole_list_sites",
		common.WithDescription("List verified Google Search Console sites (properties) for the account, including each site URL and permission level."),
		common.WithAccountParam(),
	), common.Guard(HandleSearchConsoleListSites))

	s.AddTool(common.NewTool("searchconsole_list_sitemaps",
		common.WithDescription("List sitemaps submitted for a Search Console site. site_url is an http(s) property URL or a sc-domain:example.com property. sitemap_index limits the list to children of that sitemap index."),
		common.WithString("site_url", common.Required(), common.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		common.WithString("sitemap_index", common.Description("Optional sitemap-index URL or path. When set, only sitemaps under that index are returned")),
		common.WithAccountParam(),
	), common.Guard(HandleSearchConsoleListSitemaps))

	s.AddTool(common.NewTool("searchconsole_submit_sitemap",
		common.WithDescription("Submit a sitemap to Google Search Console for a verified site. Requires the webmasters scope (write). feedpath is an absolute http(s) URL or a path starting with /."),
		common.WithString("site_url", common.Required(), common.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		common.WithString("feedpath", common.Required(), common.Description("Sitemap URL (https://example.com/sitemap.xml) or path (/sitemap.xml)")),
		common.WithAccountParam(),
	), common.Guard(HandleSearchConsoleSubmitSitemap))

	s.AddTool(common.NewTool("searchconsole_query_analytics",
		common.WithDescription("Query Search Console search analytics for a site. Dates are YYYY-MM-DD and start_date must be on or before end_date. Returns rows with keys, clicks, impressions, ctr, and position, plus response_aggregation_type."),
		common.WithString("site_url", common.Required(), common.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		common.WithString("start_date", common.Required(), common.Description("Range start, inclusive, YYYY-MM-DD")),
		common.WithString("end_date", common.Required(), common.Description("Range end, inclusive, YYYY-MM-DD")),
		common.WithArray("dimensions", common.Description("Group rows by one or more of: query, page, country, device, date, searchAppearance"), common.WithStringItems()),
		common.WithString("type", common.Description("Search type: web, image, video, news, discover, or googleNews. Default is web")),
		common.WithNumber("row_limit", common.Description("Maximum rows to return, from 1 to 25000. Default is 100")),
		common.WithNumber("start_row", common.Description("Zero-based index of the first row. Default is 0")),
		common.WithString("data_state", common.Description("Freshness: all (include partial data) or final (complete data only)")),
		common.WithArray("dimension_filter_groups", common.Description("Optional filter groups. Each group is {group_type:\"and\", filters:[{dimension, operator, expression}]}. dimension is query, page, country, device, or searchAppearance. operator is equals, not_equals, contains, not_contains, including_regex, or excluding_regex")),
		common.WithString("query_filter", common.Description("Keep rows whose query contains this text")),
		common.WithString("page_filter", common.Description("Keep rows whose page URL contains this text")),
		common.WithString("country_filter", common.Description("Keep rows for this 3-letter country code (for example usa)")),
		common.WithString("device_filter", common.Description("Keep rows for this device: desktop, mobile, or tablet")),
		common.WithAccountParam(),
	), common.Guard(HandleSearchConsoleQueryAnalytics))

	s.AddTool(common.NewTool("searchconsole_inspect_url",
		common.WithDescription("Inspect a URL in Google Search Console. Returns the inspection link and index status (verdict, coverage, robots.txt, indexing, crawl, canonicals, sitemaps, referring URLs). Includes mobile usability and rich results when Google returns them."),
		common.WithString("site_url", common.Required(), common.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		common.WithString("inspection_url", common.Required(), common.Description("Absolute http(s) URL to inspect. Must belong to site_url")),
		common.WithString("language_code", common.Description("Optional BCP-47 language code for translated issue messages, for example en-US")),
		common.WithAccountParam(),
	), common.Guard(HandleSearchConsoleInspectURL))
}
