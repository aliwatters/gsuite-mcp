// Package searchconsole implements Google Search Console MCP tools.
package searchconsole

import (
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// RegisterTools registers Search Console tools with the MCP server.
// These tools are part of the default set and use the webmasters scope.
func RegisterTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("searchconsole_list_sites",
		mcp.WithDescription("List verified Google Search Console sites (properties) for the account, including each site URL and permission level."),
		common.WithAccountParam(),
	), HandleSearchConsoleListSites)

	s.AddTool(mcp.NewTool("searchconsole_list_sitemaps",
		mcp.WithDescription("List sitemaps submitted for a Search Console site. site_url is an http(s) property URL or a sc-domain:example.com property. sitemap_index limits the list to children of that sitemap index."),
		mcp.WithString("site_url", mcp.Required(), mcp.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		mcp.WithString("sitemap_index", mcp.Description("Optional sitemap-index URL or path. When set, only sitemaps under that index are returned")),
		common.WithAccountParam(),
	), HandleSearchConsoleListSitemaps)

	s.AddTool(mcp.NewTool("searchconsole_submit_sitemap",
		mcp.WithDescription("Submit a sitemap to Google Search Console for a verified site. Requires the webmasters scope (write). feedpath is an absolute http(s) URL or a path starting with /."),
		mcp.WithString("site_url", mcp.Required(), mcp.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		mcp.WithString("feedpath", mcp.Required(), mcp.Description("Sitemap URL (https://example.com/sitemap.xml) or path (/sitemap.xml)")),
		common.WithAccountParam(),
	), HandleSearchConsoleSubmitSitemap)

	s.AddTool(mcp.NewTool("searchconsole_query_analytics",
		mcp.WithDescription("Query Search Console search analytics for a site. Dates are YYYY-MM-DD and start_date must be on or before end_date. Returns rows with keys, clicks, impressions, ctr, and position, plus response_aggregation_type."),
		mcp.WithString("site_url", mcp.Required(), mcp.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		mcp.WithString("start_date", mcp.Required(), mcp.Description("Range start, inclusive, YYYY-MM-DD")),
		mcp.WithString("end_date", mcp.Required(), mcp.Description("Range end, inclusive, YYYY-MM-DD")),
		mcp.WithArray("dimensions", mcp.Description("Group rows by one or more of: query, page, country, device, date, searchAppearance"), mcp.WithStringItems()),
		mcp.WithString("type", mcp.Description("Search type: web, image, video, news, discover, or googleNews. Default is web")),
		mcp.WithNumber("row_limit", mcp.Description("Maximum rows to return, from 1 to 25000. Default is 100")),
		mcp.WithNumber("start_row", mcp.Description("Zero-based index of the first row. Default is 0")),
		mcp.WithString("data_state", mcp.Description("Freshness: all (include partial data) or final (complete data only)")),
		mcp.WithArray("dimension_filter_groups", mcp.Description("Optional filter groups. Each group is {group_type:\"and\", filters:[{dimension, operator, expression}]}. dimension is query, page, country, device, or searchAppearance. operator is equals, not_equals, contains, not_contains, including_regex, or excluding_regex")),
		mcp.WithString("query_filter", mcp.Description("Keep rows whose query contains this text")),
		mcp.WithString("page_filter", mcp.Description("Keep rows whose page URL contains this text")),
		mcp.WithString("country_filter", mcp.Description("Keep rows for this 3-letter country code (for example usa)")),
		mcp.WithString("device_filter", mcp.Description("Keep rows for this device: desktop, mobile, or tablet")),
		common.WithAccountParam(),
	), HandleSearchConsoleQueryAnalytics)

	s.AddTool(mcp.NewTool("searchconsole_inspect_url",
		mcp.WithDescription("Inspect a URL in Google Search Console. Returns the inspection link and index status (verdict, coverage, robots.txt, indexing, crawl, canonicals, sitemaps, referring URLs). Includes mobile usability and rich results when Google returns them."),
		mcp.WithString("site_url", mcp.Required(), mcp.Description("Search Console property: https://example.com/ or sc-domain:example.com")),
		mcp.WithString("inspection_url", mcp.Required(), mcp.Description("Absolute http(s) URL to inspect. Must belong to site_url")),
		mcp.WithString("language_code", mcp.Description("Optional BCP-47 language code for translated issue messages, for example en-US")),
		common.WithAccountParam(),
	), HandleSearchConsoleInspectURL)
}
