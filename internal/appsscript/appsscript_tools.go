package appsscript

import "github.com/aliwatters/gsuite-mcp/internal/common"

var (
	HandleAppsScriptProvisionRecipe = common.WrapHandler[AppsScriptService](TestableAppsScriptProvisionRecipe)
	HandleAppsScriptGetProject      = common.WrapHandler[AppsScriptService](TestableAppsScriptGetProject)
	HandleAppsScriptListExecutions  = common.WrapHandler[AppsScriptService](TestableAppsScriptListExecutions)
)
