package appsscript

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const usersettingsURL = "https://script.google.com/home/usersettings"

var safeAccountArg = regexp.MustCompile(`^[A-Za-z0-9._%+\-@]+$`)

// AccessGuidance tells the operator how to recover from an Apps Script API 403
// or a disabled API. It names the Cloud project API, the per-account toggle,
// and re-authentication with features.apps_script enabled.
func AccessGuidance(account string) string {
	command := "gsuite-mcp auth"
	who := "the account"
	if account != "" && safeAccountArg.MatchString(account) {
		command = "gsuite-mcp auth " + account
		who = account
	}
	return "Enable the Google Apps Script API in the GCP project, enable the per-account Google Apps Script API toggle at " + usersettingsURL + " for " + who + ", and re-authenticate with features.apps_script set to true in config.json: " + command
}

func isAccessError(err error) bool {
	if err == nil {
		return false
	}
	apiErr, ok := errors.AsType[*googleapi.Error](err)
	if ok && apiErr.Code == http.StatusForbidden {
		return true
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "403") && !strings.Contains(msg, "disabled") && !strings.Contains(msg, "has not been used") {
		return false
	}
	return strings.Contains(msg, "apps script") || strings.Contains(msg, "script.googleapis.com") || strings.Contains(msg, "disabled") || strings.Contains(msg, "has not been used")
}

func isNotFoundError(err error) bool {
	apiErr, ok := errors.AsType[*googleapi.Error](err)
	return ok && apiErr.Code == http.StatusNotFound
}

func logAPIError(op, account, scriptID string, err error) {
	log.Printf("[appsscript] account=%q op=%q script_id=%q: %v", account, op, scriptID, err)
}

func formatAPIError(op, account, scriptID string, err error) *mcp.CallToolResult {
	logAPIError(op, account, scriptID, err)
	msg := fmt.Sprintf("Apps Script API error during %s: %v", op, err)
	if scriptID != "" {
		msg += ". script_id=" + scriptID
	}
	if isNotFoundError(err) && scriptID != "" {
		msg = fmt.Sprintf("Apps Script project %s was not found for %s. Confirm script_id. This tool does not search for a project by title.", scriptID, account)
	} else if isAccessError(err) {
		msg += ". " + AccessGuidance(account)
	}
	return common.NewToolResultError(msg)
}

type writeFailure struct {
	Error             string `json:"error"`
	Action            string `json:"action"`
	Account           string `json:"account"`
	ScriptID          string `json:"script_id"`
	EditorURL         string `json:"editor_url"`
	VerifiedReadback  bool   `json:"verified_readback"`
	RetryWithScriptID bool   `json:"retry_with_script_id"`
}

func partialWriteError(account, scriptID, stage string, cause error) *mcp.CallToolResult {
	detail := fmt.Sprintf("Apps Script project %s was created or updated, but %s failed: %v. Retry with this script_id instead of creating another project.", scriptID, stage, cause)
	if cause == nil {
		detail = fmt.Sprintf("Apps Script project %s was created or updated, but %s failed. Retry with this script_id instead of creating another project.", scriptID, stage)
	}
	detail += " If the retry would replace differing files, review the project before setting confirm_update_active to true."
	if isAccessError(cause) {
		detail += " " + AccessGuidance(account)
	}
	log.Printf("[appsscript] account=%q script_id=%q %s failed: %v", account, scriptID, stage, cause)
	payload := writeFailure{
		Error:             detail,
		Action:            "write_failed",
		Account:           account,
		ScriptID:          scriptID,
		EditorURL:         editorURL(scriptID),
		VerifiedReadback:  false,
		RetryWithScriptID: true,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return common.NewToolResultError(detail + " script_id=" + scriptID)
	}
	return common.NewToolResultError(string(body))
}
