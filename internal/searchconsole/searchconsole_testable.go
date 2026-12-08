package searchconsole

import (
	"context"
	"fmt"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	scapi "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableSearchConsoleListSites lists verified Search Console properties.
func TestableSearchConsoleListSites(ctx context.Context, request *mcp.CallToolRequest, deps *SearchConsoleHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveSearchConsoleServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	resp, err := srv.ListSites(ctx)
	if err != nil {
		return toolAPIError("list sites", requestAccount(request), err), nil
	}
	if resp == nil {
		return nilAPIResponse("list sites"), nil
	}
	sites := formatSites(resp.SiteEntry)
	return common.MarshalToolResult(map[string]any{
		"sites": sites,
		"count": len(sites),
	})
}

// TestableSearchConsoleListSitemaps lists sitemaps for one property.
func TestableSearchConsoleListSitemaps(ctx context.Context, request *mcp.CallToolRequest, deps *SearchConsoleHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveSearchConsoleServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	args := common.Args(request)
	siteRaw, errResult := common.RequireStringArg(args, "site_url")
	if errResult != nil {
		return errResult, nil
	}
	siteURL, errResult := validateSiteURL(siteRaw)
	if errResult != nil {
		return errResult, nil
	}
	sitemapIndex, errResult := optionalString(args, "sitemap_index")
	if errResult != nil {
		return errResult, nil
	}
	sitemapIndex, errResult = validateOptionalLocation(sitemapIndex, "sitemap_index")
	if errResult != nil {
		return errResult, nil
	}

	resp, err := srv.ListSitemaps(ctx, siteURL, sitemapIndex)
	if err != nil {
		return toolAPIError("list sitemaps", requestAccount(request), err), nil
	}
	if resp == nil {
		return nilAPIResponse("list sitemaps"), nil
	}
	sitemaps := formatSitemaps(resp.Sitemap)
	return common.MarshalToolResult(map[string]any{
		"site_url": siteURL,
		"sitemaps": sitemaps,
		"count":    len(sitemaps),
	})
}

// TestableSearchConsoleSubmitSitemap submits one sitemap URL.
func TestableSearchConsoleSubmitSitemap(ctx context.Context, request *mcp.CallToolRequest, deps *SearchConsoleHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveSearchConsoleServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	args := common.Args(request)
	siteRaw, errResult := common.RequireStringArg(args, "site_url")
	if errResult != nil {
		return errResult, nil
	}
	siteURL, errResult := validateSiteURL(siteRaw)
	if errResult != nil {
		return errResult, nil
	}
	feedRaw, errResult := common.RequireStringArg(args, "feedpath")
	if errResult != nil {
		return errResult, nil
	}
	feedpath, errResult := validateFeedpath(feedRaw)
	if errResult != nil {
		return errResult, nil
	}

	if err := srv.SubmitSitemap(ctx, siteURL, feedpath); err != nil {
		return toolAPIError("submit sitemap", requestAccount(request), err), nil
	}
	return common.MarshalToolResult(map[string]any{
		"submitted": true,
		"site_url":  siteURL,
		"feedpath":  feedpath,
	})
}

// TestableSearchConsoleQueryAnalytics queries clicks, impressions, CTR, and position.
func TestableSearchConsoleQueryAnalytics(ctx context.Context, request *mcp.CallToolRequest, deps *SearchConsoleHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveSearchConsoleServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	siteURL, query, errResult := buildAnalyticsRequest(common.Args(request))
	if errResult != nil {
		return errResult, nil
	}
	resp, err := srv.QueryAnalytics(ctx, siteURL, query)
	if err != nil {
		return toolAPIError("query analytics", requestAccount(request), err), nil
	}
	if resp == nil {
		return nilAPIResponse("query analytics"), nil
	}
	rows := formatAnalyticsRows(resp.Rows)
	return common.MarshalToolResult(map[string]any{
		"site_url":                  siteURL,
		"rows":                      rows,
		"count":                     len(rows),
		"response_aggregation_type": resp.ResponseAggregationType,
	})
}

// TestableSearchConsoleInspectURL inspects one URL under a Search Console property.
func TestableSearchConsoleInspectURL(ctx context.Context, request *mcp.CallToolRequest, deps *SearchConsoleHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveSearchConsoleServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	args := common.Args(request)
	siteRaw, errResult := common.RequireStringArg(args, "site_url")
	if errResult != nil {
		return errResult, nil
	}
	siteURL, errResult := validateSiteURL(siteRaw)
	if errResult != nil {
		return errResult, nil
	}
	inspectionRaw, errResult := common.RequireStringArg(args, "inspection_url")
	if errResult != nil {
		return errResult, nil
	}
	inspectionURL, errResult := validateHTTPURL(inspectionRaw, "inspection_url")
	if errResult != nil {
		return errResult, nil
	}
	language, errResult := optionalString(args, "language_code")
	if errResult != nil {
		return errResult, nil
	}
	language, errResult = validateLanguageCode(language)
	if errResult != nil {
		return errResult, nil
	}

	req := &scapi.InspectUrlIndexRequest{
		SiteUrl:       siteURL,
		InspectionUrl: inspectionURL,
		LanguageCode:  language,
	}
	resp, err := srv.InspectURL(ctx, req)
	if err != nil {
		return toolAPIError("inspect url", requestAccount(request), err), nil
	}
	if resp == nil {
		return nilAPIResponse("inspect url"), nil
	}
	return common.MarshalToolResult(formatInspection(resp))
}

func requestAccount(request *mcp.CallToolRequest) string {
	return common.ParseStringArg(common.Args(request), "account", "")
}

func toolAPIError(op, account string, err error) *mcp.CallToolResult {
	if msg, ok := auth.InsufficientScopeMessage(account, scapi.WebmastersScope, err); ok {
		log.Printf("searchconsole: %s: %s", op, msg)
		return common.NewToolResultError(msg)
	}
	log.Printf("searchconsole: %s failed: %v", op, err)
	return common.NewToolResultError(fmt.Sprintf("Search Console API error: %v", err))
}

func nilAPIResponse(op string) *mcp.CallToolResult {
	log.Printf("searchconsole: %s returned a nil response", op)
	return common.NewToolResultError("Search Console API returned an empty response")
}
