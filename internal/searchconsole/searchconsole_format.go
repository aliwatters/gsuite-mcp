package searchconsole

import (
	"log"

	scapi "google.golang.org/api/searchconsole/v1"
)

func formatSites(entries []*scapi.WmxSite) []map[string]any {
	sites := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if entry == nil {
			log.Printf("searchconsole: list sites skipped a nil site entry")
			continue
		}
		sites = append(sites, map[string]any{
			"site_url":         entry.SiteUrl,
			"permission_level": entry.PermissionLevel,
		})
	}
	return sites
}

func formatSitemaps(entries []*scapi.WmxSitemap) []map[string]any {
	sitemaps := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if entry == nil {
			log.Printf("searchconsole: list sitemaps skipped a nil sitemap entry")
			continue
		}
		sitemaps = append(sitemaps, map[string]any{
			"path":              entry.Path,
			"last_submitted":    entry.LastSubmitted,
			"is_pending":        entry.IsPending,
			"is_sitemaps_index": entry.IsSitemapsIndex,
			"type":              entry.Type,
			"last_downloaded":   entry.LastDownloaded,
			"warnings":          entry.Warnings,
			"errors":            entry.Errors,
			"contents":          formatSitemapContents(entry.Contents),
		})
	}
	return sitemaps
}

func formatSitemapContents(contents []*scapi.WmxSitemapContent) []map[string]any {
	out := make([]map[string]any, 0, len(contents))
	for _, content := range contents {
		if content == nil {
			log.Printf("searchconsole: list sitemaps skipped a nil sitemap content entry")
			continue
		}
		out = append(out, map[string]any{
			"type":      content.Type,
			"submitted": content.Submitted,
		})
	}
	return out
}

func formatAnalyticsRows(rows []*scapi.ApiDataRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if row == nil {
			log.Printf("searchconsole: query analytics skipped a nil row")
			continue
		}
		out = append(out, map[string]any{
			"keys":        stringList(row.Keys),
			"clicks":      row.Clicks,
			"impressions": row.Impressions,
			"ctr":         row.Ctr,
			"position":    row.Position,
		})
	}
	return out
}

func formatInspection(resp *scapi.InspectUrlIndexResponse) map[string]any {
	result := map[string]any{
		"inspection_result_link": "",
		"index_status_result":    nil,
	}
	if resp == nil || resp.InspectionResult == nil {
		log.Printf("searchconsole: inspect url returned no inspection result")
		return result
	}
	inspection := resp.InspectionResult
	result["inspection_result_link"] = inspection.InspectionResultLink
	if inspection.IndexStatusResult != nil {
		result["index_status_result"] = formatIndexStatus(inspection.IndexStatusResult)
	}
	if inspection.MobileUsabilityResult != nil {
		result["mobile_usability_result"] = formatMobileUsability(inspection.MobileUsabilityResult)
	}
	if inspection.RichResultsResult != nil {
		result["rich_results_result"] = formatRichResults(inspection.RichResultsResult)
	}
	return result
}

func formatIndexStatus(status *scapi.IndexStatusInspectionResult) map[string]any {
	return map[string]any{
		"verdict":          status.Verdict,
		"coverage_state":   status.CoverageState,
		"robots_txt_state": status.RobotsTxtState,
		"indexing_state":   status.IndexingState,
		"last_crawl_time":  status.LastCrawlTime,
		"page_fetch_state": status.PageFetchState,
		"google_canonical": status.GoogleCanonical,
		"user_canonical":   status.UserCanonical,
		"sitemap":          stringList(status.Sitemap),
		"referring_urls":   stringList(status.ReferringUrls),
		"crawled_as":       status.CrawledAs,
	}
}

func formatMobileUsability(result *scapi.MobileUsabilityInspectionResult) map[string]any {
	issues := make([]map[string]any, 0, len(result.Issues))
	for _, issue := range result.Issues {
		if issue == nil {
			log.Printf("searchconsole: inspect url skipped a nil mobile usability issue")
			continue
		}
		issues = append(issues, map[string]any{
			"issue_type": issue.IssueType,
			"severity":   issue.Severity,
			"message":    issue.Message,
		})
	}
	return map[string]any{
		"verdict": result.Verdict,
		"issues":  issues,
	}
}

func formatRichResults(result *scapi.RichResultsInspectionResult) map[string]any {
	detected := make([]map[string]any, 0, len(result.DetectedItems))
	for _, item := range result.DetectedItems {
		if item == nil {
			log.Printf("searchconsole: inspect url skipped a nil rich result")
			continue
		}
		detected = append(detected, map[string]any{
			"rich_result_type": item.RichResultType,
			"items":            formatRichItems(item.Items),
		})
	}
	return map[string]any{
		"verdict":        result.Verdict,
		"detected_items": detected,
	}
}

func formatRichItems(items []*scapi.Item) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if item == nil {
			log.Printf("searchconsole: inspect url skipped a nil rich result instance")
			continue
		}
		issues := make([]map[string]any, 0, len(item.Issues))
		for _, issue := range item.Issues {
			if issue == nil {
				log.Printf("searchconsole: inspect url skipped a nil rich result issue")
				continue
			}
			issues = append(issues, map[string]any{
				"issue_message": issue.IssueMessage,
				"severity":      issue.Severity,
			})
		}
		out = append(out, map[string]any{
			"name":   item.Name,
			"issues": issues,
		})
	}
	return out
}

func stringList(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
