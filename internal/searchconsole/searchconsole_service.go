package searchconsole

import (
	"context"
	"fmt"

	scapi "google.golang.org/api/searchconsole/v1"
)

// SearchConsoleService is the Search Console API surface used by tool handlers.
// The mock in tests implements the same methods.
type SearchConsoleService interface {
	ListSites(ctx context.Context) (*scapi.SitesListResponse, error)
	ListSitemaps(ctx context.Context, siteURL, sitemapIndex string) (*scapi.SitemapsListResponse, error)
	SubmitSitemap(ctx context.Context, siteURL, feedpath string) error
	QueryAnalytics(ctx context.Context, siteURL string, req *scapi.SearchAnalyticsQueryRequest) (*scapi.SearchAnalyticsQueryResponse, error)
	InspectURL(ctx context.Context, req *scapi.InspectUrlIndexRequest) (*scapi.InspectUrlIndexResponse, error)
}

// RealSearchConsoleService calls the Search Console API.
type RealSearchConsoleService struct {
	service *scapi.Service
}

// NewRealSearchConsoleService wraps a Search Console API client.
func NewRealSearchConsoleService(service *scapi.Service) *RealSearchConsoleService {
	return &RealSearchConsoleService{service: service}
}

// ListSites returns the properties the user can access.
func (s *RealSearchConsoleService) ListSites(ctx context.Context) (*scapi.SitesListResponse, error) {
	resp, err := s.service.Sites.List().Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("listing Search Console sites: %w", err)
	}
	return resp, nil
}

// ListSitemaps returns sitemaps for siteURL. sitemapIndex limits the list to one index when set.
func (s *RealSearchConsoleService) ListSitemaps(ctx context.Context, siteURL, sitemapIndex string) (*scapi.SitemapsListResponse, error) {
	call := s.service.Sitemaps.List(siteURL).Context(ctx)
	if sitemapIndex != "" {
		call = call.SitemapIndex(sitemapIndex)
	}
	resp, err := call.Do()
	if err != nil {
		return nil, fmt.Errorf("listing sitemaps for %s: %w", siteURL, err)
	}
	return resp, nil
}

// SubmitSitemap submits feedpath for siteURL. The API returns an empty body on success.
func (s *RealSearchConsoleService) SubmitSitemap(ctx context.Context, siteURL, feedpath string) error {
	if err := s.service.Sitemaps.Submit(siteURL, feedpath).Context(ctx).Do(); err != nil {
		return fmt.Errorf("submitting sitemap for %s: %w", siteURL, err)
	}
	return nil
}

// QueryAnalytics runs a search analytics query for siteURL.
func (s *RealSearchConsoleService) QueryAnalytics(ctx context.Context, siteURL string, req *scapi.SearchAnalyticsQueryRequest) (*scapi.SearchAnalyticsQueryResponse, error) {
	resp, err := s.service.Searchanalytics.Query(siteURL, req).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("querying search analytics for %s: %w", siteURL, err)
	}
	return resp, nil
}

// InspectURL runs the URL Inspection API index.inspect method.
func (s *RealSearchConsoleService) InspectURL(ctx context.Context, req *scapi.InspectUrlIndexRequest) (*scapi.InspectUrlIndexResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("inspecting URL: request is nil")
	}
	resp, err := s.service.UrlInspection.Index.Inspect(req).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("inspecting %s: %w", req.InspectionUrl, err)
	}
	return resp, nil
}
