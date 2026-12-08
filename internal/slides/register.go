package slides

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Slides tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// === Slides Read (Phase 1) ===

	// slides_get_presentation - Get presentation metadata and slide list
	s.AddTool(common.NewTool("slides_get_presentation",
		common.WithDescription("Get a Google Slides presentation's metadata, slide list with text previews, and structure."),
		common.WithString("presentation_id", common.Required(), common.Description("Presentation ID or full Google Slides URL")),
		common.WithAccountParam(),
	), common.Guard(common.WithLargeContentHint(common.WithDriveAccessCheck(HandleSlidesGetPresentation, "presentation_id"))))

	// slides_get_page - Get a single slide/page with full element details
	s.AddTool(common.NewTool("slides_get_page",
		common.WithDescription("Get full details of a single slide including all elements (shapes, images, tables, text)."),
		common.WithString("presentation_id", common.Required(), common.Description("Presentation ID or full Google Slides URL")),
		common.WithString("page_id", common.Required(), common.Description("Page/slide object ID (from slides_get_presentation response)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSlidesGetPage, "presentation_id")))

	// slides_get_thumbnail - Get slide thumbnail image URL
	s.AddTool(common.NewTool("slides_get_thumbnail",
		common.WithDescription("Get a thumbnail image URL for a slide. Returns a temporary URL to a PNG image."),
		common.WithString("presentation_id", common.Required(), common.Description("Presentation ID or full Google Slides URL")),
		common.WithString("page_id", common.Required(), common.Description("Page/slide object ID")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSlidesGetThumbnail, "presentation_id")))

	// === Slides Write (Phase 2) ===

	// slides_create - Create a new presentation
	s.AddTool(common.NewTool("slides_create",
		common.WithDescription("Create a new Google Slides presentation with the given title."),
		common.WithString("title", common.Required(), common.Description("Presentation title")),
		common.WithAccountParam(),
	), common.Guard(HandleSlidesCreate))

	// slides_batch_update - Batch update presentation
	s.AddTool(common.NewTool("slides_batch_update",
		common.WithDescription("Execute batch update requests on a Google Slides presentation. Power user escape hatch for adding/modifying/deleting slides, text, shapes, and images. See Google Slides API batchUpdate documentation for request format."),
		common.WithString("presentation_id", common.Required(), common.Description("Presentation ID or full Google Slides URL")),
		common.WithString("requests", common.Required(), common.Description("JSON array of batch update requests (see Google Slides API docs)")),
		common.WithAccountParam(),
	), common.Guard(common.WithDriveAccessCheck(HandleSlidesBatchUpdate, "presentation_id")))
}
