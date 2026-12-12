// Package analytics provides read-only MCP tools for the Google Analytics 4
// Admin and Data APIs.
package analytics

import (
	"context"
	"fmt"
	"net/http"

	"google.golang.org/api/analyticsadmin/v1beta"
	"google.golang.org/api/analyticsdata/v1beta"
	"google.golang.org/api/option"
)

// AnalyticsService defines the GA4 Admin and Data API surface used by tool handlers.
type AnalyticsService interface {
	ListAccountSummaries(ctx context.Context, pageSize int64, pageToken string) (*analyticsadmin.GoogleAnalyticsAdminV1betaListAccountSummariesResponse, error)
	RunRealtimeReport(ctx context.Context, property string, req *analyticsdata.RunRealtimeReportRequest) (*analyticsdata.RunRealtimeReportResponse, error)
	RunReport(ctx context.Context, property string, req *analyticsdata.RunReportRequest) (*analyticsdata.RunReportResponse, error)
}

// RealAnalyticsService calls the live Google Analytics Admin and Data APIs.
type RealAnalyticsService struct {
	admin *analyticsadmin.Service
	data  *analyticsdata.Service
}

// NewRealAnalyticsService wraps preconfigured Analytics Admin and Data API clients.
func NewRealAnalyticsService(admin *analyticsadmin.Service, data *analyticsdata.Service) *RealAnalyticsService {
	return &RealAnalyticsService{admin: admin, data: data}
}

// ListAccountSummaries returns GA4 accounts and accessible property summaries.
func (s *RealAnalyticsService) ListAccountSummaries(ctx context.Context, pageSize int64, pageToken string) (*analyticsadmin.GoogleAnalyticsAdminV1betaListAccountSummariesResponse, error) {
	if s == nil || s.admin == nil {
		return nil, fmt.Errorf("listing analytics account summaries: admin service is not configured")
	}
	call := s.admin.AccountSummaries.List().Context(ctx)
	if pageSize > 0 {
		call = call.PageSize(pageSize)
	}
	if pageToken != "" {
		call = call.PageToken(pageToken)
	}
	resp, err := call.Do()
	if err != nil {
		return nil, fmt.Errorf("listing analytics account summaries: %w", err)
	}
	return resp, nil
}

// RunRealtimeReport executes a GA4 realtime report for property (e.g. "properties/200001").
func (s *RealAnalyticsService) RunRealtimeReport(ctx context.Context, property string, req *analyticsdata.RunRealtimeReportRequest) (*analyticsdata.RunRealtimeReportResponse, error) {
	if s == nil || s.data == nil {
		return nil, fmt.Errorf("running analytics realtime report for %s: data service is not configured", property)
	}
	if req == nil {
		return nil, fmt.Errorf("running analytics realtime report for %s: request is nil", property)
	}
	resp, err := s.data.Properties.RunRealtimeReport(property, req).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("running analytics realtime report for %s: %w", property, err)
	}
	return resp, nil
}

// RunReport executes a GA4 core report for property (e.g. "properties/200001").
func (s *RealAnalyticsService) RunReport(ctx context.Context, property string, req *analyticsdata.RunReportRequest) (*analyticsdata.RunReportResponse, error) {
	if s == nil || s.data == nil {
		return nil, fmt.Errorf("running analytics report for %s: data service is not configured", property)
	}
	if req == nil {
		return nil, fmt.Errorf("running analytics report for %s: request is nil", property)
	}
	resp, err := s.data.Properties.RunReport(property, req).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("running analytics report for %s: %w", property, err)
	}
	return resp, nil
}

// NewAnalyticsService builds a RealAnalyticsService from an authenticated HTTP client.
func NewAnalyticsService(ctx context.Context, client *http.Client) (AnalyticsService, error) {
	return NewAnalyticsServiceWithEndpoints(ctx, client, "", "")
}

// NewAnalyticsServiceWithEndpoints builds a RealAnalyticsService with optional
// custom API endpoints (used by httptest-based verification).
func NewAnalyticsServiceWithEndpoints(ctx context.Context, client *http.Client, adminEndpoint, dataEndpoint string) (AnalyticsService, error) {
	adminOpts := []option.ClientOption{option.WithHTTPClient(client)}
	if adminEndpoint != "" {
		adminOpts = append(adminOpts, option.WithEndpoint(adminEndpoint))
	}
	adminSrv, err := analyticsadmin.NewService(ctx, adminOpts...)
	if err != nil {
		return nil, fmt.Errorf("creating analytics admin service: %w", err)
	}

	dataOpts := []option.ClientOption{option.WithHTTPClient(client)}
	if dataEndpoint != "" {
		dataOpts = append(dataOpts, option.WithEndpoint(dataEndpoint))
	}
	dataSrv, err := analyticsdata.NewService(ctx, dataOpts...)
	if err != nil {
		return nil, fmt.Errorf("creating analytics data service: %w", err)
	}

	return NewRealAnalyticsService(adminSrv, dataSrv), nil
}
