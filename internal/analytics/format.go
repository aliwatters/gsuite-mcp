package analytics

import (
	"log"

	"google.golang.org/api/analyticsadmin/v1beta"
	"google.golang.org/api/analyticsdata/v1beta"
)

type formattedPropertySummary struct {
	Property     string `json:"property"`
	DisplayName  string `json:"display_name"`
	PropertyType string `json:"property_type,omitempty"`
	Parent       string `json:"parent,omitempty"`
	CanEdit      bool   `json:"can_edit,omitempty"`
}

type formattedAccountSummary struct {
	Account           string                     `json:"account"`
	Name              string                     `json:"name,omitempty"`
	DisplayName       string                     `json:"display_name"`
	PropertySummaries []formattedPropertySummary `json:"property_summaries"`
}

type listPropertiesResult struct {
	AccountSummaries []formattedAccountSummary `json:"account_summaries"`
	Count            int                       `json:"count"`
	PropertyCount    int                       `json:"property_count"`
	NextPageToken    string                    `json:"next_page_token,omitempty"`
}

type formattedRow struct {
	Dimensions []string `json:"dimensions"`
	Metrics    []string `json:"metrics"`
}

type formattedMetadata struct {
	CurrencyCode          string `json:"currency_code,omitempty"`
	TimeZone              string `json:"time_zone,omitempty"`
	EmptyReason           string `json:"empty_reason,omitempty"`
	SubjectToThresholding bool   `json:"subject_to_thresholding,omitempty"`
	DataLossFromOtherRow  bool   `json:"data_loss_from_other_row,omitempty"`
}

type formattedQuotaStatus struct {
	Consumed  int64 `json:"consumed"`
	Remaining int64 `json:"remaining"`
}

type formattedPropertyQuota struct {
	ConcurrentRequests                    *formattedQuotaStatus `json:"concurrent_requests,omitempty"`
	PotentiallyThresholdedRequestsPerHour *formattedQuotaStatus `json:"potentially_thresholded_requests_per_hour,omitempty"`
	ServerErrorsPerProjectPerHour         *formattedQuotaStatus `json:"server_errors_per_project_per_hour,omitempty"`
	TokensPerDay                          *formattedQuotaStatus `json:"tokens_per_day,omitempty"`
	TokensPerHour                         *formattedQuotaStatus `json:"tokens_per_hour,omitempty"`
	TokensPerProjectPerHour               *formattedQuotaStatus `json:"tokens_per_project_per_hour,omitempty"`
}

type reportResult struct {
	Property         string                  `json:"property"`
	DimensionHeaders []string                `json:"dimension_headers"`
	MetricHeaders    []string                `json:"metric_headers"`
	RowCount         int64                   `json:"row_count"`
	Rows             []formattedRow          `json:"rows"`
	Totals           []formattedRow          `json:"totals,omitempty"`
	Metadata         *formattedMetadata      `json:"metadata,omitempty"`
	PropertyQuota    *formattedPropertyQuota `json:"property_quota,omitempty"`
}

func formatListProperties(resp *analyticsadmin.GoogleAnalyticsAdminV1betaListAccountSummariesResponse) listPropertiesResult {
	summaries := make([]formattedAccountSummary, 0, len(resp.AccountSummaries))
	totalProps := 0

	for _, acct := range resp.AccountSummaries {
		if acct == nil {
			log.Printf("[analytics] list_properties skipped nil account summary")
			continue
		}
		props := make([]formattedPropertySummary, 0, len(acct.PropertySummaries))
		for _, prop := range acct.PropertySummaries {
			if prop == nil {
				log.Printf("[analytics] list_properties account=%q skipped nil property summary", acct.Account)
				continue
			}
			props = append(props, formattedPropertySummary{
				Property:     prop.Property,
				DisplayName:  prop.DisplayName,
				PropertyType: prop.PropertyType,
				Parent:       prop.Parent,
				CanEdit:      prop.CanEdit,
			})
		}
		totalProps += len(props)
		summaries = append(summaries, formattedAccountSummary{
			Account:           acct.Account,
			Name:              acct.Name,
			DisplayName:       acct.DisplayName,
			PropertySummaries: props,
		})
	}

	return listPropertiesResult{
		AccountSummaries: summaries,
		Count:            len(summaries),
		PropertyCount:    totalProps,
		NextPageToken:    resp.NextPageToken,
	}
}

func formatRealtimeReport(property string, includeQuota bool, resp *analyticsdata.RunRealtimeReportResponse) reportResult {
	return formatReport(
		property,
		resp.DimensionHeaders,
		resp.MetricHeaders,
		resp.RowCount,
		resp.Rows,
		resp.Totals,
		nil,
		resp.PropertyQuota,
		includeQuota,
	)
}

func formatStandardReport(property string, includeQuota bool, resp *analyticsdata.RunReportResponse) reportResult {
	return formatReport(
		property,
		resp.DimensionHeaders,
		resp.MetricHeaders,
		resp.RowCount,
		resp.Rows,
		resp.Totals,
		resp.Metadata,
		resp.PropertyQuota,
		includeQuota,
	)
}

func formatReport(
	property string,
	dimHeaders []*analyticsdata.DimensionHeader,
	metricHeaders []*analyticsdata.MetricHeader,
	rowCount int64,
	rawRows []*analyticsdata.Row,
	rawTotals []*analyticsdata.Row,
	metadata *analyticsdata.ResponseMetaData,
	quota *analyticsdata.PropertyQuota,
	includeQuota bool,
) reportResult {
	res := reportResult{
		Property:         property,
		DimensionHeaders: formatDimensionHeaders(dimHeaders),
		MetricHeaders:    formatMetricHeaders(metricHeaders),
		RowCount:         rowCount,
		Rows:             formatRows(rawRows, "rows"),
	}
	if len(rawTotals) > 0 {
		if formatted := formatRows(rawTotals, "totals"); len(formatted) > 0 {
			res.Totals = formatted
		}
	}
	if meta := formatMetadata(metadata); meta != nil {
		res.Metadata = meta
	}
	if includeQuota && quota != nil {
		res.PropertyQuota = formatPropertyQuota(quota)
	}
	return res
}

func formatDimensionHeaders(headers []*analyticsdata.DimensionHeader) []string {
	out := make([]string, 0, len(headers))
	for _, h := range headers {
		if h == nil {
			log.Printf("[analytics] skipped nil dimension header")
			continue
		}
		out = append(out, h.Name)
	}
	return out
}

func formatMetricHeaders(headers []*analyticsdata.MetricHeader) []string {
	out := make([]string, 0, len(headers))
	for _, h := range headers {
		if h == nil {
			log.Printf("[analytics] skipped nil metric header")
			continue
		}
		out = append(out, h.Name)
	}
	return out
}

func formatRows(rows []*analyticsdata.Row, label string) []formattedRow {
	out := make([]formattedRow, 0, len(rows))
	for _, row := range rows {
		if row == nil {
			log.Printf("[analytics] skipped nil entry in %s", label)
			continue
		}
		dims := make([]string, 0, len(row.DimensionValues))
		for _, dv := range row.DimensionValues {
			if dv == nil {
				dims = append(dims, "")
				continue
			}
			dims = append(dims, dv.Value)
		}
		metrics := make([]string, 0, len(row.MetricValues))
		for _, mv := range row.MetricValues {
			if mv == nil {
				metrics = append(metrics, "")
				continue
			}
			metrics = append(metrics, mv.Value)
		}
		out = append(out, formattedRow{
			Dimensions: dims,
			Metrics:    metrics,
		})
	}
	return out
}

func formatMetadata(meta *analyticsdata.ResponseMetaData) *formattedMetadata {
	if meta == nil {
		return nil
	}
	formatted := &formattedMetadata{
		CurrencyCode:          meta.CurrencyCode,
		TimeZone:              meta.TimeZone,
		EmptyReason:           meta.EmptyReason,
		SubjectToThresholding: meta.SubjectToThresholding,
		DataLossFromOtherRow:  meta.DataLossFromOtherRow,
	}
	if *formatted == (formattedMetadata{}) {
		return nil
	}
	return formatted
}

func formatPropertyQuota(quota *analyticsdata.PropertyQuota) *formattedPropertyQuota {
	if quota == nil {
		return nil
	}
	formatted := &formattedPropertyQuota{
		ConcurrentRequests:                    formatQuotaStatus(quota.ConcurrentRequests),
		PotentiallyThresholdedRequestsPerHour: formatQuotaStatus(quota.PotentiallyThresholdedRequestsPerHour),
		ServerErrorsPerProjectPerHour:         formatQuotaStatus(quota.ServerErrorsPerProjectPerHour),
		TokensPerDay:                          formatQuotaStatus(quota.TokensPerDay),
		TokensPerHour:                         formatQuotaStatus(quota.TokensPerHour),
		TokensPerProjectPerHour:               formatQuotaStatus(quota.TokensPerProjectPerHour),
	}
	if *formatted == (formattedPropertyQuota{}) {
		return nil
	}
	return formatted
}

func formatQuotaStatus(status *analyticsdata.QuotaStatus) *formattedQuotaStatus {
	if status == nil {
		return nil
	}
	return &formattedQuotaStatus{
		Consumed:  status.Consumed,
		Remaining: status.Remaining,
	}
}
