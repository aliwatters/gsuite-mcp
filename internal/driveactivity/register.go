package driveactivity

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Drive Activity tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// driveactivity_query - Query activity for a Drive item or folder
	s.AddTool(common.NewTool("driveactivity_query",
		common.WithDescription("Query activity history for a Google Drive file or folder. Returns audit trail including who edited, created, moved, renamed, or shared items. Supports filtering by time range and action type."),
		common.WithString("item_id", common.Description("Drive file ID or URL to query activity for (mutually exclusive with folder_id)")),
		common.WithString("folder_id", common.Description("Drive folder ID or URL to query activity for all items within (mutually exclusive with item_id)")),
		common.WithString("filter", common.Description("Filter string (e.g., 'time > \"2024-01-01T00:00:00Z\"', 'detail.action_detail_case:EDIT', 'detail.action_detail_case:(CREATE EDIT)')")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleDriveActivityQuery))
}
