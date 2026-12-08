package appsscript

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers Apps Script tools. Call this only when features.apps_script is enabled.
func RegisterTools(s *mcp.Server) {
	s.AddTool(common.NewTool("appsscript_provision_recipe",
		common.WithDescription("Create a private standalone Apps Script project from a built-in recipe or custom source, or update a project by script_id. account is required and is never defaulted. Omitting script_id always creates a new project. An existing script_id whose files already match is left unchanged. Replacing differences requires confirm_update_active because execution history cannot rule out an installed trigger. dry_run returns the plan and does not write. Source is read back after a write. This tool does not call scripts.run and does not install triggers."),
		common.WithString("account", common.Required(), common.Description("Account email. Required. Apps Script tools do not fall back to the default account.")),
		common.WithString("recipe", common.Description("Built-in recipe name. gmail-newsletter-retention uploads that recipe and the Gmail advanced service. Omit recipe to pass source or files instead. Do not pass both.")),
		common.WithString("title", common.Description("Project title. Defaults to the recipe title, for example Gmail Newsletter Retention. Rejected when empty or when it contains an email address.")),
		common.WithString("time_zone", common.Description("IANA time zone for appsscript.json, validated with the Go time zone database. Defaults to UTC.")),
		common.WithString("script_id", common.Description("Existing Apps Script project id for an idempotent retry or update. Example: script-id-123. Never inferred from the title.")),
		common.WithBoolean("confirm_update_active", common.Description("Required before replacing differing files in an existing project. Review its contents and triggers first. Default false.")),
		common.WithBoolean("dry_run", common.Description("Validate, verify the account, and return the planned files. When script_id is set, also read the existing project. Makes no write calls. Default false.")),
		common.WithString("source", common.Description("Custom recipe only: Code.gs source. Do not combine with recipe or files.")),
		common.WithArray("files", common.Description("Custom recipe only: files as objects {name, type, source}. type is SERVER_JS or HTML. The manifest is generated and must not be included.")),
		common.WithString("advanced_services", common.Description("Custom recipe only: JSON array or comma-separated userSymbol:serviceId:version entries. Example JSON: [{\"user_symbol\":\"Gmail\",\"service_id\":\"gmail\",\"version\":\"v1\"}]. Example list: Gmail:gmail:v1")),
	), common.Guard(HandleAppsScriptProvisionRecipe))

	s.AddTool(common.NewTool("appsscript_get_project",
		common.WithDescription("Read one Apps Script project. Returns metadata, the editor URL, file names, types, and SHA-256 hashes, plus the parsed manifest. account and script_id are required. Set include_source true to include file source. This tool does not modify the project."),
		common.WithString("account", common.Required(), common.Description("Account email. Required. Apps Script tools do not fall back to the default account.")),
		common.WithString("script_id", common.Required(), common.Description("Apps Script project id. Example: script-id-123.")),
		common.WithBoolean("include_source", common.Description("Include file source in the response. Default false, which returns hashes only.")),
	), common.Guard(HandleAppsScriptGetProject))

	s.AddTool(common.NewTool("appsscript_list_executions",
		common.WithDescription("List recent executions for one Apps Script project, including function name, process type, status, start time, and duration. Use it to confirm a TIME_DRIVEN run or inspect a failure. account and script_id are required. This tool does not run the script."),
		common.WithString("account", common.Required(), common.Description("Account email. Required. Apps Script tools do not fall back to the default account.")),
		common.WithString("script_id", common.Required(), common.Description("Apps Script project id. Example: script-id-123.")),
		common.WithArray("process_types", common.Description("Optional process types, for example TIME_DRIVEN or EDITOR. Also accepts a comma-separated string."), common.WithStringItems()),
		common.WithArray("statuses", common.Description("Optional process statuses, for example COMPLETED, FAILED, or RUNNING. Also accepts a comma-separated string."), common.WithStringItems()),
		common.WithNumber("page_size", common.Description("Page size from 1 to 200. Default 20.")),
		common.WithString("page_token", common.Description("Page token from a previous appsscript_list_executions response.")),
	), common.Guard(HandleAppsScriptListExecutions))
}
