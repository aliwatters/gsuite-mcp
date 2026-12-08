package forms

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Forms tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// === Forms Read ===

	// forms_get - Get form metadata and structure
	s.AddTool(common.NewTool("forms_get",
		common.WithDescription("Get a Google Form's metadata, questions, and structure including item types and options."),
		common.WithString("form_id", common.Required(), common.Description("Form ID or full Google Forms URL")),
		common.WithAccountParam(),
	), common.Guard(HandleFormsGet))

	// forms_list_responses - List form responses
	s.AddTool(common.NewTool("forms_list_responses",
		common.WithDescription("List all responses submitted to a Google Form."),
		common.WithString("form_id", common.Required(), common.Description("Form ID or full Google Forms URL")),
		common.WithAccountParam(),
	), common.Guard(HandleFormsListResponses))

	// forms_get_response - Get a single form response
	s.AddTool(common.NewTool("forms_get_response",
		common.WithDescription("Get a single response submitted to a Google Form by response ID."),
		common.WithString("form_id", common.Required(), common.Description("Form ID or full Google Forms URL")),
		common.WithString("response_id", common.Required(), common.Description("Response ID (from forms_list_responses)")),
		common.WithAccountParam(),
	), common.Guard(HandleFormsGetResponse))

	// === Forms Write ===

	// forms_create - Create a new form
	s.AddTool(common.NewTool("forms_create",
		common.WithDescription("Create a new Google Form with the given title."),
		common.WithString("title", common.Required(), common.Description("Form title")),
		common.WithAccountParam(),
	), common.Guard(HandleFormsCreate))

	// forms_batch_update - Batch update form
	s.AddTool(common.NewTool("forms_batch_update",
		common.WithDescription("Execute batch update requests on a Google Form. Use to add/update/delete questions, update form info, and modify settings. See Google Forms API batchUpdate documentation for request format."),
		common.WithString("form_id", common.Required(), common.Description("Form ID or full Google Forms URL")),
		common.WithString("requests", common.Required(), common.Description("JSON array of batch update requests (see Google Forms API docs)")),
		common.WithAccountParam(),
	), common.Guard(HandleFormsBatchUpdate))
}
