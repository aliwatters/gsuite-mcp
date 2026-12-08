package appsscript

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/googleapi"
	scriptapi "google.golang.org/api/script/v1"

	"github.com/aliwatters/gsuite-mcp/docs/recipes"
	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestProvisionRequiresExplicitAccount(t *testing.T) {
	cases := []map[string]any{
		{"recipe": recipeGmailNewsletterRetention},
		{"account": "  ", "recipe": recipeGmailNewsletterRetention},
		{"account": nil, "recipe": recipeGmailNewsletterRetention},
		{"account": 12, "recipe": recipeGmailNewsletterRetention},
		nil,
	}
	for _, args := range cases {
		mock := NewMockAppsScriptService()
		result := provision(t, mock, args)
		msg := requireError(t, result)
		if !strings.Contains(msg, "account") || !strings.Contains(strings.ToLower(msg), "fall back") {
			t.Fatalf("args %#v error = %q", args, msg)
		}
		if len(mock.Trace) != 0 || len(mock.CreateCalls) != 0 {
			t.Fatalf("args %#v called the API: %#v", args, mock.Trace)
		}
	}
}

func TestProvisionRejectsAccountMismatchBeforeCreate(t *testing.T) {
	mock := NewMockAppsScriptService()
	result := provision(t, mock, map[string]any{
		"account": "other@example.com",
		"recipe":  recipeGmailNewsletterRetention,
	})
	msg := requireError(t, result)
	if !strings.Contains(msg, "other@example.com") || !strings.Contains(msg, common.TestEmail) {
		t.Fatalf("error = %q", msg)
	}
	if !slices.Equal(mock.Trace, []string{"verify"}) {
		t.Fatalf("trace = %#v", mock.Trace)
	}
}

func TestProvisionCreateReadsBackCanonicalRecipe(t *testing.T) {
	mock := NewMockAppsScriptService()
	result := provision(t, mock, map[string]any{
		"account": common.TestEmail,
		"recipe":  recipeGmailNewsletterRetention,
	})
	resp := mustProvision(t, result)
	if resp.Action != "created" || !resp.VerifiedReadback || resp.ConfirmationRequired {
		t.Fatalf("response = %+v", resp)
	}
	if resp.Account != common.TestEmail || resp.ScriptID != "script-id-123" {
		t.Fatalf("account/script = %s %s", resp.Account, resp.ScriptID)
	}
	if resp.Title != gmailNewsletterRetentionTitle || resp.EditorURL != "https://script.google.com/d/script-id-123/edit" {
		t.Fatalf("title/url = %s %s", resp.Title, resp.EditorURL)
	}
	if resp.ManifestSummary.TimeZone != "UTC" || resp.ManifestSummary.RuntimeVersion != "V8" {
		t.Fatalf("manifest = %+v", resp.ManifestSummary)
	}
	if len(resp.ManifestSummary.AdvancedServices) != 1 || resp.ManifestSummary.AdvancedServices[0].UserSymbol != "Gmail" {
		t.Fatalf("services = %+v", resp.ManifestSummary.AdvancedServices)
	}
	if !strings.Contains(resp.ExecutionPathNote, "scripts.run") || !strings.Contains(resp.ExecutionPathNote, "installDailyTrigger") {
		t.Fatalf("note = %s", resp.ExecutionPathNote)
	}
	joined := strings.Join(resp.NextSteps, "\n")
	for _, phrase := range []string{"previewNewsletterRetention", "DRY_RUN", "installDailyTrigger", "appsscript_list_executions", "removeTriggers"} {
		if !strings.Contains(joined, phrase) {
			t.Fatalf("next steps missing %s", phrase)
		}
	}
	if !slices.Equal(mock.CreateCalls, []string{gmailNewsletterRetentionTitle}) {
		t.Fatalf("create calls = %#v", mock.CreateCalls)
	}
	if len(mock.GetProjectCalls) != 0 || len(mock.ListCalls) != 0 || len(mock.UpdateCalls) != 1 {
		t.Fatalf("calls get=%d list=%d update=%d", len(mock.GetProjectCalls), len(mock.ListCalls), len(mock.UpdateCalls))
	}
	requireTraceOrder(t, mock.Trace, "verify", "create", "update", "get_content")
	uploaded := filesByName(t, mock.UpdateCalls[0].Content.Files)
	if uploaded["Code"].Source != recipes.GmailNewsletterRetentionSource || uploaded["Code"].Type != fileTypeServerJS {
		t.Fatalf("uploaded code type %s len %d", uploaded["Code"].Type, len(uploaded["Code"].Source))
	}
	if uploaded["appsscript"].Type != fileTypeJSON || !strings.Contains(uploaded["appsscript"].Source, `"runtimeVersion":"V8"`) {
		t.Fatalf("uploaded manifest = %+v", uploaded["appsscript"])
	}
	var codeFile toolFile
	for _, file := range resp.Files {
		if file.Name == "Code" {
			codeFile = file
		}
		if file.Source != nil {
			t.Fatalf("create response included source for %s", file.Name)
		}
	}
	if codeFile.SHA256 != sha256Hex(recipes.GmailNewsletterRetentionSource) || codeFile.Bytes != len(recipes.GmailNewsletterRetentionSource) {
		t.Fatalf("code inventory = %+v", codeFile)
	}
}

func TestProvisionReadbackMismatchReportsScriptID(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.Readback = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameCode, Type: fileTypeServerJS, Source: "function wrong() {}",
	}}}
	result := provision(t, mock, map[string]any{
		"account": common.TestEmail,
		"recipe":  recipeGmailNewsletterRetention,
	})
	body := requireError(t, result)
	var failure writeFailure
	if err := json.Unmarshal([]byte(body), &failure); err != nil {
		t.Fatalf("decode failure: %v body %s", err, body)
	}
	if failure.ScriptID != "script-id-123" || failure.VerifiedReadback || !failure.RetryWithScriptID {
		t.Fatalf("failure = %+v", failure)
	}
	if failure.EditorURL != "https://script.google.com/d/script-id-123/edit" || failure.Action != "write_failed" {
		t.Fatalf("failure = %+v", failure)
	}
	if !strings.Contains(failure.Error, "readback mismatch") {
		t.Fatalf("error = %s", failure.Error)
	}
	if !strings.Contains(failure.Error, "missing readback file appsscript") {
		t.Fatalf("error did not identify the missing manifest: %s", failure.Error)
	}
}

func TestProvisionReadbackErrorKeepsScriptID(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.ReadbackErr = errors.New("readback unavailable")
	result := provision(t, mock, map[string]any{
		"account": common.TestEmail,
		"recipe":  recipeGmailNewsletterRetention,
	})
	body := requireError(t, result)
	if !strings.Contains(body, "script-id-123") || !strings.Contains(body, `"verified_readback":false`) || !strings.Contains(body, `"retry_with_script_id":true`) {
		t.Fatalf("body = %s", body)
	}
}

func TestProvisionAcceptsPrettyManifestReadback(t *testing.T) {
	plan := gmailPlan(t)
	pretty := prettyManifest(t, plan)
	files := make([]*scriptapi.File, len(plan.Files))
	for i, file := range plan.Files {
		cp := *file
		if cp.Name == fileNameManifest {
			cp.Source = pretty
		}
		files[i] = &cp
	}
	if pretty == planFile(plan, fileNameManifest).Source {
		t.Fatal("pretty manifest matched compact source")
	}
	mock := NewMockAppsScriptService()
	mock.Readback = &scriptapi.Content{Files: files}
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account": common.TestEmail,
		"recipe":  recipeGmailNewsletterRetention,
	}))
	if resp.Action != "created" || !resp.VerifiedReadback {
		t.Fatalf("response = %+v", resp)
	}
}

func TestProvisionUnchangedSkipsWrite(t *testing.T) {
	plan := gmailPlan(t)
	mock := NewMockAppsScriptService()
	mock.Project = &scriptapi.Project{ScriptId: "script-id-123", Title: plan.Title}
	mock.Content = &scriptapi.Content{Files: plan.Files}
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
	}))
	if resp.Action != "unchanged" || !resp.VerifiedReadback || resp.ScriptID != "script-id-123" {
		t.Fatalf("response = %+v", resp)
	}
	if resp.EditorURL != "https://script.google.com/d/script-id-123/edit" || len(resp.NextSteps) == 0 {
		t.Fatalf("response = %+v", resp)
	}
	if len(mock.UpdateCalls) != 0 || len(mock.ListCalls) != 0 || len(mock.CreateCalls) != 0 {
		t.Fatalf("update=%d list=%d create=%d", len(mock.UpdateCalls), len(mock.ListCalls), len(mock.CreateCalls))
	}
}

func TestProvisionRefusesOverwriteWithoutConfirmation(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.Content = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameCode, Type: fileTypeServerJS, Source: "function old() {}",
	}}}
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
	}))
	if resp.Action != "confirmation_required" || !resp.ConfirmationRequired || !resp.ExistingCode {
		t.Fatalf("response = %+v", resp)
	}
	if resp.VerifiedReadback || len(mock.UpdateCalls) != 0 {
		t.Fatalf("wrote or verified: %+v updates %d", resp, len(mock.UpdateCalls))
	}
	if !strings.Contains(resp.ConfirmationInstructions, "confirm_update_active") {
		t.Fatalf("instructions = %s", resp.ConfirmationInstructions)
	}
	var codeChange toolChange
	for _, change := range resp.ChangedFiles {
		if change.Name == fileNameCode {
			codeChange = change
		}
	}
	if codeChange.SHA256Before == "" || codeChange.SHA256After == "" || codeChange.SHA256Before == codeChange.SHA256After {
		t.Fatalf("change = %+v", codeChange)
	}
	if codeChange.SHA256Before != sha256Hex("function old() {}") || codeChange.SHA256After != sha256Hex(recipes.GmailNewsletterRetentionSource) {
		t.Fatalf("hashes = %s %s", codeChange.SHA256Before, codeChange.SHA256After)
	}
}

func TestProvisionRefusesTimeDrivenTrigger(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.Content = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameCode, Type: fileTypeServerJS, Source: "function old() {}",
	}}}
	mock.Processes = &scriptapi.ListScriptProcessesResponse{Processes: []*scriptapi.GoogleAppsScriptTypeProcess{{
		FunctionName: "runNewsletterRetention", ProcessType: "TIME_DRIVEN", ProcessStatus: "COMPLETED",
	}}}
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
	}))
	if resp.Action != "confirmation_required" || resp.TriggerStatus != "TIME_DRIVEN" || len(mock.UpdateCalls) != 0 {
		t.Fatalf("response = %+v updates %d", resp, len(mock.UpdateCalls))
	}
}

func TestProvisionRequiresConfirmationWithoutExecutionHistory(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.Project = &scriptapi.Project{ScriptId: "script-id-123", Title: "Existing project"}
	mock.Content = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameManifest, Type: fileTypeJSON, Source: `{"timeZone":"UTC"}`,
	}}}
	args := map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
	}
	resp := mustProvision(t, provision(t, mock, args))
	if resp.Action != "confirmation_required" || resp.TriggerStatus != "unknown" || len(mock.UpdateCalls) != 0 {
		t.Fatalf("execution history is empty: response = %+v, writes = %d", resp, len(mock.UpdateCalls))
	}
	args["confirm_update_active"] = true
	resp = mustProvision(t, provision(t, mock, args))
	if resp.Action != "updated" || !resp.VerifiedReadback || resp.Title != "Existing project" || resp.RequestedTitle != gmailNewsletterRetentionTitle {
		t.Fatalf("response = %+v", resp)
	}
	if len(mock.UpdateCalls) != 1 || len(mock.ListCalls) != 2 || mock.ListCalls[0].Opts.PageSize != triggerInspectPageSize {
		t.Fatalf("update=%d list=%#v", len(mock.UpdateCalls), mock.ListCalls)
	}
}

func TestProvisionUnknownProcessStateRequiresConfirmation(t *testing.T) {
	logs := captureLog(t)
	mock := NewMockAppsScriptService()
	mock.Content = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameCode, Type: fileTypeServerJS, Source: " ",
	}}}
	mock.ListErr = errors.New("temporary process list failure")
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
	}))
	if resp.Action != "confirmation_required" || resp.TriggerStatus != "unknown" || resp.ProcessListError != "temporary process list failure" {
		t.Fatalf("response = %+v", resp)
	}
	if len(mock.UpdateCalls) != 0 || !strings.Contains(logs.String(), "treating trigger state as unknown") {
		t.Fatalf("updates %d log %s", len(mock.UpdateCalls), logs.String())
	}
}

func TestProvisionNilProcessListRequiresConfirmation(t *testing.T) {
	logs := captureLog(t)
	mock := NewMockAppsScriptService()
	mock.NilProcesses = true
	mock.Content = &scriptapi.Content{}
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
	}))
	if resp.Action != "confirmation_required" || resp.TriggerStatus != "unknown" || len(mock.UpdateCalls) != 0 {
		t.Fatalf("response = %+v", resp)
	}
	if !strings.Contains(logs.String(), "empty response") {
		t.Fatalf("log = %s", logs.String())
	}
}

func TestProvisionConfirmUpdateWrites(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.Content = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameCode, Type: fileTypeServerJS, Source: "function old() {}",
	}}}
	mock.Processes = &scriptapi.ListScriptProcessesResponse{Processes: []*scriptapi.GoogleAppsScriptTypeProcess{{
		ProcessType: "TIME_DRIVEN", ProcessStatus: "COMPLETED",
	}}}
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account":               common.TestEmail,
		"recipe":                recipeGmailNewsletterRetention,
		"script_id":             "script-id-123",
		"confirm_update_active": true,
	}))
	if resp.Action != "updated" || !resp.VerifiedReadback || len(mock.UpdateCalls) != 1 {
		t.Fatalf("response = %+v updates %d", resp, len(mock.UpdateCalls))
	}
}

func TestProvisionDryRunDoesNotWrite(t *testing.T) {
	mock := NewMockAppsScriptService()
	resp := mustProvision(t, provision(t, mock, map[string]any{
		"account": common.TestEmail,
		"recipe":  recipeGmailNewsletterRetention,
		"dry_run": true,
	}))
	if resp.Action != "dry_run" || resp.PlannedAction != "created" || resp.ScriptID != "" {
		t.Fatalf("response = %+v", resp)
	}
	if len(mock.Trace) != 1 || mock.Trace[0] != "verify" || len(mock.CreateCalls) != 0 || len(mock.UpdateCalls) != 0 {
		t.Fatalf("trace = %#v", mock.Trace)
	}

	plan := gmailPlan(t)
	mock = NewMockAppsScriptService()
	mock.Project = &scriptapi.Project{ScriptId: "script-id-123", Title: plan.Title, ParentId: "container-1"}
	mock.Content = &scriptapi.Content{Files: plan.Files}
	resp = mustProvision(t, provision(t, mock, map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
		"dry_run":   true,
	}))
	if resp.Action != "dry_run" || resp.PlannedAction != "unchanged" || resp.ParentID != "container-1" {
		t.Fatalf("response = %+v", resp)
	}
	if len(mock.UpdateCalls) != 0 || len(mock.CreateCalls) != 0 || len(mock.GetProjectCalls) != 1 {
		t.Fatalf("writes or missing read: %#v", mock.Trace)
	}
}

func TestProvisionDryRunPlansConfirmation(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.Content = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameCode, Type: fileTypeServerJS, Source: "function old() {}",
	}}}
	args := map[string]any{
		"account":   common.TestEmail,
		"recipe":    recipeGmailNewsletterRetention,
		"script_id": "script-id-123",
		"dry_run":   true,
	}
	resp := mustProvision(t, provision(t, mock, args))
	if resp.Action != "dry_run" || resp.PlannedAction != "confirmation_required" || !resp.ConfirmationRequired {
		t.Fatalf("response = %+v", resp)
	}
	args["confirm_update_active"] = true
	resp = mustProvision(t, provision(t, mock, args))
	if resp.Action != "dry_run" || resp.PlannedAction != "updated" || resp.ConfirmationRequired || !resp.ExistingCode {
		t.Fatalf("response with confirmation = %+v", resp)
	}
	if len(mock.UpdateCalls) != 0 {
		t.Fatal("dry run wrote")
	}
}

func TestProvisionCreateAccessErrorIncludesGuidance(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.CreateErr = &googleapi.Error{Code: http.StatusForbidden, Message: "Apps Script API has not been used"}
	body := requireError(t, provision(t, mock, map[string]any{
		"account": common.TestEmail,
		"recipe":  recipeGmailNewsletterRetention,
	}))
	for _, phrase := range []string{"https://script.google.com/home/usersettings", "features.apps_script", "gsuite-mcp auth " + common.TestEmail, "GCP"} {
		if !strings.Contains(body, phrase) {
			t.Fatalf("missing %q in %s", phrase, body)
		}
	}
	if len(mock.UpdateCalls) != 0 {
		t.Fatal("updated after create failure")
	}
}

func TestProvisionCustomRecipe(t *testing.T) {
	source := "function hello() { return 1; }\n"
	for _, services := range []any{
		"Gmail:gmail:v1",
		[]any{map[string]any{"user_symbol": "Gmail", "service_id": "gmail", "version": "v1"}},
	} {
		mock := NewMockAppsScriptService()
		resp := mustProvision(t, provision(t, mock, map[string]any{
			"account":           common.TestEmail,
			"title":             "Custom Recipe",
			"source":            source,
			"advanced_services": services,
			"time_zone":         "America/Los_Angeles",
		}))
		if resp.Action != "created" || resp.Title != "Custom Recipe" || resp.Recipe != "" {
			t.Fatalf("response = %+v", resp)
		}
		if resp.ManifestSummary.TimeZone != "America/Los_Angeles" || resp.ManifestSummary.AdvancedServices[0].ServiceID != "gmail" {
			t.Fatalf("manifest = %+v", resp.ManifestSummary)
		}
		uploaded := filesByName(t, mock.UpdateCalls[0].Content.Files)
		if uploaded["Code"].Source != source {
			t.Fatalf("source = %q", uploaded["Code"].Source)
		}
		if !strings.Contains(resp.ExecutionPathNote, "scripts.run") || strings.Contains(strings.Join(resp.NextSteps, "\n"), "previewNewsletterRetention") {
			t.Fatalf("custom handoff = %s / %v", resp.ExecutionPathNote, resp.NextSteps)
		}
	}
}

func TestProvisionRejectsAmbiguousAndInvalidArgs(t *testing.T) {
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"account": common.TestEmail, "recipe": recipeGmailNewsletterRetention, "source": "function x(){}"}, "not both"},
		{map[string]any{"account": common.TestEmail}, "required"},
		{map[string]any{"account": common.TestEmail, "recipe": "nope"}, "unknown recipe"},
		{map[string]any{"account": common.TestEmail, "recipe": recipeGmailNewsletterRetention, "title": "user@example.com"}, "email"},
		{map[string]any{"account": common.TestEmail, "recipe": recipeGmailNewsletterRetention, "time_zone": "Local"}, "IANA"},
		{map[string]any{"account": common.TestEmail, "recipe": recipeGmailNewsletterRetention, "dry_run": "true"}, "boolean"},
		{map[string]any{"account": common.TestEmail, "recipe": recipeGmailNewsletterRetention, "script_id": "short"}, "script-id-123"},
		{map[string]any{"account": common.TestEmail, "title": "Custom", "source": ""}, "must not be empty"},
	}
	for _, tc := range cases {
		mock := NewMockAppsScriptService()
		msg := requireError(t, provision(t, mock, tc.args))
		if !strings.Contains(msg, tc.want) || len(mock.Trace) != 0 {
			t.Fatalf("args %#v error %q trace %#v", tc.args, msg, mock.Trace)
		}
	}
}

func TestGetProjectInventoryAndManifest(t *testing.T) {
	plan := gmailPlan(t)
	mock := NewMockAppsScriptService()
	mock.Project = &scriptapi.Project{ScriptId: "script-id-123", Title: plan.Title, CreateTime: "2026-01-01T00:00:00Z"}
	mock.Content = &scriptapi.Content{Files: plan.Files}
	hidden := mustProject(t, getProject(t, mock, map[string]any{
		"account":   common.TestEmail,
		"script_id": "script-id-123",
	}))
	if hidden.EditorURL != "https://script.google.com/d/script-id-123/edit" || hidden.ManifestSummary == nil {
		t.Fatalf("project = %+v", hidden)
	}
	for _, file := range hidden.Files {
		if file.Source != nil || file.SHA256 == "" {
			t.Fatalf("file = %+v", file)
		}
	}
	if hidden.ManifestSummary.RuntimeVersion != "V8" || hidden.ManifestSummary.AdvancedServices[0].Version != "v1" {
		t.Fatalf("manifest = %+v", hidden.ManifestSummary)
	}

	shown := mustProject(t, getProject(t, mock, map[string]any{
		"account":        common.TestEmail,
		"script_id":      "script-id-123",
		"include_source": true,
	}))
	var found bool
	for _, file := range shown.Files {
		if file.Name == fileNameCode && file.Source != nil && *file.Source == recipes.GmailNewsletterRetentionSource {
			found = true
		}
	}
	if !found {
		t.Fatal("include_source omitted the canonical code")
	}
}

func TestGetProjectReportsInvalidManifest(t *testing.T) {
	logs := captureLog(t)
	mock := NewMockAppsScriptService()
	mock.Content = &scriptapi.Content{Files: []*scriptapi.File{{
		Name: fileNameManifest, Type: fileTypeJSON, Source: "{",
	}}}
	resp := mustProject(t, getProject(t, mock, map[string]any{
		"account":   common.TestEmail,
		"script_id": "script-id-123",
	}))
	if resp.ManifestError == "" || resp.ManifestSummary != nil {
		t.Fatalf("project = %+v", resp)
	}
	if !strings.Contains(logs.String(), "manifest parse failed") {
		t.Fatalf("log = %s", logs.String())
	}
}

func TestListExecutions(t *testing.T) {
	mock := NewMockAppsScriptService()
	mock.Processes = &scriptapi.ListScriptProcessesResponse{
		NextPageToken: "page-2",
		Processes: []*scriptapi.GoogleAppsScriptTypeProcess{
			nil,
			{
				FunctionName:  "runNewsletterRetention",
				ProcessType:   "TIME_DRIVEN",
				ProcessStatus: "FAILED",
				StartTime:     "2026-01-02T03:00:00Z",
				Duration:      "1.5s",
			},
		},
	}
	logs := captureLog(t)
	resp := mustExecutions(t, listExecutions(t, mock, map[string]any{
		"account":       common.TestEmail,
		"script_id":     "script-id-123",
		"process_types": "TIME_DRIVEN",
		"statuses":      []any{"FAILED"},
	}))
	if resp.NextPageToken != "page-2" || len(resp.Executions) != 1 {
		t.Fatalf("response = %+v", resp)
	}
	got := resp.Executions[0]
	if got.FunctionName != "runNewsletterRetention" || got.ProcessType != "TIME_DRIVEN" || got.ProcessStatus != "FAILED" || got.Duration != "1.5s" {
		t.Fatalf("record = %+v", got)
	}
	if len(mock.ListCalls) != 1 || mock.ListCalls[0].Opts.PageSize != 20 || !slices.Equal(mock.ListCalls[0].Opts.ProcessTypes, []string{"TIME_DRIVEN"}) {
		t.Fatalf("list = %#v", mock.ListCalls)
	}
	if !slices.Equal(mock.ListCalls[0].Opts.Statuses, []string{"FAILED"}) {
		t.Fatalf("statuses = %#v", mock.ListCalls[0].Opts.Statuses)
	}
	if !strings.Contains(logs.String(), "nil process") {
		t.Fatalf("log = %s", logs.String())
	}
	if !slices.Equal(mock.Trace[:2], []string{"verify", "list_processes"}) {
		t.Fatalf("trace = %#v", mock.Trace)
	}
}

func TestListExecutionsRejectsBadPageAndType(t *testing.T) {
	for _, args := range []map[string]any{
		{"account": common.TestEmail, "script_id": "script-id-123", "page_size": 0.0},
		{"account": common.TestEmail, "script_id": "script-id-123", "page_size": 201.0},
		{"account": common.TestEmail, "script_id": "script-id-123", "page_size": 1.5},
		{"account": common.TestEmail, "script_id": "script-id-123", "process_types": "NOT_A_TYPE"},
		{"account": common.TestEmail, "script_id": "short"},
		{"account": common.TestEmail},
	} {
		mock := NewMockAppsScriptService()
		msg := requireError(t, listExecutions(t, mock, args))
		if msg == "" || len(mock.Trace) != 0 {
			t.Fatalf("args %#v error %q trace %#v", args, msg, mock.Trace)
		}
	}
}

func TestRegisteredToolsRequireAccount(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	RegisterTools(s)
	listed, err := common.ListServerTools(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	tools := make(map[string]*mcp.Tool, len(listed))
	for _, tool := range listed {
		tools[tool.Name] = tool
	}
	want := []string{"appsscript_provision_recipe", "appsscript_get_project", "appsscript_list_executions"}
	if len(tools) != len(want) {
		t.Fatalf("tool count = %d", len(tools))
	}
	for _, name := range want {
		tool, ok := tools[name]
		if !ok {
			t.Fatalf("missing %s", name)
		}
		if !slices.Contains(common.SchemaRequired(tool.InputSchema), "account") {
			t.Fatalf("%s required = %#v", name, common.SchemaRequired(tool.InputSchema))
		}
	}
	for _, name := range []string{"appsscript_get_project", "appsscript_list_executions"} {
		if !slices.Contains(common.SchemaRequired(tools[name].InputSchema), "script_id") {
			t.Fatalf("%s required = %#v", name, common.SchemaRequired(tools[name].InputSchema))
		}
	}
	if slices.Contains(common.SchemaRequired(tools["appsscript_provision_recipe"].InputSchema), "script_id") {
		t.Fatal("provision script_id should be optional")
	}
}

func TestAccessGuidanceOmitsUnsafeAccount(t *testing.T) {
	msg := AccessGuidance("user@example.com; rm")
	if strings.Contains(msg, "rm") || !strings.Contains(msg, "gsuite-mcp auth") || strings.Contains(msg, "gsuite-mcp auth user") {
		t.Fatalf("guidance = %s", msg)
	}
	safe := AccessGuidance("user@example.com")
	if !strings.Contains(safe, "gsuite-mcp auth user@example.com") || !strings.Contains(safe, "https://script.google.com/home/usersettings") {
		t.Fatalf("guidance = %s", safe)
	}
}

func provision(t *testing.T, mock *MockAppsScriptService, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := TestableAppsScriptProvisionRecipe(t.Context(), common.CreateMCPRequest(args), common.NewTestFixtures[AppsScriptService](mock).Deps)
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	return result
}

func getProject(t *testing.T, mock *MockAppsScriptService, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := TestableAppsScriptGetProject(t.Context(), common.CreateMCPRequest(args), common.NewTestFixtures[AppsScriptService](mock).Deps)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}
	return result
}

func listExecutions(t *testing.T, mock *MockAppsScriptService, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := TestableAppsScriptListExecutions(t.Context(), common.CreateMCPRequest(args), common.NewTestFixtures[AppsScriptService](mock).Deps)
	if err != nil {
		t.Fatalf("list executions: %v", err)
	}
	return result
}

func textOf(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if result == nil || len(result.Content) == 0 {
		t.Fatal("empty tool result")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content type %T", result.Content[0])
	}
	return text.Text
}

func requireError(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if result == nil || !result.IsError {
		t.Fatalf("expected error, got %s", textOf(t, result))
	}
	return textOf(t, result)
}

func mustProvision(t *testing.T, result *mcp.CallToolResult) provisionResponse {
	t.Helper()
	if result != nil && result.IsError {
		t.Fatalf("unexpected error: %s", textOf(t, result))
	}
	var resp provisionResponse
	if err := json.Unmarshal([]byte(textOf(t, result)), &resp); err != nil {
		t.Fatalf("decode provision: %v", err)
	}
	return resp
}

func mustProject(t *testing.T, result *mcp.CallToolResult) projectResponse {
	t.Helper()
	if result != nil && result.IsError {
		t.Fatalf("unexpected error: %s", textOf(t, result))
	}
	var resp projectResponse
	if err := json.Unmarshal([]byte(textOf(t, result)), &resp); err != nil {
		t.Fatalf("decode project: %v", err)
	}
	return resp
}

func mustExecutions(t *testing.T, result *mcp.CallToolResult) executionsResponse {
	t.Helper()
	if result != nil && result.IsError {
		t.Fatalf("unexpected error: %s", textOf(t, result))
	}
	var resp executionsResponse
	if err := json.Unmarshal([]byte(textOf(t, result)), &resp); err != nil {
		t.Fatalf("decode executions: %v", err)
	}
	return resp
}

func filesByName(t *testing.T, files []*scriptapi.File) map[string]*scriptapi.File {
	t.Helper()
	out := make(map[string]*scriptapi.File, len(files))
	for _, file := range files {
		if file == nil {
			t.Fatal("nil uploaded file")
		}
		out[file.Name] = file
	}
	return out
}

func requireTraceOrder(t *testing.T, trace []string, want ...string) {
	t.Helper()
	pos := 0
	for _, name := range want {
		rel := slices.Index(trace[pos:], name)
		if rel < 0 {
			t.Fatalf("trace %#v missing %s", trace, name)
		}
		pos += rel + 1
	}
}

func planFile(plan assembledRecipe, name string) *scriptapi.File {
	for _, file := range plan.Files {
		if file.Name == name {
			return file
		}
	}
	return nil
}

func prettyManifest(t *testing.T, plan assembledRecipe) string {
	t.Helper()
	file := planFile(plan, fileNameManifest)
	if file == nil {
		t.Fatal("missing manifest")
	}
	var value any
	if err := json.Unmarshal([]byte(file.Source), &value); err != nil {
		t.Fatal(err)
	}
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func TestSHA256MatchesStdlib(t *testing.T) {
	sum := sha256.Sum256([]byte("abc"))
	if sha256Hex("abc") != hex.EncodeToString(sum[:]) {
		t.Fatal("sha256 helper drifted")
	}
}
