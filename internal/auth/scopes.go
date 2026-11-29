package auth

import (
	"errors"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/aliwatters/gsuite-mcp/internal/config"
	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
)

const (
	// ScopeGmailSettingsBasic covers filters, vacation settings, and reading send-as aliases.
	ScopeGmailSettingsBasic = "https://www.googleapis.com/auth/gmail.settings.basic"
	// ScopeGmailSettingsSharing is required to create, delete, or verify send-as aliases
	// using a Google Workspace service account with domain-wide delegation.
	ScopeGmailSettingsSharing = "https://www.googleapis.com/auth/gmail.settings.sharing"

	insufficientScopeReason = "ACCESS_TOKEN_SCOPE_INSUFFICIENT"
	scopesNotRecorded       = "\x00"
)

// safeAccountArg is the account text that may be appended to a re-auth command.
// Emails and simple labels match. Shell metacharacters do not.
var safeAccountArg = regexp.MustCompile(`^[A-Za-z0-9._%+\-@]+$`)

// loggedMissingScopes records the last missing-scope notice per account so
// repeated token loads do not emit the same line. The value is the joined
// missing-scope list, or scopesNotRecorded when the token has no scope list.
var loggedMissingScopes sync.Map

// MissingScopes returns requested scopes that granted does not include, in
// DefaultScopes order. An empty granted list means the token did not record
// scopes; the result is nil so callers do not treat "unknown" as "everything
// is missing".
func MissingScopes(granted []string) []string {
	if len(granted) == 0 {
		return nil
	}
	var missing []string
	for _, required := range DefaultScopes {
		if !slices.Contains(granted, required) {
			missing = append(missing, required)
		}
	}
	return missing
}

// LogMissingScopesForStoredAccounts compares each stored token's granted
// scopes with DefaultScopes and logs gaps. It reads local credential files
// only and does not call the network. Load failures are logged. Token values
// are never logged.
func LogMissingScopesForStoredAccounts() {
	emails, err := config.GetAuthenticatedEmails()
	if err != nil {
		log.Printf("[oauth] missing-scope check: listing accounts failed: %v", err)
		return
	}
	for _, email := range emails {
		if _, loadErr := loadTokenFromFile(email); loadErr != nil {
			log.Printf("[oauth] missing-scope check: account=%s load failed: %v", email, loadErr)
		}
	}
}

// logMissingGrantedScopes logs scopes that granted does not include.
// granted empty means the token did not record scopes; that is logged once
// per account. Token values are never included.
func logMissingGrantedScopes(account string, granted []string) {
	if account == "" {
		log.Printf("[oauth] missing-scope check: account label empty — skipped")
		return
	}
	if len(granted) == 0 {
		if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == scopesNotRecorded {
			return
		}
		loggedMissingScopes.Store(account, scopesNotRecorded)
		log.Printf("[oauth] account=%s granted scopes not recorded — cannot compare with requested scopes", account)
		return
	}

	missing := MissingScopes(granted)
	if len(missing) == 0 {
		loggedMissingScopes.Delete(account)
		return
	}
	joined := strings.Join(missing, ",")
	if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == joined {
		return
	}
	loggedMissingScopes.Store(account, joined)
	log.Printf("[oauth] account=%q missing_scopes=%s — %s", account, joined, reauthInstructions(account))
}

// grantedScopes reads the space-delimited scope list from an OAuth token
// response. A refresh response that omits scope returns nil so the caller can
// keep the scopes already stored for the account.
func grantedScopes(tok *oauth2.Token) []string {
	if tok == nil {
		return nil
	}
	switch s := tok.Extra("scope").(type) {
	case string:
		fields := strings.Fields(s)
		if len(fields) == 0 {
			return nil
		}
		return fields
	case []string:
		if len(s) == 0 {
			return nil
		}
		return slices.Clone(s)
	default:
		return nil
	}
}

// sendAsAdminGuidance tells the user how to add a send-as alias without the
// domain-wide delegated credential that Gmail requires for these calls.
const sendAsAdminGuidance = "Gmail allows send-as create, delete, and verify only for a Google Workspace service account with domain-wide delegation; " +
	"gsuite-mcp signs in with interactive user OAuth and does not request this scope. " +
	"Add the alias in Gmail on the web (Settings > Accounts > \"Send mail as\"), " +
	"or use a delegated credential (see https://github.com/aliwatters/gsuite-mcp/issues/254)."

// InsufficientScopeMessage returns an actionable message when err is an HTTP
// 403 with reason ACCESS_TOKEN_SCOPE_INSUFFICIENT, or, for
// gmail.settings.sharing, Gmail's 403 for calls restricted to domain-wide
// delegated service accounts. The message names the account and the missing
// scope, and explains how that scope can be granted.
func InsufficientScopeMessage(account, missingScope string, err error) (string, bool) {
	if missingScope == "" {
		return "", false
	}
	sharing := missingScope == ScopeGmailSettingsSharing
	if !isInsufficientScope(err) && (!sharing || !isDomainWideDelegationOnly(err)) {
		return "", false
	}
	account = displayAccount(account)
	label := "account"
	if account != "" {
		label += " " + account
	}
	msg := label + " lacks scope " + missingScope + ". "
	if sharing {
		return msg + sendAsAdminGuidance, true
	}
	return msg + reauthInstructions(account), true
}

// isDomainWideDelegationOnly reports whether err is Gmail's HTTP 403 for a
// method that only domain-wide delegated service accounts may call.
func isDomainWideDelegationOnly(err error) bool {
	if err == nil {
		return false
	}
	var gerr *googleapi.Error
	if errors.As(err, &gerr) && gerr.Code != http.StatusForbidden {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "403") && strings.Contains(msg, "domain-wide authority")
}

// displayAccount returns account when it is safe to echo in an error message.
// Anything else is dropped so a tool argument cannot be copied into a shell.
func displayAccount(account string) string {
	if account == "" || !safeAccountArg.MatchString(account) {
		return ""
	}
	return account
}

// reauthInstructions explains how to replace the active grant. The CLI opens
// Google's sign-in flow, where the operator chooses the account.
func reauthInstructions(account string) string {
	command := "gsuite-mcp auth"
	signIn := "sign in as the affected account"
	if account = displayAccount(account); account != "" {
		command += " " + account
		signIn = "sign in as " + account
	}
	local := "Stop the MCP server. Run: " + command + ". Then " + signIn + " and restart the server."
	if os.Getenv(oauthTokenCmdEnv) != "" {
		return "If the grant supplied by " + oauthTokenCmdEnv + " is missing this scope, update the refresh token at its source and restart the MCP server. " +
			"To switch to local credentials, disable the hook for the server and follow these steps. " + local
	}
	return local
}

func isInsufficientScope(err error) bool {
	if err == nil {
		return false
	}
	var gerr *googleapi.Error
	if errors.As(err, &gerr) {
		if gerr.Code != http.StatusForbidden {
			return false
		}
		for _, item := range gerr.Errors {
			if item.Reason == insufficientScopeReason {
				return true
			}
		}
		return strings.Contains(gerr.Body, insufficientScopeReason) || strings.Contains(gerr.Message, insufficientScopeReason)
	}
	msg := err.Error()
	return strings.Contains(msg, "403") && strings.Contains(msg, insufficientScopeReason)
}
