package searchconsole

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/googleapi"
	scapi "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestListSites(t *testing.T) {
	t.Run("returns site url and permission level", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.Sites = &scapi.SitesListResponse{
			SiteEntry: []*scapi.WmxSite{
				{SiteUrl: "https://example.com/", PermissionLevel: "SITE_OWNER"},
				{SiteUrl: "sc-domain:example.com", PermissionLevel: "SITE_FULL_USER"},
				nil,
			},
		}
		var buf bytes.Buffer
		log.SetOutput(&buf)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })

		result := callTool(t, TestableSearchConsoleListSites, fixtures, map[string]any{})
		if result["count"] != float64(2) {
			t.Fatalf("count = %v", result["count"])
		}
		sites := result["sites"].([]any)
		first := sites[0].(map[string]any)
		if first["site_url"] != "https://example.com/" || first["permission_level"] != "SITE_OWNER" {
			t.Fatalf("first site = %#v", first)
		}
		if !strings.Contains(buf.String(), "skipped a nil site entry") {
			t.Fatalf("nil site entry was not logged: %q", buf.String())
		}
	})

	t.Run("empty list", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		result := callTool(t, TestableSearchConsoleListSites, fixtures, map[string]any{})
		if result["count"] != float64(0) {
			t.Fatalf("count = %v", result["count"])
		}
		if _, ok := result["sites"].([]any); !ok {
			t.Fatalf("sites = %#v", result["sites"])
		}
	})

	t.Run("nil response", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.NilSites = true
		assertToolError(t, TestableSearchConsoleListSites, fixtures, map[string]any{}, "empty response")
	})

	t.Run("api error is logged", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.ListSitesErr = errors.New("backend unavailable")
		var buf bytes.Buffer
		log.SetOutput(&buf)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })
		assertToolError(t, TestableSearchConsoleListSites, fixtures, map[string]any{}, "Search Console API error: backend unavailable")
		if !strings.Contains(buf.String(), "searchconsole: list sites failed: backend unavailable") {
			t.Fatalf("log = %q", buf.String())
		}
	})

	t.Run("missing webmasters scope", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.ListSitesErr = fmt.Errorf("listing Search Console sites: %w", insufficientScopeErr())
		text := assertToolError(t, TestableSearchConsoleListSites, fixtures, map[string]any{"account": "owner@example.com"}, scapi.WebmastersScope)
		if !strings.Contains(text, "gsuite-mcp auth owner@example.com") {
			t.Fatalf("error = %q", text)
		}
		if strings.Contains(text, "Search Console API error") {
			t.Fatalf("scope error leaked as a raw API error: %q", text)
		}
	})
}

func TestListSitemaps(t *testing.T) {
	t.Run("returns sitemap fields", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.Sitemaps = &scapi.SitemapsListResponse{
			Sitemap: []*scapi.WmxSitemap{{
				Path:            "https://example.com/sitemap.xml",
				LastSubmitted:   "2024-01-02T03:04:05Z",
				IsPending:       true,
				IsSitemapsIndex: false,
				Type:            "SITEMAP",
				LastDownloaded:  "2024-01-03T00:00:00Z",
				Warnings:        2,
				Errors:          1,
				Contents: []*scapi.WmxSitemapContent{
					{Type: "WEB", Submitted: 10},
					nil,
				},
			}},
		}
		result := callTool(t, TestableSearchConsoleListSitemaps, fixtures, map[string]any{
			"site_url":      "https://example.com/",
			"sitemap_index": "https://example.com/sitemap-index.xml",
		})
		if result["count"] != float64(1) {
			t.Fatalf("count = %v", result["count"])
		}
		entry := result["sitemaps"].([]any)[0].(map[string]any)
		if entry["path"] != "https://example.com/sitemap.xml" || entry["is_pending"] != true || entry["is_sitemaps_index"] != false {
			t.Fatalf("sitemap = %#v", entry)
		}
		if entry["last_submitted"] != "2024-01-02T03:04:05Z" || entry["last_downloaded"] != "2024-01-03T00:00:00Z" {
			t.Fatalf("dates = %#v", entry)
		}
		if entry["warnings"] != float64(2) || entry["errors"] != float64(1) || entry["type"] != "SITEMAP" {
			t.Fatalf("counts = %#v", entry)
		}
		contents := entry["contents"].([]any)
		if len(contents) != 1 || contents[0].(map[string]any)["submitted"] != float64(10) {
			t.Fatalf("contents = %#v", contents)
		}
		if len(fixtures.MockService.ListSitemapsCalls) != 1 || fixtures.MockService.ListSitemapsCalls[0].SitemapIndex != "https://example.com/sitemap-index.xml" {
			t.Fatalf("calls = %#v", fixtures.MockService.ListSitemapsCalls)
		}
	})

	t.Run("empty list", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		result := callTool(t, TestableSearchConsoleListSitemaps, fixtures, map[string]any{
			"site_url": "sc-domain:example.com",
		})
		if result["count"] != float64(0) {
			t.Fatalf("count = %v", result["count"])
		}
		if _, ok := result["sitemaps"].([]any); !ok {
			t.Fatalf("sitemaps = %#v", result["sitemaps"])
		}
	})

	t.Run("missing site_url", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		assertToolError(t, TestableSearchConsoleListSitemaps, fixtures, map[string]any{}, "site_url parameter is required")
		if len(fixtures.MockService.ListSitemapsCalls) != 0 {
			t.Fatal("API was called without site_url")
		}
	})

	t.Run("invalid site_url", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		assertToolError(t, TestableSearchConsoleListSitemaps, fixtures, map[string]any{"site_url": "example.com"}, "site_url must be an absolute http(s) URL")
	})

	t.Run("invalid sitemap index", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		assertToolError(t, TestableSearchConsoleListSitemaps, fixtures, map[string]any{
			"site_url":      "https://example.com/",
			"sitemap_index": "not a url",
		}, "sitemap_index must be an absolute http(s) URL")
		if len(fixtures.MockService.ListSitemapsCalls) != 0 {
			t.Fatal("API was called with an invalid sitemap index")
		}
	})

	t.Run("api error", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.ListSitemapsErr = errors.New("permission denied")
		assertToolError(t, TestableSearchConsoleListSitemaps, fixtures, map[string]any{"site_url": "https://example.com/"}, "Search Console API error: permission denied")
	})
}

func TestSubmitSitemap(t *testing.T) {
	t.Run("confirms submission", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		result := callTool(t, TestableSearchConsoleSubmitSitemap, fixtures, map[string]any{
			"site_url": "sc-domain:example.com",
			"feedpath": "https://example.com/sitemap.xml",
		})
		if result["submitted"] != true || result["site_url"] != "sc-domain:example.com" || result["feedpath"] != "https://example.com/sitemap.xml" {
			t.Fatalf("result = %#v", result)
		}
		if len(fixtures.MockService.SubmitCalls) != 1 {
			t.Fatalf("calls = %#v", fixtures.MockService.SubmitCalls)
		}
	})

	t.Run("accepts a path", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		result := callTool(t, TestableSearchConsoleSubmitSitemap, fixtures, map[string]any{
			"site_url": "https://example.com/",
			"feedpath": "/sitemap.xml",
		})
		if result["feedpath"] != "/sitemap.xml" {
			t.Fatalf("feedpath = %#v", result["feedpath"])
		}
	})

	t.Run("rejects empty and invalid feedpath", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		assertToolError(t, TestableSearchConsoleSubmitSitemap, fixtures, map[string]any{"site_url": "https://example.com/"}, "feedpath parameter is required")
		assertToolError(t, TestableSearchConsoleSubmitSitemap, fixtures, map[string]any{
			"site_url": "https://example.com/",
			"feedpath": "javascript:alert(1)",
		}, "feedpath must be an absolute http(s) URL or a path starting with /")
		assertToolError(t, TestableSearchConsoleSubmitSitemap, fixtures, map[string]any{
			"site_url": "sc-domain:",
			"feedpath": "/sitemap.xml",
		}, "sc-domain:example.com")
		if len(fixtures.MockService.SubmitCalls) != 0 {
			t.Fatal("invalid submit reached the API")
		}
	})

	t.Run("api error", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.SubmitErr = errors.New("quota exceeded")
		assertToolError(t, TestableSearchConsoleSubmitSitemap, fixtures, map[string]any{
			"site_url": "https://example.com/",
			"feedpath": "https://example.com/sitemap.xml",
		}, "Search Console API error: quota exceeded")
	})
}

func TestQueryAnalytics(t *testing.T) {
	t.Run("returns rows and aggregation type", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.Analytics = &scapi.SearchAnalyticsQueryResponse{
			ResponseAggregationType: "BY_PROPERTY",
			Rows: []*scapi.ApiDataRow{
				{Keys: []string{"buy shoes"}, Clicks: 10, Impressions: 100, Ctr: 0.5, Position: 3.5},
				nil,
			},
		}
		result := callTool(t, TestableSearchConsoleQueryAnalytics, fixtures, map[string]any{
			"site_url":       "https://example.com/",
			"start_date":     "2024-01-01",
			"end_date":       "2024-01-31",
			"dimensions":     []any{"query", "page"},
			"type":           "googleNews",
			"row_limit":      float64(25),
			"start_row":      float64(5),
			"data_state":     "final",
			"query_filter":   "buy",
			"page_filter":    "https://example.com/shop",
			"country_filter": "usa",
			"device_filter":  "mobile",
		})
		if result["count"] != float64(1) || result["response_aggregation_type"] != "BY_PROPERTY" {
			t.Fatalf("result = %#v", result)
		}
		row := result["rows"].([]any)[0].(map[string]any)
		if row["clicks"] != float64(10) || row["impressions"] != float64(100) || row["ctr"] != 0.5 || row["position"] != 3.5 {
			t.Fatalf("row = %#v", row)
		}
		keys := row["keys"].([]any)
		if len(keys) != 1 || keys[0] != "buy shoes" {
			t.Fatalf("keys = %#v", keys)
		}
		if len(fixtures.MockService.QueryCalls) != 1 {
			t.Fatal("expected one query")
		}
		req := fixtures.MockService.QueryCalls[0].Request
		if req.StartDate != "2024-01-01" || req.EndDate != "2024-01-31" || req.RowLimit != 25 || req.StartRow != 5 {
			t.Fatalf("request = %#v", req)
		}
		if req.Type != "GOOGLE_NEWS" || req.SearchType != "GOOGLE_NEWS" || req.DataState != "FINAL" {
			t.Fatalf("type/state = %#v / %#v / %#v", req.Type, req.SearchType, req.DataState)
		}
		if len(req.Dimensions) != 2 || req.Dimensions[0] != "QUERY" || req.Dimensions[1] != "PAGE" {
			t.Fatalf("dimensions = %#v", req.Dimensions)
		}
		if len(req.DimensionFilterGroups) != 1 || len(req.DimensionFilterGroups[0].Filters) != 4 {
			t.Fatalf("filters = %#v", req.DimensionFilterGroups)
		}
		filters := req.DimensionFilterGroups[0].Filters
		if filters[0].Dimension != "QUERY" || filters[0].Operator != "CONTAINS" || filters[0].Expression != "buy" {
			t.Fatalf("query filter = %#v", filters[0])
		}
		if filters[2].Dimension != "COUNTRY" || filters[2].Expression != "USA" || filters[3].Expression != "MOBILE" {
			t.Fatalf("clean filters = %#v", filters)
		}
	})

	t.Run("empty rows use the default row limit", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		result := callTool(t, TestableSearchConsoleQueryAnalytics, fixtures, map[string]any{
			"site_url":   "https://example.com/",
			"start_date": "2024-02-02",
			"end_date":   "2024-02-02",
		})
		if result["count"] != float64(0) || result["response_aggregation_type"] != "" {
			t.Fatalf("result = %#v", result)
		}
		if _, ok := result["rows"].([]any); !ok {
			t.Fatalf("rows = %#v", result["rows"])
		}
		req := fixtures.MockService.QueryCalls[0].Request
		if req.RowLimit != defaultRowLimit || req.StartRow != 0 || req.Type != "" || len(req.DimensionFilterGroups) != 0 {
			t.Fatalf("request = %#v", req)
		}
	})

	t.Run("structured filters and json string", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		callTool(t, TestableSearchConsoleQueryAnalytics, fixtures, map[string]any{
			"site_url":   "https://example.com/",
			"start_date": "2024-01-01",
			"end_date":   "2024-01-02",
			"dimension_filter_groups": []any{
				map[string]any{
					"group_type": "and",
					"filters": []any{
						map[string]any{"dimension": "query", "operator": "including_regex", "expression": "buy.*"},
					},
				},
			},
			"query_filter": "sale",
		})
		req := fixtures.MockService.QueryCalls[0].Request
		if len(req.DimensionFilterGroups) != 2 {
			t.Fatalf("groups = %#v", req.DimensionFilterGroups)
		}
		first := req.DimensionFilterGroups[0].Filters[0]
		if first.Operator != "INCLUDING_REGEX" || first.Dimension != "QUERY" || first.Expression != "buy.*" {
			t.Fatalf("structured filter = %#v", first)
		}
		if req.DimensionFilterGroups[1].Filters[0].Expression != "sale" {
			t.Fatalf("clean filter was dropped: %#v", req.DimensionFilterGroups[1])
		}

		fixtures = NewSearchConsoleTestFixtures()
		callTool(t, TestableSearchConsoleQueryAnalytics, fixtures, map[string]any{
			"site_url":                "https://example.com/",
			"start_date":              "2024-01-01",
			"end_date":                "2024-01-02",
			"dimension_filter_groups": `[{"filters":[{"dimension":"page","operator":"equals","expression":"https://example.com/"}]}]`,
		})
		parsed := fixtures.MockService.QueryCalls[0].Request.DimensionFilterGroups
		if len(parsed) != 1 || parsed[0].Filters[0].Operator != "EQUALS" {
			t.Fatalf("json filters = %#v", parsed)
		}
	})

	t.Run("validation does not call the api", func(t *testing.T) {
		cases := []struct {
			name string
			args map[string]any
			want string
		}{
			{name: "missing start", args: map[string]any{"site_url": "https://example.com/", "end_date": "2024-01-02"}, want: "start_date parameter is required"},
			{name: "missing end", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01"}, want: "end_date parameter is required"},
			{name: "bad date", args: map[string]any{"site_url": "https://example.com/", "start_date": "01/01/2024", "end_date": "2024-01-02"}, want: "start_date must be YYYY-MM-DD"},
			{name: "impossible date", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-02-31", "end_date": "2024-03-01"}, want: "start_date must be YYYY-MM-DD"},
			{name: "start after end", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-02-02", "end_date": "2024-02-01"}, want: "start_date must be on or before end_date"},
			{name: "bad dimension", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "dimensions": []any{"hour"}}, want: `dimensions: unsupported value "hour"`},
			{name: "dimension type", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "dimensions": "query"}, want: "dimensions: expected an array of strings"},
			{name: "bad type", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "type": "WEB"}, want: `type: unsupported value "WEB"`},
			{name: "bad data state", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "data_state": "hourly"}, want: `data_state: unsupported value "hourly"`},
			{name: "row limit low", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "row_limit": float64(0)}, want: "row_limit: must be between 1 and 25000"},
			{name: "row limit high", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "row_limit": float64(25001)}, want: "row_limit: must be between 1 and 25000"},
			{name: "row limit fraction", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "row_limit": 1.5}, want: "row_limit: expected an integer"},
			{name: "start row negative", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "start_row": float64(-1)}, want: "start_row: must be between 0 and"},
			{name: "bad country", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "country_filter": "us"}, want: "country_filter must be a 3-letter"},
			{name: "bad device", args: map[string]any{"site_url": "https://example.com/", "start_date": "2024-01-01", "end_date": "2024-01-02", "device_filter": "phone"}, want: `device_filter: unsupported value "phone"`},
			{name: "bad operator", args: analyticsArgs(map[string]any{"dimension_filter_groups": []any{map[string]any{"filters": []any{map[string]any{"dimension": "query", "operator": "matches", "expression": "buy"}}}}}), want: `operator: unsupported value "matches"`},
			{name: "bad filter json", args: analyticsArgs(map[string]any{"dimension_filter_groups": "{not-json"}), want: "dimension_filter_groups: expected an array"},
			{name: "date dimension is not a filter", args: analyticsArgs(map[string]any{"dimension_filter_groups": []any{map[string]any{"filters": []any{map[string]any{"dimension": "date", "operator": "equals", "expression": "2024-01-01"}}}}}), want: `dimension: unsupported value "date"`},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				fixtures := NewSearchConsoleTestFixtures()
				text := assertToolError(t, TestableSearchConsoleQueryAnalytics, fixtures, tt.args, tt.want)
				if strings.Contains(text, "googleapi") || strings.Contains(text, "invalid character") {
					t.Fatalf("unstructured error leaked: %q", text)
				}
				if len(fixtures.MockService.QueryCalls) != 0 {
					t.Fatal("invalid query reached the API")
				}
			})
		}
	})

	t.Run("bounds that are accepted", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		callTool(t, TestableSearchConsoleQueryAnalytics, fixtures, map[string]any{
			"site_url":   "https://example.com/",
			"start_date": "2024-01-01",
			"end_date":   "2024-01-02",
			"row_limit":  float64(maxRowLimit),
			"start_row":  float64(0),
			"type":       "web",
			"data_state": "all",
		})
		req := fixtures.MockService.QueryCalls[0].Request
		if req.RowLimit != maxRowLimit || req.DataState != "ALL" || req.Type != "WEB" {
			t.Fatalf("request = %#v", req)
		}
	})

	t.Run("nil response and api error", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.NilAnalytics = true
		assertToolError(t, TestableSearchConsoleQueryAnalytics, fixtures, analyticsArgs(nil), "empty response")

		fixtures = NewSearchConsoleTestFixtures()
		fixtures.MockService.QueryErr = errors.New("analytics down")
		assertToolError(t, TestableSearchConsoleQueryAnalytics, fixtures, analyticsArgs(nil), "Search Console API error: analytics down")
	})
}

func TestInspectURL(t *testing.T) {
	t.Run("returns index status and optional sections", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.Inspection = &scapi.InspectUrlIndexResponse{
			InspectionResult: &scapi.UrlInspectionResult{
				InspectionResultLink: "https://search.google.com/search-console/inspect",
				IndexStatusResult: &scapi.IndexStatusInspectionResult{
					Verdict:         "PASS",
					CoverageState:   "Submitted and indexed",
					RobotsTxtState:  "ALLOWED",
					IndexingState:   "INDEXING_ALLOWED",
					LastCrawlTime:   "2024-03-01T00:00:00Z",
					PageFetchState:  "SUCCESSFUL",
					GoogleCanonical: "https://example.com/page",
					UserCanonical:   "https://example.com/page",
					Sitemap:         []string{"https://example.com/sitemap.xml"},
					ReferringUrls:   []string{"https://example.com/"},
					CrawledAs:       "MOBILE",
				},
				MobileUsabilityResult: &scapi.MobileUsabilityInspectionResult{
					Verdict: "PASS",
					Issues:  []*scapi.MobileUsabilityIssue{{IssueType: "TAP_TARGETS_TOO_CLOSE", Severity: "WARNING", Message: "too close"}},
				},
				RichResultsResult: &scapi.RichResultsInspectionResult{
					Verdict: "FAIL",
					DetectedItems: []*scapi.DetectedItems{{
						RichResultType: "Product",
						Items: []*scapi.Item{{
							Name:   "Shoe",
							Issues: []*scapi.RichResultsIssue{{IssueMessage: "missing price", Severity: "ERROR"}},
						}},
					}},
				},
			},
		}
		result := callTool(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{
			"site_url":       "https://example.com/",
			"inspection_url": "https://example.com/page",
			"language_code":  "en-US",
		})
		if result["inspection_result_link"] != "https://search.google.com/search-console/inspect" {
			t.Fatalf("link = %#v", result["inspection_result_link"])
		}
		index := result["index_status_result"].(map[string]any)
		if index["verdict"] != "PASS" || index["coverage_state"] != "Submitted and indexed" || index["robots_txt_state"] != "ALLOWED" {
			t.Fatalf("index = %#v", index)
		}
		if index["indexing_state"] != "INDEXING_ALLOWED" || index["page_fetch_state"] != "SUCCESSFUL" || index["crawled_as"] != "MOBILE" {
			t.Fatalf("index crawl = %#v", index)
		}
		if index["google_canonical"] != "https://example.com/page" || index["user_canonical"] != "https://example.com/page" || index["last_crawl_time"] != "2024-03-01T00:00:00Z" {
			t.Fatalf("index urls = %#v", index)
		}
		if index["sitemap"].([]any)[0] != "https://example.com/sitemap.xml" || index["referring_urls"].([]any)[0] != "https://example.com/" {
			t.Fatalf("index lists = %#v", index)
		}
		mobile := result["mobile_usability_result"].(map[string]any)
		if mobile["verdict"] != "PASS" || mobile["issues"].([]any)[0].(map[string]any)["issue_type"] != "TAP_TARGETS_TOO_CLOSE" {
			t.Fatalf("mobile = %#v", mobile)
		}
		rich := result["rich_results_result"].(map[string]any)
		if rich["verdict"] != "FAIL" {
			t.Fatalf("rich = %#v", rich)
		}
		req := fixtures.MockService.InspectCalls[0]
		if req.SiteUrl != "https://example.com/" || req.InspectionUrl != "https://example.com/page" || req.LanguageCode != "en-US" {
			t.Fatalf("request = %#v", req)
		}
	})

	t.Run("omits mobile and rich results when absent", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.Inspection = &scapi.InspectUrlIndexResponse{
			InspectionResult: &scapi.UrlInspectionResult{
				InspectionResultLink: "https://search.google.com/search-console/inspect",
				IndexStatusResult:    &scapi.IndexStatusInspectionResult{Verdict: "NEUTRAL"},
			},
		}
		result := callTool(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{
			"site_url":       "sc-domain:example.com",
			"inspection_url": "https://example.com/page",
		})
		if _, ok := result["mobile_usability_result"]; ok {
			t.Fatal("mobile usability was included without data")
		}
		if _, ok := result["rich_results_result"]; ok {
			t.Fatal("rich results were included without data")
		}
		if result["index_status_result"].(map[string]any)["verdict"] != "NEUTRAL" {
			t.Fatalf("index = %#v", result["index_status_result"])
		}
		refs := result["index_status_result"].(map[string]any)["referring_urls"]
		refsList, ok := refs.([]any)
		if !ok || len(refsList) != 0 {
			t.Fatalf("referring_urls = %#v", refs)
		}
	})

	t.Run("validation", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		assertToolError(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{"site_url": "https://example.com/"}, "inspection_url parameter is required")
		assertToolError(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{
			"site_url":       "https://example.com/",
			"inspection_url": "example.com/page",
		}, "inspection_url must be an absolute http(s) URL")
		assertToolError(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{
			"site_url":       "https://example.com/",
			"inspection_url": "https://example.com/page",
			"language_code":  "english",
		}, "language_code must be a BCP-47 tag")
		if len(fixtures.MockService.InspectCalls) != 0 {
			t.Fatal("invalid inspect reached the API")
		}
	})

	t.Run("empty inspection and api error", func(t *testing.T) {
		fixtures := NewSearchConsoleTestFixtures()
		fixtures.MockService.Inspection = &scapi.InspectUrlIndexResponse{}
		result := callTool(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{
			"site_url":       "https://example.com/",
			"inspection_url": "https://example.com/page",
		})
		if result["index_status_result"] != nil {
			t.Fatalf("index = %#v", result["index_status_result"])
		}

		fixtures = NewSearchConsoleTestFixtures()
		fixtures.MockService.NilInspection = true
		assertToolError(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{
			"site_url":       "https://example.com/",
			"inspection_url": "https://example.com/page",
		}, "empty response")

		fixtures = NewSearchConsoleTestFixtures()
		fixtures.MockService.InspectErr = errors.New("inspect failed")
		assertToolError(t, TestableSearchConsoleInspectURL, fixtures, map[string]any{
			"site_url":       "https://example.com/",
			"inspection_url": "https://example.com/page",
		}, "Search Console API error: inspect failed")
	})
}

func analyticsArgs(extra map[string]any) map[string]any {
	args := map[string]any{
		"site_url":   "https://example.com/",
		"start_date": "2024-01-01",
		"end_date":   "2024-01-02",
	}
	for key, value := range extra {
		args[key] = value
	}
	return args
}

func insufficientScopeErr() error {
	return &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Request had insufficient authentication scopes.",
		Errors: []googleapi.ErrorItem{{
			Reason:  "ACCESS_TOKEN_SCOPE_INSUFFICIENT",
			Message: "Request had insufficient authentication scopes.",
		}},
	}
}

func callTool(t *testing.T, fn func(context.Context, *mcp.CallToolRequest, *SearchConsoleHandlerDeps) (*mcp.CallToolResult, error), fixtures *SearchConsoleTestFixtures, args map[string]any) map[string]any {
	t.Helper()
	result, err := fn(t.Context(), common.CreateMCPRequest(args), fixtures.Deps)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	text := getTextContent(result)
	if result.IsError {
		t.Fatalf("unexpected tool error: %s", text)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return decoded
}

func assertToolError(t *testing.T, fn func(context.Context, *mcp.CallToolRequest, *SearchConsoleHandlerDeps) (*mcp.CallToolResult, error), fixtures *SearchConsoleTestFixtures, args map[string]any, want string) string {
	t.Helper()
	result, err := fn(t.Context(), common.CreateMCPRequest(args), fixtures.Deps)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	text := getTextContent(result)
	if !result.IsError {
		t.Fatalf("expected error containing %q, got success %s", want, text)
	}
	if !strings.Contains(text, want) {
		t.Fatalf("error = %q, want substring %q", text, want)
	}
	return text
}
