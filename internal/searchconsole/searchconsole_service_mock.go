package searchconsole

import (
	"context"

	scapi "google.golang.org/api/searchconsole/v1"
)

// MockSearchConsoleService is a SearchConsoleService for unit tests.
type MockSearchConsoleService struct {
	Sites      *scapi.SitesListResponse
	Sitemaps   *scapi.SitemapsListResponse
	Analytics  *scapi.SearchAnalyticsQueryResponse
	Inspection *scapi.InspectUrlIndexResponse

	// Nil response flags let tests distinguish an empty payload from a nil API body.
	NilSites      bool
	NilSitemaps   bool
	NilAnalytics  bool
	NilInspection bool

	ListSitesErr    error
	ListSitemapsErr error
	SubmitErr       error
	QueryErr        error
	InspectErr      error

	ListSitemapsCalls []SitemapListCall
	SubmitCalls       []SitemapSubmitCall
	QueryCalls        []AnalyticsCall
	InspectCalls      []*scapi.InspectUrlIndexRequest
}

// SitemapListCall records one list-sitemaps invocation.
type SitemapListCall struct {
	SiteURL      string
	SitemapIndex string
}

// SitemapSubmitCall records one submit invocation.
type SitemapSubmitCall struct {
	SiteURL  string
	Feedpath string
}

// AnalyticsCall records one analytics query.
type AnalyticsCall struct {
	SiteURL string
	Request *scapi.SearchAnalyticsQueryRequest
}

// ListSites returns the canned site list.
func (m *MockSearchConsoleService) ListSites(ctx context.Context) (*scapi.SitesListResponse, error) {
	if m.ListSitesErr != nil {
		return nil, m.ListSitesErr
	}
	if m.NilSites {
		return nil, nil
	}
	if m.Sites == nil {
		return &scapi.SitesListResponse{}, nil
	}
	return m.Sites, nil
}

// ListSitemaps returns the canned sitemap list and records the arguments.
func (m *MockSearchConsoleService) ListSitemaps(ctx context.Context, siteURL, sitemapIndex string) (*scapi.SitemapsListResponse, error) {
	m.ListSitemapsCalls = append(m.ListSitemapsCalls, SitemapListCall{SiteURL: siteURL, SitemapIndex: sitemapIndex})
	if m.ListSitemapsErr != nil {
		return nil, m.ListSitemapsErr
	}
	if m.NilSitemaps {
		return nil, nil
	}
	if m.Sitemaps == nil {
		return &scapi.SitemapsListResponse{}, nil
	}
	return m.Sitemaps, nil
}

// SubmitSitemap records the submission.
func (m *MockSearchConsoleService) SubmitSitemap(ctx context.Context, siteURL, feedpath string) error {
	m.SubmitCalls = append(m.SubmitCalls, SitemapSubmitCall{SiteURL: siteURL, Feedpath: feedpath})
	return m.SubmitErr
}

// QueryAnalytics records the request and returns the canned response.
func (m *MockSearchConsoleService) QueryAnalytics(ctx context.Context, siteURL string, req *scapi.SearchAnalyticsQueryRequest) (*scapi.SearchAnalyticsQueryResponse, error) {
	m.QueryCalls = append(m.QueryCalls, AnalyticsCall{SiteURL: siteURL, Request: req})
	if m.QueryErr != nil {
		return nil, m.QueryErr
	}
	if m.NilAnalytics {
		return nil, nil
	}
	if m.Analytics == nil {
		return &scapi.SearchAnalyticsQueryResponse{}, nil
	}
	return m.Analytics, nil
}

// InspectURL records the request and returns the canned inspection.
func (m *MockSearchConsoleService) InspectURL(ctx context.Context, req *scapi.InspectUrlIndexRequest) (*scapi.InspectUrlIndexResponse, error) {
	m.InspectCalls = append(m.InspectCalls, req)
	if m.InspectErr != nil {
		return nil, m.InspectErr
	}
	if m.NilInspection {
		return nil, nil
	}
	if m.Inspection == nil {
		return &scapi.InspectUrlIndexResponse{}, nil
	}
	return m.Inspection, nil
}
