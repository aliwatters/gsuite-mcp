package analytics

import (
	"context"
	"log"
	"math"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/analyticsdata/v1beta"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableAnalyticsListProperties lists accessible GA4 account summaries and properties.
func TestableAnalyticsListProperties(ctx context.Context, request *mcp.CallToolRequest, deps *AnalyticsHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveAnalyticsServiceOrError(ctx, request, deps)
	if !ok {
		log.Printf("[analytics] op=list_properties service resolution error: %s", common.ResultText(errResult))
		return errResult, nil
	}

	args := common.Args(request)
	pageSize, errResult := parseBoundedIntArg(args, "page_size", defaultPageSize, minPageSize, maxPageSize, "list_properties", "")
	if errResult != nil {
		return errResult, nil
	}
	pageToken, errResult := parseOptionalStringStrict(args, "page_token", "list_properties", "")
	if errResult != nil {
		return errResult, nil
	}

	resp, err := srv.ListAccountSummaries(ctx, pageSize, pageToken)
	if err != nil {
		return formatAPIError("list_properties", requestAccount(request), "", "", err), nil
	}
	if resp == nil {
		return nilAPIResponse("list_properties", ""), nil
	}
	return common.MarshalToolResult(formatListProperties(resp))
}

// TestableAnalyticsRunRealtimeReport runs a read-only GA4 realtime report.
func TestableAnalyticsRunRealtimeReport(ctx context.Context, request *mcp.CallToolRequest, deps *AnalyticsHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveAnalyticsServiceOrError(ctx, request, deps)
	if !ok {
		log.Printf("[analytics] op=run_realtime_report service resolution error: %s", common.ResultText(errResult))
		return errResult, nil
	}

	const op = "run_realtime_report"
	args := common.Args(request)
	property, errResult := parsePropertyArg(args, op)
	if errResult != nil {
		return errResult, nil
	}
	dimensions, errResult := parseStringSliceArg(args, "dimensions", false, op, property)
	if errResult != nil {
		return errResult, nil
	}
	metrics, errResult := parseStringSliceArg(args, "metrics", true, op, property)
	if errResult != nil {
		return errResult, nil
	}
	minuteRanges, errResult := parseMinuteRanges(args, op, property)
	if errResult != nil {
		return errResult, nil
	}
	dimensionFilter, errResult := parseDimensionFilter(args, op, property)
	if errResult != nil {
		return errResult, nil
	}
	limit, errResult := parseBoundedIntArg(args, "limit", defaultReportLimit, minReportLimit, maxReportLimit, op, property)
	if errResult != nil {
		return errResult, nil
	}
	returnQuota, errResult := parseBoolArgStrict(args, "return_property_quota", false, op, property)
	if errResult != nil {
		return errResult, nil
	}

	req := &analyticsdata.RunRealtimeReportRequest{
		Dimensions:          buildDimensions(dimensions),
		Metrics:             buildMetrics(metrics),
		MinuteRanges:        minuteRanges,
		DimensionFilter:     dimensionFilter,
		Limit:               limit,
		ReturnPropertyQuota: returnQuota,
	}

	resp, err := srv.RunRealtimeReport(ctx, property, req)
	if err != nil {
		return formatAPIError(op, requestAccount(request), property, "", err), nil
	}
	if resp == nil {
		return nilAPIResponse(op, property), nil
	}
	return common.MarshalToolResult(formatRealtimeReport(property, returnQuota, resp))
}

// TestableAnalyticsRunReport runs a read-only GA4 standard report.
func TestableAnalyticsRunReport(ctx context.Context, request *mcp.CallToolRequest, deps *AnalyticsHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveAnalyticsServiceOrError(ctx, request, deps)
	if !ok {
		log.Printf("[analytics] op=run_report service resolution error: %s", common.ResultText(errResult))
		return errResult, nil
	}

	const op = "run_report"
	args := common.Args(request)
	property, errResult := parsePropertyArg(args, op)
	if errResult != nil {
		return errResult, nil
	}
	dateRanges, errResult := parseDateRanges(args, op, property)
	if errResult != nil {
		return errResult, nil
	}
	dimensions, errResult := parseStringSliceArg(args, "dimensions", false, op, property)
	if errResult != nil {
		return errResult, nil
	}
	metrics, errResult := parseStringSliceArg(args, "metrics", true, op, property)
	if errResult != nil {
		return errResult, nil
	}
	dimensionFilter, errResult := parseDimensionFilter(args, op, property)
	if errResult != nil {
		return errResult, nil
	}
	orderBys, errResult := parseOrderBys(args, op, property)
	if errResult != nil {
		return errResult, nil
	}
	limit, errResult := parseBoundedIntArg(args, "limit", defaultReportLimit, minReportLimit, maxReportLimit, op, property)
	if errResult != nil {
		return errResult, nil
	}
	offset, errResult := parseBoundedIntArg(args, "offset", 0, 0, math.MaxInt64, op, property)
	if errResult != nil {
		return errResult, nil
	}
	returnQuota, errResult := parseBoolArgStrict(args, "return_property_quota", false, op, property)
	if errResult != nil {
		return errResult, nil
	}

	req := &analyticsdata.RunReportRequest{
		DateRanges:          dateRanges,
		Dimensions:          buildDimensions(dimensions),
		Metrics:             buildMetrics(metrics),
		DimensionFilter:     dimensionFilter,
		OrderBys:            orderBys,
		Limit:               limit,
		Offset:              offset,
		ReturnPropertyQuota: returnQuota,
	}

	resp, err := srv.RunReport(ctx, property, req)
	if err != nil {
		return formatAPIError(op, requestAccount(request), property, "", err), nil
	}
	if resp == nil {
		return nilAPIResponse(op, property), nil
	}
	return common.MarshalToolResult(formatStandardReport(property, returnQuota, resp))
}

func requestAccount(request *mcp.CallToolRequest) string {
	return common.ParseStringArg(common.Args(request), "account", "")
}
