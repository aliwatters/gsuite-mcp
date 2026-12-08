package appsscript

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	scriptapi "google.golang.org/api/script/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableAppsScriptGetProject reads project metadata and file hashes.
func TestableAppsScriptGetProject(ctx context.Context, request *mcp.CallToolRequest, deps *AppsScriptHandlerDeps) (*mcp.CallToolResult, error) {
	account, errResult := explicitAccount(request)
	if errResult != nil {
		return errResult, nil
	}
	args := common.Args(request)
	scriptID, scriptSet, errResult := optionalString(args, "script_id")
	if errResult != nil {
		return errResult, nil
	}
	if !scriptSet {
		return common.NewToolResultError("script_id parameter is required"), nil
	}
	scriptID, err := validateScriptID(scriptID, true)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	includeSource, err := parseBool(args, "include_source", false)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	verified, srv, errResult := verifiedService(ctx, request, deps, account)
	if errResult != nil {
		return errResult, nil
	}
	project, content, errResult := readProject(ctx, srv, verified, scriptID)
	if errResult != nil {
		return errResult, nil
	}
	files := fileInventory(content.Files, includeSource)
	if files == nil {
		files = []toolFile{}
	}
	summary, manifestErr := summarizeManifest(content.Files)
	if manifestErr != "" {
		log.Printf("[appsscript] account=%q script_id=%q manifest parse failed: %s", verified, scriptID, manifestErr)
	}
	resp := projectResponse{
		Account:         verified,
		ScriptID:        project.ScriptId,
		Title:           project.Title,
		ParentID:        project.ParentId,
		CreateTime:      project.CreateTime,
		UpdateTime:      project.UpdateTime,
		EditorURL:       editorURL(project.ScriptId),
		Files:           files,
		ManifestSummary: summary,
		ManifestError:   manifestErr,
	}
	return common.MarshalToolResult(resp)
}

// TestableAppsScriptListExecutions lists script process records for one project.
func TestableAppsScriptListExecutions(ctx context.Context, request *mcp.CallToolRequest, deps *AppsScriptHandlerDeps) (*mcp.CallToolResult, error) {
	account, errResult := explicitAccount(request)
	if errResult != nil {
		return errResult, nil
	}
	args := common.Args(request)
	scriptID, scriptSet, errResult := optionalString(args, "script_id")
	if errResult != nil {
		return errResult, nil
	}
	if !scriptSet {
		return common.NewToolResultError("script_id parameter is required"), nil
	}
	scriptID, err := validateScriptID(scriptID, true)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	pageSize, err := parsePageSize(args)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	pageToken, _, errResult := optionalString(args, "page_token")
	if errResult != nil {
		return errResult, nil
	}
	processTypes, err := parseOptionalEnumList(args, "process_types", knownProcessTypes)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	statuses, err := parseOptionalEnumList(args, "statuses", knownProcessStatuses)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	verified, srv, errResult := verifiedService(ctx, request, deps, account)
	if errResult != nil {
		return errResult, nil
	}
	listed, err := srv.ListScriptProcesses(ctx, scriptID, ProcessListOptions{
		PageSize:     pageSize,
		PageToken:    pageToken,
		ProcessTypes: processTypes,
		Statuses:     statuses,
	})
	if err != nil {
		return formatAPIError("list executions", verified, scriptID, err), nil
	}
	if listed == nil {
		log.Printf("[appsscript] account=%q script_id=%q list executions returned an empty response", verified, scriptID)
		return common.NewToolResultError(fmt.Sprintf("Apps Script list executions returned an empty response for script_id=%s", scriptID)), nil
	}
	records := make([]executionRecord, 0, len(listed.Processes))
	for _, process := range listed.Processes {
		if process == nil {
			log.Printf("[appsscript] account=%q script_id=%q execution list contained a nil process", verified, scriptID)
			continue
		}
		records = append(records, executionRecord{
			FunctionName:  process.FunctionName,
			ProcessType:   process.ProcessType,
			ProcessStatus: process.ProcessStatus,
			StartTime:     process.StartTime,
			Duration:      process.Duration,
		})
	}
	return common.MarshalToolResult(executionsResponse{
		Account:       verified,
		ScriptID:      scriptID,
		Executions:    records,
		NextPageToken: listed.NextPageToken,
	})
}

func summarizeManifest(files []*scriptapi.File) (*toolManifest, string) {
	for _, file := range files {
		if file == nil || file.Name != fileNameManifest {
			continue
		}
		var doc manifestDoc
		if err := json.Unmarshal([]byte(file.Source), &doc); err != nil {
			return nil, err.Error()
		}
		summary := toolManifest{
			TimeZone:         doc.TimeZone,
			RuntimeVersion:   doc.RuntimeVersion,
			AdvancedServices: []toolService{},
		}
		if doc.Dependencies != nil {
			for _, spec := range doc.Dependencies.EnabledAdvancedServices {
				summary.AdvancedServices = append(summary.AdvancedServices, toolService{
					UserSymbol: spec.UserSymbol,
					ServiceID:  spec.ServiceID,
					Version:    spec.Version,
				})
			}
		}
		return &summary, ""
	}
	return nil, ""
}
