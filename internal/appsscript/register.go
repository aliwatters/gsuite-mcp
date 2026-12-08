package appsscript

import (
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// RegisterTools registers Apps Script tools. Call this only when features.apps_script is enabled.
func RegisterTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("appsscript_provision_recipe",
		mcp.WithDescription("Create or update a private standalone Apps Script project from a built-in recipe or custom source. account is required and is never defaulted. Omitting script_id always creates a new project and never overwrites another project by title. An existing script_id whose files already match is left unchanged. Differing files are not overwritten when the project has code or time-driven/active executions unless confirm_update_active is true. dry_run returns the plan and does not write. Source is read back after a write. This tool does not call scripts.run and does not install triggers."),
		mcp.WithString("account", mcp.Required(), mcp.Description("Account email. Required. Apps Script tools do not fall back to the default account.")),
		mcp.WithString("recipe", mcp.Description("Built-in recipe name. gmail-newsletter-retention uploads that recipe and the Gmail advanced service. Omit recipe to pass source or files instead. Do not pass both.")),
		mcp.WithString("title", mcp.Description("Project title. Defaults to the recipe title, for example Gmail Newsletter Retention. Rejected when empty or when it contains an email address.")),
		mcp.WithString("time_zone", mcp.Description("IANA time zone for appsscript.json, validated with the Go time zone database. Defaults to UTC.")),
		mcp.WithString("script_id", mcp.Description("Existing Apps Script project id for an idempotent retry or update. Example: script-id-123. Never inferred from the title.")),
		mcp.WithBoolean("confirm_update_active", mcp.Description("Required before overwriting a project that already has code, a time-driven or other trigger execution, or an unreadable execution list. Default false.")),
		mcp.WithBoolean("dry_run", mcp.Description("Validate, verify the account, and return the planned files. When script_id is set, also read the existing project. Makes no write calls. Default false.")),
		mcp.WithString("source", mcp.Description("Custom recipe only: Code.gs source. Do not combine with recipe or files.")),
		mcp.WithArray("files", mcp.Description("Custom recipe only: files as objects {name, type, source}. type is SERVER_JS or HTML. The manifest is generated and must not be included.")),
		mcp.WithString("advanced_services", mcp.Description("Custom recipe only: JSON array or comma-separated userSymbol:serviceId:version entries. Example JSON: [{\"user_symbol\":\"Gmail\",\"service_id\":\"gmail\",\"version\":\"v1\"}]. Example list: Gmail:gmail:v1")),
	), HandleAppsScriptProvisionRecipe)

	s.AddTool(mcp.NewTool("appsscript_get_project",
		mcp.WithDescription("Read one Apps Script project. Returns metadata, the editor URL, file names, types, and SHA-256 hashes, plus the parsed manifest. account and script_id are required. Set include_source true to include file source. This tool does not modify the project."),
		mcp.WithString("account", mcp.Required(), mcp.Description("Account email. Required. Apps Script tools do not fall back to the default account.")),
		mcp.WithString("script_id", mcp.Required(), mcp.Description("Apps Script project id. Example: script-id-123.")),
		mcp.WithBoolean("include_source", mcp.Description("Include file source in the response. Default false, which returns hashes only.")),
	), HandleAppsScriptGetProject)

	s.AddTool(mcp.NewTool("appsscript_list_executions",
		mcp.WithDescription("List recent executions for one Apps Script project, including function name, process type, status, start time, and duration. Use it to confirm a TIME_DRIVEN run or inspect a failure. account and script_id are required. This tool does not run the script."),
		mcp.WithString("account", mcp.Required(), mcp.Description("Account email. Required. Apps Script tools do not fall back to the default account.")),
		mcp.WithString("script_id", mcp.Required(), mcp.Description("Apps Script project id. Example: script-id-123.")),
		mcp.WithArray("process_types", mcp.Description("Optional process types, for example TIME_DRIVEN or EDITOR. Also accepts a comma-separated string."), mcp.WithStringItems()),
		mcp.WithArray("statuses", mcp.Description("Optional process statuses, for example COMPLETED, FAILED, or RUNNING. Also accepts a comma-separated string."), mcp.WithStringItems()),
		mcp.WithNumber("page_size", mcp.Description("Page size from 1 to 200. Default 20.")),
		mcp.WithString("page_token", mcp.Description("Page token from a previous appsscript_list_executions response.")),
	), HandleAppsScriptListExecutions)
}
