package appsscript

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	scriptapi "google.golang.org/api/script/v1"
)

// TestableAppsScriptProvisionRecipe creates or updates a standalone Apps Script project.
func TestableAppsScriptProvisionRecipe(ctx context.Context, request mcp.CallToolRequest, deps *AppsScriptHandlerDeps) (*mcp.CallToolResult, error) {
	account, errResult := explicitAccount(request)
	if errResult != nil {
		return errResult, nil
	}
	req, errResult := parseProvisionRequest(request.GetArguments())
	if errResult != nil {
		return errResult, nil
	}
	plan, err := assembleRecipe(req)
	if err != nil {
		log.Printf("[appsscript] account=%q invalid recipe: %v", account, err)
		return mcp.NewToolResultError(err.Error()), nil
	}
	verified, srv, errResult := verifiedService(ctx, request, deps, account)
	if errResult != nil {
		return errResult, nil
	}
	if req.DryRun {
		return dryRun(ctx, srv, verified, req, plan)
	}
	if req.ScriptID == "" {
		return createProject(ctx, srv, verified, plan)
	}
	return updateProject(ctx, srv, verified, req, plan)
}

func verifiedService(ctx context.Context, request mcp.CallToolRequest, deps *AppsScriptHandlerDeps, account string) (string, AppsScriptService, *mcp.CallToolResult) {
	srv, errResult, ok := ResolveAppsScriptServiceOrError(ctx, request, deps)
	if !ok {
		return "", nil, errResult
	}
	verified, err := srv.VerifiedAccount(ctx)
	if err != nil {
		log.Printf("[appsscript] account=%q identity verification failed: %v", account, err)
		return "", nil, mcp.NewToolResultError(fmt.Sprintf("could not verify the authenticated account for %s: %s", account, err.Error()))
	}
	verified = strings.TrimSpace(verified)
	if verified == "" || !strings.EqualFold(verified, account) {
		log.Printf("[appsscript] account mismatch: requested %q verified %q", account, verified)
		return "", nil, mcp.NewToolResultError(fmt.Sprintf("authenticated account %q does not match requested account %q. Pass the account whose token you intend to use. Apps Script tools do not substitute a default account.", verified, account))
	}
	return verified, srv, nil
}

func dryRun(ctx context.Context, srv AppsScriptService, account string, req recipeRequest, plan assembledRecipe) (*mcp.CallToolResult, error) {
	resp := baseResponse(account, plan, "dry_run")
	resp.PlannedAction = "created"
	if req.ScriptID == "" {
		return common.MarshalToolResult(resp)
	}
	project, content, errResult := readProject(ctx, srv, account, req.ScriptID)
	if errResult != nil {
		return errResult, nil
	}
	resp.ScriptID = project.ScriptId
	resp.Title = displayedTitle(project, plan)
	resp.RequestedTitle = requestedTitle(project, plan)
	resp.ParentID = project.ParentId
	resp.EditorURL = editorURL(project.ScriptId)
	match, err := filesMatch(plan.Files, content.Files)
	if err != nil {
		log.Printf("[appsscript] account=%q script_id=%q dry run compare failed: %v", account, req.ScriptID, err)
		return mcp.NewToolResultError(fmt.Sprintf("cannot compare project %s: %v. script_id=%s", req.ScriptID, err, req.ScriptID)), nil
	}
	if match {
		resp.PlannedAction = "unchanged"
		return common.MarshalToolResult(resp)
	}
	decision := updateDecision(ctx, srv, account, req.ScriptID, content, plan)
	if decision.ErrResult != nil {
		return decision.ErrResult, nil
	}
	resp.PlannedAction = decision.PlannedAction
	resp.ConfirmationRequired = decision.NeedsConfirm
	resp.ExistingCode = decision.ExistingCode
	resp.ChangedFiles = decision.Changes
	resp.TriggerStatus = decision.Trigger.Status
	resp.ProcessListError = decision.Trigger.Error
	if decision.NeedsConfirm {
		resp.ConfirmationInstructions = confirmationInstructions
	}
	return common.MarshalToolResult(resp)
}

func createProject(ctx context.Context, srv AppsScriptService, account string, plan assembledRecipe) (*mcp.CallToolResult, error) {
	log.Printf("[appsscript] account=%q creating standalone project", account)
	project, err := srv.CreateProject(ctx, plan.Title)
	if err != nil {
		return formatAPIError("create project", account, "", err), nil
	}
	if project == nil || strings.TrimSpace(project.ScriptId) == "" {
		log.Printf("[appsscript] account=%q create project returned no script_id", account)
		return mcp.NewToolResultError("Apps Script create project returned no script_id"), nil
	}
	scriptID := strings.TrimSpace(project.ScriptId)
	log.Printf("[appsscript] account=%q created script_id=%q", account, scriptID)
	title := plan.Title
	if strings.TrimSpace(project.Title) != "" {
		title = project.Title
	}
	return writeAndVerify(ctx, srv, account, scriptID, title, plan, "created")
}

func updateProject(ctx context.Context, srv AppsScriptService, account string, req recipeRequest, plan assembledRecipe) (*mcp.CallToolResult, error) {
	project, content, errResult := readProject(ctx, srv, account, req.ScriptID)
	if errResult != nil {
		return errResult, nil
	}
	match, err := filesMatch(plan.Files, content.Files)
	if err != nil {
		log.Printf("[appsscript] account=%q script_id=%q compare failed: %v", account, req.ScriptID, err)
		return mcp.NewToolResultError(fmt.Sprintf("cannot compare project %s: %v. script_id=%s", req.ScriptID, err, req.ScriptID)), nil
	}
	if match {
		resp := baseResponse(account, plan, "unchanged")
		resp.ScriptID = project.ScriptId
		resp.Title = displayedTitle(project, plan)
		resp.RequestedTitle = requestedTitle(project, plan)
		resp.ParentID = project.ParentId
		resp.EditorURL = editorURL(project.ScriptId)
		resp.VerifiedReadback = true
		return common.MarshalToolResult(resp)
	}
	decision := updateDecision(ctx, srv, account, req.ScriptID, content, plan)
	if decision.ErrResult != nil {
		return decision.ErrResult, nil
	}
	if decision.NeedsConfirm && !req.ConfirmUpdateActive {
		log.Printf("[appsscript] account=%q script_id=%q update refused: confirmation required (existing_code=%t trigger=%s)", account, req.ScriptID, decision.ExistingCode, decision.Trigger.Status)
		resp := baseResponse(account, plan, "confirmation_required")
		resp.ScriptID = project.ScriptId
		resp.Title = displayedTitle(project, plan)
		resp.RequestedTitle = requestedTitle(project, plan)
		resp.ParentID = project.ParentId
		resp.EditorURL = editorURL(project.ScriptId)
		resp.VerifiedReadback = false
		resp.ConfirmationRequired = true
		resp.ConfirmationInstructions = confirmationInstructions
		resp.ExistingCode = decision.ExistingCode
		resp.ChangedFiles = decision.Changes
		resp.TriggerStatus = decision.Trigger.Status
		resp.ProcessListError = decision.Trigger.Error
		return common.MarshalToolResult(resp)
	}
	return writeAndVerify(ctx, srv, account, project.ScriptId, displayedTitle(project, plan), plan, "updated")
}

type updateChoice struct {
	NeedsConfirm  bool
	ExistingCode  bool
	PlannedAction string
	Changes       []toolChange
	Trigger       triggerInfo
	ErrResult     *mcp.CallToolResult
}

func updateDecision(ctx context.Context, srv AppsScriptService, account, scriptID string, content *scriptapi.Content, plan assembledRecipe) updateChoice {
	changes, err := changedFiles(content.Files, plan.Files)
	if err != nil {
		log.Printf("[appsscript] account=%q script_id=%q diff failed: %v", account, scriptID, err)
		return updateChoice{ErrResult: mcp.NewToolResultError(fmt.Sprintf("cannot diff project %s: %v. script_id=%s", scriptID, err, scriptID))}
	}
	trigger := inspectTriggers(ctx, srv, account, scriptID)
	hasCode := projectHasCode(content)
	needs := hasCode || trigger.NeedsConfirm
	planned := "updated"
	if needs {
		planned = "confirmation_required"
	}
	return updateChoice{
		NeedsConfirm:  needs,
		ExistingCode:  hasCode,
		PlannedAction: planned,
		Changes:       changes,
		Trigger:       trigger,
	}
}

func writeAndVerify(ctx context.Context, srv AppsScriptService, account, scriptID, title string, plan assembledRecipe, action string) (*mcp.CallToolResult, error) {
	if _, err := srv.UpdateContent(ctx, scriptID, &scriptapi.Content{Files: plan.Files}); err != nil {
		return partialWriteError(account, scriptID, "uploading project content", err), nil
	}
	readback, err := srv.GetContent(ctx, scriptID)
	if err != nil {
		return partialWriteError(account, scriptID, "reading back project content", err), nil
	}
	if readback == nil {
		log.Printf("[appsscript] account=%q script_id=%q readback returned an empty response", account, scriptID)
		return partialWriteError(account, scriptID, "reading back project content", nil), nil
	}
	match, err := filesMatch(plan.Files, readback.Files)
	if err != nil || !match {
		detail := mismatchDetail(plan.Files, readback.Files)
		if err != nil {
			detail = err.Error()
		}
		log.Printf("[appsscript] account=%q script_id=%q %s", account, scriptID, detail)
		return partialWriteError(account, scriptID, detail, nil), nil
	}
	resp := baseResponse(account, plan, action)
	resp.ScriptID = scriptID
	resp.Title = title
	resp.EditorURL = editorURL(scriptID)
	resp.VerifiedReadback = true
	if title != plan.Title {
		resp.RequestedTitle = plan.Title
	}
	return common.MarshalToolResult(resp)
}

func readProject(ctx context.Context, srv AppsScriptService, account, scriptID string) (*scriptapi.Project, *scriptapi.Content, *mcp.CallToolResult) {
	project, err := srv.GetProject(ctx, scriptID)
	if err != nil {
		return nil, nil, formatAPIError("get project", account, scriptID, err)
	}
	if project == nil || strings.TrimSpace(project.ScriptId) == "" {
		log.Printf("[appsscript] account=%q script_id=%q get project returned an empty response", account, scriptID)
		return nil, nil, mcp.NewToolResultError("Apps Script get project returned an empty response for script_id=" + scriptID)
	}
	content, err := srv.GetContent(ctx, scriptID)
	if err != nil {
		return nil, nil, formatAPIError("get content", account, scriptID, err)
	}
	if content == nil {
		log.Printf("[appsscript] account=%q script_id=%q get content returned an empty response", account, scriptID)
		return nil, nil, mcp.NewToolResultError("Apps Script get content returned an empty response for script_id=" + scriptID)
	}
	return project, content, nil
}

type triggerInfo struct {
	Status       string
	NeedsConfirm bool
	Error        string
}

func inspectTriggers(ctx context.Context, srv AppsScriptService, account, scriptID string) triggerInfo {
	resp, err := srv.ListScriptProcesses(ctx, scriptID, ProcessListOptions{PageSize: triggerInspectPageSize})
	if err != nil {
		log.Printf("[appsscript] account=%q script_id=%q list processes failed; treating trigger state as unknown: %v", account, scriptID, err)
		message := err.Error()
		if isAccessError(err) {
			message += ". " + AccessGuidance(account)
		}
		return triggerInfo{Status: "unknown", NeedsConfirm: true, Error: message}
	}
	if resp == nil {
		log.Printf("[appsscript] account=%q script_id=%q list processes returned an empty response; treating trigger state as unknown", account, scriptID)
		return triggerInfo{Status: "unknown", NeedsConfirm: true, Error: "Apps Script process list returned an empty response"}
	}
	for _, process := range resp.Processes {
		if process == nil {
			log.Printf("[appsscript] account=%q script_id=%q process list contained a nil process", account, scriptID)
			continue
		}
		if process.ProcessType == "TIME_DRIVEN" || process.ProcessType == "TRIGGER" {
			return triggerInfo{Status: process.ProcessType, NeedsConfirm: true}
		}
		switch process.ProcessStatus {
		case "RUNNING", "PAUSED", "DELAYED":
			return triggerInfo{Status: process.ProcessStatus, NeedsConfirm: true}
		}
	}
	// Execution history cannot rule out an installed trigger that has yet to run.
	return triggerInfo{Status: "unknown", NeedsConfirm: true}
}

func baseResponse(account string, plan assembledRecipe, action string) provisionResponse {
	files := fileInventory(plan.Files, false)
	if files == nil {
		files = []toolFile{}
	}
	summary := plan.Summary
	if summary.AdvancedServices == nil {
		summary.AdvancedServices = []toolService{}
	}
	return provisionResponse{
		Action:            action,
		Account:           account,
		Recipe:            plan.Name,
		Title:             plan.Title,
		Files:             files,
		ManifestSummary:   summary,
		ExecutionPathNote: executionNote(plan.Name),
		NextSteps:         nextSteps(plan.Name),
	}
}

func displayedTitle(project *scriptapi.Project, plan assembledRecipe) string {
	if project != nil && strings.TrimSpace(project.Title) != "" {
		return project.Title
	}
	return plan.Title
}

func requestedTitle(project *scriptapi.Project, plan assembledRecipe) string {
	if project == nil || project.Title == plan.Title {
		return ""
	}
	return plan.Title
}
