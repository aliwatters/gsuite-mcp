package docs

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Docs tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	registerDocsCoreTools(s)
	registerDocsFormattingTools(s)
	registerDocsEnhancedTools(s)
	registerDocsNamedRangesTools(s)
}

// registerDocsCoreTools registers Phase 1 Docs tools: create, read, write, insert, replace.
func registerDocsCoreTools(s *mcp.Server) {
	// docs_create - Create a new Google Doc
	s.AddTool(common.NewTool("docs_create",
		common.WithDescription("Create a new Google Doc with the given title."),
		common.WithString("title", common.Required(), common.Description("Document title")),
		common.WithAccountParam(),
	), common.Guard(HandleDocsCreate))

	// docs_get - Get document content
	s.AddTool(common.NewTool("docs_get",
		common.WithDescription("Get the full content of a Google Doc as plain text."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithLargeContentHint(common.WithDriveAccessCheck(HandleDocsGet, "document_id"))))

	// docs_get_metadata - Get document metadata
	s.AddTool(common.NewTool("docs_get_metadata",
		common.WithDescription("Get document metadata (title, revision, word count) without full content."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsGetMetadata, "document_id")))

	// docs_append_text - Append text to document
	s.AddTool(common.NewTool("docs_append_text",
		common.WithDescription("Append text to the end of a Google Doc."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("text", common.Required(), common.Description("Text to append to the document")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsAppendText, "document_id")))

	// docs_insert_text - Insert text at specific location
	s.AddTool(common.NewTool("docs_insert_text",
		common.WithDescription("Insert text at a specific position in a Google Doc."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("text", common.Required(), common.Description("Text to insert")),
		common.WithNumber("index", common.Required(), common.Description("1-based position in document where text will be inserted")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsInsertText, "document_id")))

	// === Docs Extended (Phase 2) ===

	// docs_replace_text - Find and replace text in document
	s.AddTool(common.NewTool("docs_replace_text",
		common.WithDescription("Find and replace all occurrences of text in a Google Doc."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("find_text", common.Required(), common.Description("Text to find")),
		common.WithString("replace_text", common.Description("Text to replace with (empty to delete matches)")),
		common.WithBoolean("match_case", common.Description("Case-sensitive matching (default: false)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsReplaceText, "document_id")))

	// docs_delete_text - Delete text at specified range
	s.AddTool(common.NewTool("docs_delete_text",
		common.WithDescription("Delete text at a specified range in a Google Doc."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("start_index", common.Required(), common.Description("1-based start position (inclusive)")),
		common.WithNumber("end_index", common.Required(), common.Description("1-based end position (exclusive)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsDeleteText, "document_id")))

	// docs_insert_table - Insert a table at specified location
	s.AddTool(common.NewTool("docs_insert_table",
		common.WithDescription("Insert a table at a specified position in a Google Doc."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("rows", common.Required(), common.Description("Number of rows")),
		common.WithNumber("columns", common.Required(), common.Description("Number of columns")),
		common.WithNumber("index", common.Description("1-based position for table insertion (default: 1, beginning of document)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsInsertTable, "document_id")))

	// docs_insert_link - Insert a hyperlink
	s.AddTool(common.NewTool("docs_insert_link",
		common.WithDescription("Insert a hyperlink at a specified position in a Google Doc."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("text", common.Required(), common.Description("Display text for the link")),
		common.WithString("url", common.Required(), common.Description("URL to link to")),
		common.WithNumber("index", common.Required(), common.Description("1-based position where link will be inserted")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsInsertLink, "document_id")))

	// docs_batch_update - Raw batchUpdate for power users
	s.AddTool(common.NewTool("docs_batch_update",
		common.WithDescription("Execute raw batchUpdate requests on a Google Doc. Power user escape hatch for advanced operations."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("requests", common.Required(), common.Description("JSON array of batch update requests (see Google Docs API docs)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsBatchUpdate, "document_id")))

}

// registerDocsFormattingTools registers Phase 3 Docs tools: advanced text and paragraph formatting.
func registerDocsFormattingTools(s *mcp.Server) {
	// docs_format_text - Apply text formatting
	s.AddTool(common.NewTool("docs_format_text",
		common.WithDescription("Apply formatting (bold, italic, underline, font, size, color) to text range."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("start_index", common.Required(), common.Description("1-based start position (inclusive)")),
		common.WithNumber("end_index", common.Required(), common.Description("1-based end position (exclusive)")),
		common.WithBoolean("bold", common.Description("Apply bold formatting")),
		common.WithBoolean("italic", common.Description("Apply italic formatting")),
		common.WithBoolean("underline", common.Description("Apply underline formatting")),
		common.WithBoolean("strikethrough", common.Description("Apply strikethrough formatting")),
		common.WithBoolean("small_caps", common.Description("Apply small caps formatting")),
		common.WithString("font_family", common.Description("Font family name (e.g., 'Arial', 'Times New Roman')")),
		common.WithNumber("font_weight", common.Description("Font weight (100-900, e.g., 400=normal, 700=bold)")),
		common.WithNumber("font_size", common.Description("Font size in points (e.g., 12, 14, 16)")),
		common.WithString("foreground_color", common.Description("Text color as hex (e.g., '#FF0000' or 'FF0000')")),
		common.WithString("background_color", common.Description("Background/highlight color as hex")),
		common.WithString("baseline_offset", common.Description("Vertical offset: NONE, SUPERSCRIPT, or SUBSCRIPT")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsFormatText, "document_id")))

	// docs_clear_formatting - Remove text formatting
	s.AddTool(common.NewTool("docs_clear_formatting",
		common.WithDescription("Remove formatting from text range."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("start_index", common.Required(), common.Description("1-based start position (inclusive)")),
		common.WithNumber("end_index", common.Required(), common.Description("1-based end position (exclusive)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsClearFormatting, "document_id")))

	// docs_set_paragraph_style - Set paragraph formatting
	s.AddTool(common.NewTool("docs_set_paragraph_style",
		common.WithDescription("Set alignment, spacing, indentation, and heading styles for paragraphs."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("start_index", common.Required(), common.Description("1-based start position (inclusive)")),
		common.WithNumber("end_index", common.Required(), common.Description("1-based end position (exclusive)")),
		common.WithString("alignment", common.Description("Text alignment: START, CENTER, END, JUSTIFIED")),
		common.WithString("named_style_type", common.Description("Style type: NORMAL_TEXT, TITLE, SUBTITLE, HEADING_1 through HEADING_6")),
		common.WithNumber("line_spacing", common.Description("Line spacing percentage (100=single, 150=1.5, 200=double)")),
		common.WithNumber("indent_start", common.Description("Start indentation in points")),
		common.WithNumber("indent_end", common.Description("End indentation in points")),
		common.WithNumber("indent_first_line", common.Description("First line indentation in points")),
		common.WithNumber("space_above", common.Description("Space above paragraph in points")),
		common.WithNumber("space_below", common.Description("Space below paragraph in points")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsSetParagraphStyle, "document_id")))

	// docs_create_list - Create bulleted or numbered list
	s.AddTool(common.NewTool("docs_create_list",
		common.WithDescription("Convert text to bulleted/numbered list."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("start_index", common.Required(), common.Description("1-based start position (inclusive)")),
		common.WithNumber("end_index", common.Required(), common.Description("1-based end position (exclusive)")),
		common.WithString("bullet_preset", common.Description("Bullet preset (default: BULLET_DISC_CIRCLE_SQUARE). Use NUMBERED_DECIMAL_ALPHA_ROMAN for numbered lists.")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsCreateList, "document_id")))

	// docs_remove_list - Remove list formatting
	s.AddTool(common.NewTool("docs_remove_list",
		common.WithDescription("Remove bullets/numbering from paragraphs."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("start_index", common.Required(), common.Description("1-based start position (inclusive)")),
		common.WithNumber("end_index", common.Required(), common.Description("1-based end position (exclusive)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsRemoveList, "document_id")))

	// docs_insert_page_break - Insert page break
	s.AddTool(common.NewTool("docs_insert_page_break",
		common.WithDescription("Insert page break at position."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithNumber("index", common.Required(), common.Description("1-based position in document")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsInsertPageBreak, "document_id")))

	// docs_insert_image - Insert inline image from URL
	s.AddTool(common.NewTool("docs_insert_image",
		common.WithDescription("Insert image from URL."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("uri", common.Required(), common.Description("Public URL of the image (PNG, JPEG, or GIF, max 50MB)")),
		common.WithNumber("index", common.Required(), common.Description("1-based position in document")),
		common.WithNumber("width", common.Description("Image width in points (aspect ratio preserved if only one dimension set)")),
		common.WithNumber("height", common.Description("Image height in points")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsInsertImage, "document_id")))

	// docs_create_header - Create document header
	s.AddTool(common.NewTool("docs_create_header",
		common.WithDescription("Add/update document header."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("content", common.Description("Optional text content for the header")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsCreateHeader, "document_id")))

	// docs_create_footer - Create document footer
	s.AddTool(common.NewTool("docs_create_footer",
		common.WithDescription("Add/update document footer."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("content", common.Description("Optional text content for the footer")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsCreateFooter, "document_id")))

}

// registerDocsEnhancedTools registers Phase 4 Docs tools: structure, markdown, find-replace, export, import.
func registerDocsEnhancedTools(s *mcp.Server) {
	// docs_get_structure - Get document structure with character indices
	s.AddTool(common.NewTool("docs_get_structure",
		common.WithDescription("Get document structure with paragraph boundaries and character indices. Returns element types, named styles, and text previews with real Google Docs indexes for use with batch_update and format_text."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsGetStructure, "document_id")))

	// docs_get_as_markdown - Export document as markdown
	s.AddTool(common.NewTool("docs_get_as_markdown",
		common.WithDescription("Get document content as clean markdown. Converts headings, bold, italic, links, lists, and tables to markdown format. Ideal for AI consumption."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithLargeContentHint(common.WithDriveAccessCheck(HandleDocsGetAsMarkdown, "document_id"))))

	// docs_find_and_replace - Find and replace with case sensitivity control
	s.AddTool(common.NewTool("docs_find_and_replace",
		common.WithDescription("Search and replace text across a Google Doc. Replaces all occurrences of find_text with replace_text."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("find_text", common.Required(), common.Description("Text to find in the document")),
		common.WithString("replace_text", common.Description("Text to replace with (empty to delete matches)")),
		common.WithBoolean("match_case", common.Description("Case-sensitive matching (default: true)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsFindAndReplace, "document_id")))

	// docs_export_to_pdf - Export document to PDF
	s.AddTool(common.NewTool("docs_export_to_pdf",
		common.WithDescription("Export a Google Doc, Sheet, or Slides presentation to PDF. Returns base64-encoded PDF content."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs/Sheets/Slides URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsExportToPDF, "document_id")))

	// docs_format_by_find - Format text by finding it (no position math needed)
	s.AddTool(common.NewTool("docs_format_by_find",
		common.WithDescription("Find text in a Google Doc and apply formatting to all matches. Resolves real document indexes internally so you never need to calculate character positions."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("find_text", common.Required(), common.Description("Text to find in the document")),
		common.WithBoolean("match_case", common.Description("Case-sensitive matching (default: true)")),
		common.WithBoolean("match_all", common.Description("Format all occurrences or just the first (default: true)")),
		common.WithBoolean("bold", common.Description("Apply bold formatting")),
		common.WithBoolean("italic", common.Description("Apply italic formatting")),
		common.WithBoolean("underline", common.Description("Apply underline formatting")),
		common.WithBoolean("strikethrough", common.Description("Apply strikethrough formatting")),
		common.WithBoolean("small_caps", common.Description("Apply small caps formatting")),
		common.WithString("font_family", common.Description("Font family name (e.g., 'Arial', 'Times New Roman')")),
		common.WithNumber("font_size", common.Description("Font size in points (e.g., 12, 14, 16)")),
		common.WithString("foreground_color", common.Description("Text color as hex (e.g., '#FF0000' or 'FF0000')")),
		common.WithString("background_color", common.Description("Background/highlight color as hex")),
		common.WithString("baseline_offset", common.Description("Vertical offset: NONE, SUPERSCRIPT, or SUBSCRIPT")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsFormatByFind, "document_id")))

	// docs_import_to_google_doc - Import file as Google Doc
	s.AddTool(common.NewTool("docs_import_to_google_doc",
		common.WithDescription("Convert uploaded content (text, HTML, markdown) to a native Google Doc. Creates a new Google Doc with the provided content."),
		common.WithString("title", common.Required(), common.Description("Title for the new Google Doc")),
		common.WithString("content", common.Required(), common.Description("Content to import (plain text, HTML, or markdown)")),
		common.WithString("content_type", common.Description("MIME type of content: text/plain (default), text/html, text/markdown")),
		common.WithString("parent_id", common.Description("Parent folder ID or URL to place the new document in")),
		common.WithAccountParam(),
	), common.Guard(HandleDocsImportToGoogleDoc))

}

// registerDocsNamedRangesTools registers Phase 5 Docs tools: named ranges and suggested edits.
func registerDocsNamedRangesTools(s *mcp.Server) {
	// docs_list_named_ranges - List all named ranges
	s.AddTool(common.NewTool("docs_list_named_ranges",
		common.WithDescription("List all named ranges in a Google Doc. Named ranges are stable anchors for programmatic editing that survive text changes."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsListNamedRanges, "document_id")))

	// docs_create_named_range - Create a named range
	s.AddTool(common.NewTool("docs_create_named_range",
		common.WithDescription("Create a named range in a Google Doc. Named ranges provide stable anchors for programmatic editing — they track position even as the document changes."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("name", common.Required(), common.Description("Name for the range (does not need to be unique)")),
		common.WithNumber("start_index", common.Required(), common.Description("1-based start position (inclusive)")),
		common.WithNumber("end_index", common.Required(), common.Description("1-based end position (exclusive)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsCreateNamedRange, "document_id")))

	// docs_delete_named_range - Delete a named range
	s.AddTool(common.NewTool("docs_delete_named_range",
		common.WithDescription("Delete a named range from a Google Doc by its ID."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithString("named_range_id", common.Required(), common.Description("ID of the named range to delete (from docs_list_named_ranges)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsDeleteNamedRange, "document_id")))

	// docs_get_suggested_edits - Get suggested edits
	s.AddTool(common.NewTool("docs_get_suggested_edits",
		common.WithDescription("Get all suggested edits (insertions, deletions, formatting changes) in a Google Doc. Returns each suggestion with its ID, type, content, and position."),
		common.WithString("document_id", common.Required(), common.Description("Document ID or full Google Docs URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleDocsGetSuggestedEdits, "document_id")))
}
