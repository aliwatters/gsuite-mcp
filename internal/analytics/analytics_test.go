package analytics

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/aliwatters/gsuite-mcp/internal/config"
)

//go:embed testdata/*.json
var fixtureFS embed.FS

func mustFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := fixtureFS.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

type capturedRequest struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte
}

func newTestServerDeps(t *testing.T, handler http.HandlerFunc) (*AnalyticsHandlerDeps, *[]capturedRequest) {
	t.Helper()
	var captured []capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		captured = append(captured, capturedRequest{
			Method: r.Method,
			Path:   r.URL.Path,
			Query:  r.URL.Query(),
			Body:   body,
		})
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler(w, r)
	}))
	t.Cleanup(srv.Close)

	endpoint := srv.URL + "/"
	svc, err := NewAnalyticsServiceWithEndpoints(t.Context(), srv.Client(), endpoint, endpoint)
	if err != nil {
		t.Fatalf("NewAnalyticsServiceWithEndpoints: %v", err)
	}
	return common.NewTestFixtures[AnalyticsService](svc).Deps, &captured
}

func assertResultJSON[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	if res == nil {
		t.Fatal("tool returned nil result")
	}
	text := common.ResultText(res)
	if res.IsError {
		t.Fatalf("expected success result, got error: %s", text)
	}
	var out T
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode tool JSON %q: %v", text, err)
	}
	return out
}

func assertToolError(t *testing.T, res *mcp.CallToolResult, wantSubstrings ...string) string {
	t.Helper()
	if res == nil {
		t.Fatal("tool returned nil result")
	}
	text := common.ResultText(res)
	if !res.IsError {
		t.Fatalf("expected error result, got success: %s", text)
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(text, want) {
			t.Errorf("error %q missing substring %q", text, want)
		}
	}
	return text
}

func TestAnalyticsListPropertiesRecordedFixture(t *testing.T) {
	deps, captured := newTestServerDeps(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1beta/accountSummaries" {
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
			return
		}
		switch r.URL.Query().Get("pageToken") {
		case "":
			_, _ = w.Write(mustFixture(t, "account_summaries_page1.json"))
		case "page-token-2":
			_, _ = w.Write(mustFixture(t, "account_summaries_page2.json"))
		default:
			http.Error(w, "unexpected page token", http.StatusBadRequest)
		}
	})

	// Page 1
	res1, err := TestableAnalyticsListProperties(t.Context(), common.CreateMCPRequest(map[string]any{
		"page_size": 25,
	}), deps)
	if err != nil {
		t.Fatal(err)
	}
	got1 := assertResultJSON[listPropertiesResult](t, res1)
	if got1.Count != 1 || got1.PropertyCount != 2 || got1.NextPageToken != "page-token-2" {
		t.Fatalf("page1 summary counts = %+v", got1)
	}
	if got1.AccountSummaries[0].Account != "accounts/100001" ||
		len(got1.AccountSummaries[0].PropertySummaries) != 2 ||
		got1.AccountSummaries[0].PropertySummaries[0].Property != "properties/200001" {
		t.Fatalf("page1 summaries = %+v", got1.AccountSummaries)
	}

	// Page 2
	res2, err := TestableAnalyticsListProperties(t.Context(), common.CreateMCPRequest(map[string]any{
		"page_size":  25,
		"page_token": got1.NextPageToken,
	}), deps)
	if err != nil {
		t.Fatal(err)
	}
	got2 := assertResultJSON[listPropertiesResult](t, res2)
	if got2.Count != 1 || got2.PropertyCount != 1 || got2.NextPageToken != "" {
		t.Fatalf("page2 summary counts = %+v", got2)
	}
	if got2.AccountSummaries[0].PropertySummaries[0].Property != "properties/200003" {
		t.Fatalf("page2 summaries = %+v", got2.AccountSummaries)
	}

	if len(*captured) != 2 {
		t.Fatalf("captured requests = %d, want 2", len(*captured))
	}
	if (*captured)[0].Query.Get("pageSize") != "25" || (*captured)[1].Query.Get("pageToken") != "page-token-2" {
		t.Fatalf("queries = %+v", *captured)
	}
}

func TestAnalyticsRunRealtimeReportRecordedFixture(t *testing.T) {
	deps, captured := newTestServerDeps(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta/properties/200001:runRealtimeReport" {
			http.Error(w, "unexpected route "+r.Method+" "+r.URL.Path, http.StatusNotFound)
			return
		}
		_, _ = w.Write(mustFixture(t, "realtime_report_success.json"))
	})

	// Request with numeric property ID normalization, minute_ranges (explicit 0 endMinutesAgo), dimension_filter, and quota enabled.
	res, err := TestableAnalyticsRunRealtimeReport(t.Context(), common.CreateMCPRequest(map[string]any{
		"property":   "200001",
		"dimensions": []any{"unifiedScreenName", "country", "deviceCategory"},
		"metrics":    []any{"screenPageViews", "activeUsers"},
		"minute_ranges": []any{
			map[string]any{
				"name":              "last_15m",
				"start_minutes_ago": 15,
				"end_minutes_ago":   0,
			},
		},
		"dimension_filter": map[string]any{
			"filter": map[string]any{
				"fieldName": "country",
				"stringFilter": map[string]any{
					"matchType": "EXACT",
					"value":     "United States",
				},
			},
		},
		"limit":                 25,
		"return_property_quota": true,
	}), deps)
	if err != nil {
		t.Fatal(err)
	}

	got := assertResultJSON[reportResult](t, res)
	if got.Property != "properties/200001" || got.RowCount != 2 || len(got.Rows) != 2 {
		t.Fatalf("realtime result = %+v", got)
	}
	if len(got.DimensionHeaders) != 3 || got.DimensionHeaders[0] != "unifiedScreenName" {
		t.Fatalf("dimension_headers = %v", got.DimensionHeaders)
	}
	if len(got.MetricHeaders) != 2 || got.MetricHeaders[1] != "activeUsers" {
		t.Fatalf("metric_headers = %v", got.MetricHeaders)
	}
	if got.Rows[0].Dimensions[0] != "Home Page" || got.Rows[0].Metrics[0] != "142" {
		t.Fatalf("row[0] = %+v", got.Rows[0])
	}
	if got.PropertyQuota == nil || got.PropertyQuota.TokensPerHour == nil || got.PropertyQuota.TokensPerHour.Remaining != 39999 {
		t.Fatalf("property_quota = %+v", got.PropertyQuota)
	}

	var sentBody map[string]any
	if err := json.Unmarshal((*captured)[0].Body, &sentBody); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	if sentBody["limit"] != "25" || sentBody["returnPropertyQuota"] != true {
		t.Fatalf("sent body = %v", sentBody)
	}
	mrRaw, ok := sentBody["minuteRanges"].([]any)
	if !ok || len(mrRaw) != 1 {
		t.Fatalf("minuteRanges = %v", sentBody["minuteRanges"])
	}
	if mrRaw[0].(map[string]any)["endMinutesAgo"] != float64(0) {
		t.Fatalf("explicit end_minutes_ago=0 omitted from request: %v", mrRaw[0])
	}

	// Verify property_quota is omitted when return_property_quota is false/omitted.
	resNoQuota, err := TestableAnalyticsRunRealtimeReport(t.Context(), common.CreateMCPRequest(map[string]any{
		"property": "properties/200001",
		"metrics":  []any{"activeUsers"},
	}), deps)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(common.ResultText(resNoQuota), "property_quota") {
		t.Fatalf("property_quota included when return_property_quota=false: %s", common.ResultText(resNoQuota))
	}
}

func TestAnalyticsRunReportRecordedFixture(t *testing.T) {
	deps, captured := newTestServerDeps(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta/properties/200001:runReport" {
			http.Error(w, "unexpected route "+r.Method+" "+r.URL.Path, http.StatusNotFound)
			return
		}
		_, _ = w.Write(mustFixture(t, "run_report_success.json"))
	})

	res, err := TestableAnalyticsRunReport(t.Context(), common.CreateMCPRequest(map[string]any{
		"property": "properties/200001",
		"date_ranges": []any{
			map[string]any{"start_date": "7daysAgo", "end_date": "today", "name": "recent_week"},
		},
		"dimensions": []any{"pagePath", "country"},
		"metrics":    []any{"screenPageViews", "sessions"},
		"dimension_filter": map[string]any{
			"filter": map[string]any{
				"fieldName": "country",
				"inListFilter": map[string]any{
					"values": []any{"United States", "Germany"},
				},
			},
		},
		"order_bys": []any{
			map[string]any{
				"metric": map[string]any{"metricName": "screenPageViews"},
				"desc":   true,
			},
		},
		"limit":                 50,
		"offset":                10,
		"return_property_quota": true,
	}), deps)
	if err != nil {
		t.Fatal(err)
	}

	got := assertResultJSON[reportResult](t, res)
	if got.Property != "properties/200001" || got.RowCount != 2 || len(got.Rows) != 2 {
		t.Fatalf("report = %+v", got)
	}
	if got.Metadata == nil || got.Metadata.CurrencyCode != "USD" || got.Metadata.TimeZone != "America/Los_Angeles" {
		t.Fatalf("metadata = %+v", got.Metadata)
	}
	if len(got.Totals) != 1 || got.Totals[0].Metrics[0] != "1655" {
		t.Fatalf("totals = %+v", got.Totals)
	}
	if got.PropertyQuota == nil || got.PropertyQuota.TokensPerProjectPerHour == nil || got.PropertyQuota.TokensPerProjectPerHour.Remaining != 13998 {
		t.Fatalf("property_quota = %+v", got.PropertyQuota)
	}

	var sentBody map[string]any
	if err := json.Unmarshal((*captured)[0].Body, &sentBody); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	if sentBody["limit"] != "50" || sentBody["offset"] != "10" {
		t.Fatalf("pagination fields = %v", sentBody)
	}
	orderBys, ok := sentBody["orderBys"].([]any)
	if !ok || len(orderBys) != 1 || orderBys[0].(map[string]any)["desc"] != true {
		t.Fatalf("orderBys = %v", sentBody["orderBys"])
	}
}

func TestAnalyticsRunReportEmptyResultFixture(t *testing.T) {
	deps, _ := newTestServerDeps(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(mustFixture(t, "run_report_empty.json"))
	})

	res, err := TestableAnalyticsRunReport(t.Context(), common.CreateMCPRequest(map[string]any{
		"property": "properties/200001",
		"date_ranges": []any{
			map[string]any{"startDate": "2026-01-01", "endDate": "2026-01-07"},
		},
		"dimensions": []any{"pagePath"},
		"metrics":    []any{"screenPageViews"},
	}), deps)
	if err != nil {
		t.Fatal(err)
	}

	got := assertResultJSON[reportResult](t, res)
	if got.RowCount != 0 || got.Rows == nil || len(got.Rows) != 0 {
		t.Fatalf("empty report = %+v, want non-nil empty rows", got)
	}
	if !strings.Contains(common.ResultText(res), `"rows":[]`) {
		t.Fatalf("expected explicit empty rows array in JSON, got %s", common.ResultText(res))
	}
	if got.Metadata == nil || got.Metadata.EmptyReason != "NO_DATA_IN_RANGE" {
		t.Fatalf("metadata = %+v", got.Metadata)
	}
}

func TestAnalyticsRecordedAPIErrorsLoggedAndStructured(t *testing.T) {
	tests := []struct {
		name           string
		fixture        string
		statusCode     int
		invoke         func(ctx context.Context, deps *AnalyticsHandlerDeps) (*mcp.CallToolResult, error)
		wantSubstrings []string
	}{
		{
			name:       "429 quota error on run_report",
			fixture:    "error_quota_429.json",
			statusCode: http.StatusTooManyRequests,
			invoke: func(ctx context.Context, deps *AnalyticsHandlerDeps) (*mcp.CallToolResult, error) {
				return TestableAnalyticsRunReport(ctx, common.CreateMCPRequest(map[string]any{
					"property":    "properties/200001",
					"date_ranges": []any{map[string]any{"start_date": "7daysAgo", "end_date": "today"}},
					"metrics":     []any{"screenPageViews"},
				}), deps)
			},
			wantSubstrings: []string{"429", "RESOURCE_EXHAUSTED", "properties/200001"},
		},
		{
			name:       "400 invalid parameter API error extracts metrics param",
			fixture:    "error_invalid_argument_400.json",
			statusCode: http.StatusBadRequest,
			invoke: func(ctx context.Context, deps *AnalyticsHandlerDeps) (*mcp.CallToolResult, error) {
				return TestableAnalyticsRunRealtimeReport(ctx, common.CreateMCPRequest(map[string]any{
					"property": "properties/200001",
					"metrics":  []any{"notAMetric"},
				}), deps)
			},
			wantSubstrings: []string{"400", "INVALID_ARGUMENT", "metrics", "properties/200001"},
		},
		{
			name:       "403 permission error includes GCP and reauth guidance",
			fixture:    "error_permission_denied_403.json",
			statusCode: http.StatusForbidden,
			invoke: func(ctx context.Context, deps *AnalyticsHandlerDeps) (*mcp.CallToolResult, error) {
				return TestableAnalyticsListProperties(ctx, common.CreateMCPRequest(map[string]any{
					"account": "analyst@example.com",
				}), deps)
			},
			wantSubstrings: []string{"403", "PERMISSION_DENIED", "analyticsdata.googleapis.com", "analyticsadmin.googleapis.com", "features.analytics", "gsuite-mcp auth analyst@example.com"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			origOut := log.Writer()
			log.SetOutput(&logBuf)
			t.Cleanup(func() { log.SetOutput(origOut) })

			deps, _ := newTestServerDeps(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write(mustFixture(t, tc.fixture))
			})

			res, err := tc.invoke(t.Context(), deps)
			if err != nil {
				t.Fatalf("unexpected Go error: %v", err)
			}
			assertToolError(t, res, tc.wantSubstrings...)
			if !strings.Contains(logBuf.String(), "[analytics] API error") {
				t.Fatalf("expected structured analytics error log, got %q", logBuf.String())
			}
		})
	}
}

func TestAnalyticsLocalParameterValidation(t *testing.T) {
	deps, captured := newTestServerDeps(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected HTTP request %s %s during validation rejection", r.Method, r.URL.Path)
	})

	cases := []struct {
		name string
		fn   func(context.Context, *mcp.CallToolRequest, *AnalyticsHandlerDeps) (*mcp.CallToolResult, error)
		args map[string]any
		want []string
	}{
		{
			name: "missing property",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"date_ranges": []any{map[string]any{"start_date": "7daysAgo", "end_date": "today"}},
				"metrics":     []any{"sessions"},
			},
			want: []string{"property"},
		},
		{
			name: "invalid property prefix",
			fn:   TestableAnalyticsRunRealtimeReport,
			args: map[string]any{
				"property": "accounts/100001",
				"metrics":  []any{"activeUsers"},
			},
			want: []string{"property"},
		},
		{
			name: "non-numeric property id",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property":    "properties/not-digits",
				"date_ranges": []any{map[string]any{"start_date": "7daysAgo", "end_date": "today"}},
				"metrics":     []any{"sessions"},
			},
			want: []string{"property"},
		},
		{
			name: "missing metrics",
			fn:   TestableAnalyticsRunRealtimeReport,
			args: map[string]any{
				"property": "properties/200001",
			},
			want: []string{"metrics"},
		},
		{
			name: "empty metric entry",
			fn:   TestableAnalyticsRunRealtimeReport,
			args: map[string]any{
				"property": "properties/200001",
				"metrics":  []any{"activeUsers", "   "},
			},
			want: []string{"metrics"},
		},
		{
			name: "invalid dimension entry",
			fn:   TestableAnalyticsRunRealtimeReport,
			args: map[string]any{
				"property":   "properties/200001",
				"dimensions": []any{123},
				"metrics":    []any{"activeUsers"},
			},
			want: []string{"dimensions"},
		},
		{
			name: "missing date_ranges",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property": "properties/200001",
				"metrics":  []any{"sessions"},
			},
			want: []string{"date_ranges"},
		},
		{
			name: "reversed date_ranges",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property":    "properties/200001",
				"date_ranges": []any{map[string]any{"start_date": "2026-02-10", "end_date": "2026-02-01"}},
				"metrics":     []any{"sessions"},
			},
			want: []string{"date_ranges"},
		},
		{
			name: "invalid date_ranges format",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property":    "properties/200001",
				"date_ranges": []any{map[string]any{"start_date": "last-week", "end_date": "today"}},
				"metrics":     []any{"sessions"},
			},
			want: []string{"date_ranges"},
		},
		{
			name: "invalid minute_ranges order",
			fn:   TestableAnalyticsRunRealtimeReport,
			args: map[string]any{
				"property":      "properties/200001",
				"metrics":       []any{"activeUsers"},
				"minute_ranges": []any{map[string]any{"start_minutes_ago": 5, "end_minutes_ago": 15}},
			},
			want: []string{"minute_ranges"},
		},
		{
			name: "unknown field in dimension_filter",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property":         "properties/200001",
				"date_ranges":      []any{map[string]any{"start_date": "7daysAgo", "end_date": "today"}},
				"metrics":          []any{"sessions"},
				"dimension_filter": map[string]any{"typoField": true},
			},
			want: []string{"dimension_filter"},
		},
		{
			name: "empty dimension_filter object",
			fn:   TestableAnalyticsRunRealtimeReport,
			args: map[string]any{
				"property":         "properties/200001",
				"metrics":          []any{"activeUsers"},
				"dimension_filter": map[string]any{},
			},
			want: []string{"dimension_filter"},
		},
		{
			name: "invalid order_bys schema",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property":    "properties/200001",
				"date_ranges": []any{map[string]any{"start_date": "7daysAgo", "end_date": "today"}},
				"metrics":     []any{"sessions"},
				"order_bys":   []any{map[string]any{"metric": map[string]any{"unknownKey": "sessions"}}},
			},
			want: []string{"order_bys"},
		},
		{
			name: "limit above max",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property":    "properties/200001",
				"date_ranges": []any{map[string]any{"start_date": "7daysAgo", "end_date": "today"}},
				"metrics":     []any{"sessions"},
				"limit":       10001,
			},
			want: []string{"limit"},
		},
		{
			name: "negative offset",
			fn:   TestableAnalyticsRunReport,
			args: map[string]any{
				"property":    "properties/200001",
				"date_ranges": []any{map[string]any{"start_date": "7daysAgo", "end_date": "today"}},
				"metrics":     []any{"sessions"},
				"offset":      -1,
			},
			want: []string{"offset"},
		},
		{
			name: "page_size out of range",
			fn:   TestableAnalyticsListProperties,
			args: map[string]any{"page_size": 201},
			want: []string{"page_size"},
		},
		{
			name: "non-boolean return_property_quota",
			fn:   TestableAnalyticsRunRealtimeReport,
			args: map[string]any{
				"property":              "properties/200001",
				"metrics":               []any{"activeUsers"},
				"return_property_quota": "yes",
			},
			want: []string{"return_property_quota"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			origOut := log.Writer()
			log.SetOutput(&logBuf)
			t.Cleanup(func() { log.SetOutput(origOut) })

			res, err := tc.fn(t.Context(), common.CreateMCPRequest(tc.args), deps)
			if err != nil {
				t.Fatalf("unexpected Go error: %v", err)
			}
			assertToolError(t, res, tc.want...)
			if !strings.Contains(logBuf.String(), "[analytics] validation failed") {
				t.Fatalf("expected validation failure log, got %q", logBuf.String())
			}
		})
	}

	if len(*captured) != 0 {
		t.Fatalf("captured HTTP requests during validation tests = %d, want 0", len(*captured))
	}
}

type accountRecordingFactory struct {
	emails []string
	inner  AnalyticsService
}

func (f *accountRecordingFactory) CreateService(_ context.Context, email string) (AnalyticsService, error) {
	f.emails = append(f.emails, email)
	return f.inner, nil
}

func TestAnalyticsReadOnlyAnnotationsAccountSelectorAndCapabilities(t *testing.T) {
	// 1. Verify all 3 analytics_* tools register with ReadOnlyHint == true and accept account.
	s := mcp.NewServer(&mcp.Implementation{Name: "gsuite-mcp", Version: "test"}, nil)
	RegisterTools(s)
	tools, err := common.ListServerTools(t.Context(), s)
	if err != nil {
		t.Fatalf("ListServerTools: %v", err)
	}
	if len(tools) != 3 {
		t.Fatalf("registered tools = %d, want 3", len(tools))
	}
	for _, tool := range tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %q missing Annotations.ReadOnlyHint=true: %#v", tool.Name, tool.Annotations)
		}
		if _, ok := common.SchemaProperties(tool.InputSchema)["account"]; !ok {
			t.Errorf("tool %q missing account parameter", tool.Name)
		}
	}

	// 2. Verify explicit account selector routes to EmailResolver and ServiceFactory.
	fixtureDeps, _ := newTestServerDeps(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(mustFixture(t, "account_summaries_page2.json"))
	})
	svc, err := fixtureDeps.ServiceFactory.CreateService(t.Context(), common.TestEmail)
	if err != nil {
		t.Fatal(err)
	}
	recFactory := &accountRecordingFactory{inner: svc}
	deps := &AnalyticsHandlerDeps{
		EmailResolver: func(req *mcp.CallToolRequest) (string, error) {
			return common.ParseStringArg(common.Args(req), "account", common.TestEmail), nil
		},
		ServiceFactory: recFactory,
	}
	res, err := TestableAnalyticsListProperties(t.Context(), common.CreateMCPRequest(map[string]any{
		"account": "analyst@example.com",
	}), deps)
	if err != nil {
		t.Fatal(err)
	}
	assertResultJSON[listPropertiesResult](t, res)
	if len(recFactory.emails) != 1 || recFactory.emails[0] != "analyst@example.com" {
		t.Fatalf("ServiceFactory emails = %v, want [analyst@example.com]", recFactory.emails)
	}

	// 3. Verify real common.NewDefaultHandlerDeps enforces "analytics" per-account capability check.
	prevDir := config.DefaultConfigDir()
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir(prevDir) })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	secret := `{"installed":{"client_id":"test-client","client_secret":"test-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`
	if err := os.WriteFile(config.ClientSecretPath(), []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgBody := `{
  "features": {"analytics": true},
  "accounts": {
    "noanalytics@example.com": {"services": ["calendar"]},
    "analyst@example.com": {"services": ["analytics"]}
  }
}`
	if err := os.WriteFile(config.ConfigPath(), []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	credBody, _ := json.Marshal(map[string]any{
		"token":            "tok",
		"refresh_token":    "ref",
		"token_uri":        "https://oauth2.googleapis.com/token",
		"client_id":        "test-client",
		"client_secret":    "test-secret",
		"scopes":           []string{"openid", "https://www.googleapis.com/auth/userinfo.email", auth.ScopeAnalyticsReadonly},
		"scope_provenance": auth.ScopeProvenanceGranted,
		"expiry":           time.Now().Add(time.Hour),
	})
	for _, acct := range []string{"noanalytics@example.com", "analyst@example.com"} {
		if err := os.WriteFile(config.CredentialPathForEmail(acct), credBody, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mgr, err := auth.NewManager()
	if err != nil {
		t.Fatal(err)
	}
	prodDeps := common.NewDefaultHandlerDeps(NewAnalyticsService, &common.Deps{AuthManager: mgr})

	blockedRes, err := TestableAnalyticsListProperties(t.Context(), common.CreateMCPRequest(map[string]any{
		"account": "noanalytics@example.com",
	}), prodDeps)
	if err != nil {
		t.Fatal(err)
	}
	assertToolError(t, blockedRes, "analytics")

	allowedSvc, err := prodDeps.ServiceFactory.CreateService(t.Context(), "analyst@example.com")
	if err != nil || allowedSvc == nil {
		t.Fatalf("CreateService(analyst@example.com) = (%v, %v), want allowed analytics service", allowedSvc, err)
	}
}
