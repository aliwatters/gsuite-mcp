package sheets

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Sheets tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	registerSheetsCoreTools(s)
	registerSheetsFormattingTools(s)
	registerSheetsChartsTools(s)
}

// registerSheetsCoreTools registers Phases 1 and 2 Sheets tools: read, write, and basic operations.
func registerSheetsCoreTools(s *mcp.Server) {
	// sheets_get - Get spreadsheet metadata
	s.AddTool(common.NewTool("sheets_get",
		common.WithDescription("Get spreadsheet metadata including title, sheets list, and properties."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsGet, "spreadsheet_id")))

	// sheets_read - Read cell values from range
	s.AddTool(common.NewTool("sheets_read",
		common.WithDescription("Read cell values from a range using A1 notation."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithString("range", common.Required(), common.Description("A1 notation range (e.g., 'Sheet1!A1:C10', 'A1:B5')")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsRead, "spreadsheet_id")))

	// sheets_write - Write values to cell range
	s.AddTool(common.NewTool("sheets_write",
		common.WithDescription("Write values to a cell range. Values are parsed as formulas when using USER_ENTERED."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithString("range", common.Required(), common.Description("A1 notation range (e.g., 'Sheet1!A1:C3')")),
		common.WithArray("values", common.Required(), common.Description("2D array of values (rows of cells)")),
		common.WithString("value_input_option", common.Description("How to interpret input: RAW (as-is) or USER_ENTERED (parse formulas, default)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsWrite, "spreadsheet_id")))

	// sheets_append - Append rows to sheet
	s.AddTool(common.NewTool("sheets_append",
		common.WithDescription("Append rows after the last row of a table. New rows are inserted below existing data."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithString("range", common.Required(), common.Description("A1 notation range identifying the table (e.g., 'Sheet1!A:C')")),
		common.WithArray("values", common.Required(), common.Description("2D array of values (rows to append)")),
		common.WithString("value_input_option", common.Description("How to interpret input: RAW or USER_ENTERED (default)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsAppend, "spreadsheet_id")))

	// === Sheets Extended (Phase 2) ===

	// sheets_create - Create new spreadsheet
	s.AddTool(common.NewTool("sheets_create",
		common.WithDescription("Create a new Google Sheets spreadsheet."),
		common.WithString("title", common.Required(), common.Description("Title for the new spreadsheet")),
		common.WithAccountParam(),
	), common.Guard(HandleSheetsCreate))

	// sheets_batch_read - Read multiple ranges at once
	s.AddTool(common.NewTool("sheets_batch_read",
		common.WithDescription("Read multiple ranges from a spreadsheet in one request."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithArray("ranges", common.Required(), common.Description("Array of A1 notation ranges to read")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsBatchRead, "spreadsheet_id")))

	// sheets_batch_write - Write to multiple ranges at once
	s.AddTool(common.NewTool("sheets_batch_write",
		common.WithDescription("Write to multiple ranges in one request."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithArray("data", common.Required(), common.Description("Array of {range, values} objects")),
		common.WithString("value_input_option", common.Description("How to interpret input: RAW or USER_ENTERED (default)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsBatchWrite, "spreadsheet_id")))

	// sheets_clear - Clear cell range
	s.AddTool(common.NewTool("sheets_clear",
		common.WithDescription("Clear values from a cell range (removes values but keeps formatting)."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithString("range", common.Required(), common.Description("A1 notation range to clear (e.g., 'Sheet1!A1:C10')")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsClear, "spreadsheet_id")))

}

// registerSheetsFormattingTools registers Phase 3 Sheets tools: formatting and data validation.
func registerSheetsFormattingTools(s *mcp.Server) {
	// sheets_format_cells - Apply formatting to cell range
	s.AddTool(common.NewTool("sheets_format_cells",
		common.WithDescription("Apply formatting to a cell range: background color, font, bold, italic, number format, alignment."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithNumber("sheet_id", common.Required(), common.Description("Numeric sheet ID (from sheets_get response)")),
		common.WithNumber("start_row", common.Required(), common.Description("Start row index (0-based)")),
		common.WithNumber("start_col", common.Required(), common.Description("Start column index (0-based)")),
		common.WithNumber("end_row", common.Required(), common.Description("End row index (0-based, exclusive)")),
		common.WithNumber("end_col", common.Required(), common.Description("End column index (0-based, exclusive)")),
		common.WithString("background_color", common.Description("Background color as hex (e.g., '#FF0000' or 'FF0000')")),
		common.WithBoolean("bold", common.Description("Bold text")),
		common.WithBoolean("italic", common.Description("Italic text")),
		common.WithBoolean("underline", common.Description("Underline text")),
		common.WithBoolean("strikethrough", common.Description("Strikethrough text")),
		common.WithString("font_family", common.Description("Font family (e.g., 'Arial', 'Times New Roman')")),
		common.WithNumber("font_size", common.Description("Font size in points")),
		common.WithString("foreground_color", common.Description("Text color as hex (e.g., '#0000FF')")),
		common.WithString("number_format", common.Description("Number format pattern (e.g., '#,##0.00', 'yyyy-mm-dd')")),
		common.WithString("number_format_type", common.Description("Format type: TEXT, NUMBER, PERCENT, CURRENCY, DATE, TIME, DATE_TIME, SCIENTIFIC")),
		common.WithString("horizontal_alignment", common.Description("Horizontal alignment: LEFT, CENTER, RIGHT")),
		common.WithString("vertical_alignment", common.Description("Vertical alignment: TOP, MIDDLE, BOTTOM")),
		common.WithString("wrap_strategy", common.Description("Text wrap: OVERFLOW_CELL, LEGACY_WRAP, CLIP, WRAP")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsFormatCells, "spreadsheet_id")))

	// sheets_add_conditional_format - Add conditional formatting rule
	s.AddTool(common.NewTool("sheets_add_conditional_format",
		common.WithDescription("Add a conditional formatting rule (boolean or gradient) to a cell range."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithNumber("sheet_id", common.Required(), common.Description("Numeric sheet ID")),
		common.WithNumber("start_row", common.Required(), common.Description("Start row index (0-based)")),
		common.WithNumber("start_col", common.Required(), common.Description("Start column index (0-based)")),
		common.WithNumber("end_row", common.Required(), common.Description("End row index (0-based, exclusive)")),
		common.WithNumber("end_col", common.Required(), common.Description("End column index (0-based, exclusive)")),
		common.WithString("rule_type", common.Required(), common.Description("Rule type: BOOLEAN or GRADIENT")),
		// Boolean rule params
		common.WithString("condition_type", common.Description("Condition type for BOOLEAN rules (e.g., NUMBER_GREATER, TEXT_CONTAINS, CUSTOM_FORMULA)")),
		common.WithArray("condition_values", common.Description("Condition values (array of strings)")),
		common.WithString("format_background_color", common.Description("Background color for matching cells (hex)")),
		common.WithString("format_text_color", common.Description("Text color for matching cells (hex)")),
		common.WithBoolean("format_bold", common.Description("Bold for matching cells")),
		common.WithBoolean("format_italic", common.Description("Italic for matching cells")),
		// Gradient rule params
		common.WithString("min_color", common.Description("Gradient min color (hex)")),
		common.WithString("min_type", common.Description("Gradient min type: MIN, NUMBER, PERCENT, PERCENTILE")),
		common.WithString("min_value", common.Description("Gradient min value")),
		common.WithString("mid_color", common.Description("Gradient midpoint color (hex, optional)")),
		common.WithString("mid_type", common.Description("Gradient mid type: NUMBER, PERCENT, PERCENTILE")),
		common.WithString("mid_value", common.Description("Gradient mid value")),
		common.WithString("max_color", common.Description("Gradient max color (hex)")),
		common.WithString("max_type", common.Description("Gradient max type: MAX, NUMBER, PERCENT, PERCENTILE")),
		common.WithString("max_value", common.Description("Gradient max value")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsAddConditionalFormat, "spreadsheet_id")))

	// sheets_add_data_validation - Add data validation rules
	s.AddTool(common.NewTool("sheets_add_data_validation",
		common.WithDescription("Add data validation to a cell range (dropdowns, number constraints, custom formulas)."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithNumber("sheet_id", common.Required(), common.Description("Numeric sheet ID")),
		common.WithNumber("start_row", common.Required(), common.Description("Start row index (0-based)")),
		common.WithNumber("start_col", common.Required(), common.Description("Start column index (0-based)")),
		common.WithNumber("end_row", common.Required(), common.Description("End row index (0-based, exclusive)")),
		common.WithNumber("end_col", common.Required(), common.Description("End column index (0-based, exclusive)")),
		common.WithString("validation_type", common.Required(), common.Description("Validation type: ONE_OF_LIST, ONE_OF_RANGE, NUMBER_BETWEEN, NUMBER_GREATER, TEXT_CONTAINS, CUSTOM_FORMULA, etc.")),
		common.WithArray("values", common.Description("Validation values (e.g., dropdown options for ONE_OF_LIST, or [min, max] for NUMBER_BETWEEN)")),
		common.WithBoolean("strict", common.Description("Reject invalid input (default: true)")),
		common.WithBoolean("show_dropdown", common.Description("Show dropdown UI for list validations (default: true)")),
		common.WithString("input_message", common.Description("Help text shown when cell is selected")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsAddDataValidation, "spreadsheet_id")))

}

// registerSheetsChartsTools registers Phase 3 Sheets tools: charts, pivot tables, and batch updates.
func registerSheetsChartsTools(s *mcp.Server) {
	// sheets_create_chart - Create embedded chart
	s.AddTool(common.NewTool("sheets_create_chart",
		common.WithDescription("Create an embedded chart from spreadsheet data."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithString("chart_type", common.Required(), common.Description("Chart type: BAR, LINE, AREA, COLUMN, SCATTER, COMBO, STEPPED_AREA, PIE")),
		common.WithNumber("sheet_id", common.Required(), common.Description("Sheet ID containing source data")),
		common.WithNumber("start_row", common.Required(), common.Description("Source data start row (0-based)")),
		common.WithNumber("start_col", common.Required(), common.Description("Source data start column (0-based)")),
		common.WithNumber("end_row", common.Required(), common.Description("Source data end row (0-based, exclusive)")),
		common.WithNumber("end_col", common.Required(), common.Description("Source data end column (0-based, exclusive)")),
		common.WithString("title", common.Description("Chart title")),
		common.WithString("legend_position", common.Description("Legend position: BOTTOM_LEGEND, LEFT_LEGEND, RIGHT_LEGEND, TOP_LEGEND, NO_LEGEND")),
		common.WithNumber("anchor_row", common.Description("Row index for chart placement (default: 0)")),
		common.WithNumber("anchor_col", common.Description("Column index for chart placement (default: 0)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsCreateChart, "spreadsheet_id")))

	// sheets_update_chart - Update existing chart
	s.AddTool(common.NewTool("sheets_update_chart",
		common.WithDescription("Update an existing embedded chart's title or type."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithNumber("chart_id", common.Required(), common.Description("Chart ID (from sheets_create_chart response)")),
		common.WithString("title", common.Description("New chart title")),
		common.WithString("chart_type", common.Description("New chart type: BAR, LINE, AREA, COLUMN, SCATTER, COMBO, STEPPED_AREA, PIE")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsUpdateChart, "spreadsheet_id")))

	// sheets_delete_chart - Delete embedded chart
	s.AddTool(common.NewTool("sheets_delete_chart",
		common.WithDescription("Delete an embedded chart from a spreadsheet."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithNumber("chart_id", common.Required(), common.Description("Chart ID to delete")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsDeleteChart, "spreadsheet_id")))

	// sheets_create_pivot_table - Create pivot table
	s.AddTool(common.NewTool("sheets_create_pivot_table",
		common.WithDescription("Create a pivot table for data summarization."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithNumber("source_sheet_id", common.Required(), common.Description("Sheet ID containing source data")),
		common.WithNumber("start_row", common.Required(), common.Description("Source data start row (0-based)")),
		common.WithNumber("start_col", common.Required(), common.Description("Source data start column (0-based)")),
		common.WithNumber("end_row", common.Required(), common.Description("Source data end row (0-based, exclusive)")),
		common.WithNumber("end_col", common.Required(), common.Description("Source data end column (0-based, exclusive)")),
		common.WithNumber("target_sheet_id", common.Required(), common.Description("Sheet ID where pivot table is placed")),
		common.WithNumber("target_row", common.Description("Target row for pivot table (default: 0)")),
		common.WithNumber("target_col", common.Description("Target column for pivot table (default: 0)")),
		common.WithArray("row_source_columns", common.Description("Array of column offsets (0-based) for row grouping")),
		common.WithArray("col_source_columns", common.Description("Array of column offsets (0-based) for column grouping")),
		common.WithArray("value_columns", common.Description("Array of {column, summarize_function} objects. summarize_function: SUM, COUNTA, COUNT, AVERAGE, MAX, MIN, CUSTOM")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsCreatePivotTable, "spreadsheet_id")))

	// sheets_batch_update - Raw batchUpdate for power users
	s.AddTool(common.NewTool("sheets_batch_update",
		common.WithDescription("Execute raw batchUpdate requests on a spreadsheet. Power user escape hatch for advanced operations."),
		common.WithString("spreadsheet_id", common.Required(), common.Description("Spreadsheet ID or full Google Sheets URL")),
		common.WithString("requests", common.Required(), common.Description("JSON array of batch update requests (see Google Sheets API docs)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSheetsBatchUpdateSpreadsheet, "spreadsheet_id")))
}
