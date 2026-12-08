package auth

import (
	"errors"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

const (
	// ScopeGmailSettingsBasic covers filters, vacation settings, and reading send-as aliases.
	ScopeGmailSettingsBasic = "https://www.googleapis.com/auth/gmail.settings.basic"
	// ScopeGmailSettingsSharing is required to create, delete, or verify send-as aliases
	// using a Google Workspace service account with domain-wide delegation.
	ScopeGmailSettingsSharing = "https://www.googleapis.com/auth/gmail.settings.sharing"

	insufficientScopeReason = "ACCESS_TOKEN_SCOPE_INSUFFICIENT"
	scopesNotRecorded       = "\x00"

	// ScopeProvenanceGranted means Scopes came from the scope field of a Google
	// token response.
	ScopeProvenanceGranted = "granted"
	// ScopeProvenanceRequestedAssumed means a new grant response omitted scope,
	// so Scopes is the list that was requested, not a confirmed grant.
	ScopeProvenanceRequestedAssumed = "requested-assumed"
	// ScopeProvenanceUnknown means the origin of Scopes is not recorded. Legacy
	// credentials without a scope_provenance field are treated this way.
	ScopeProvenanceUnknown = "unknown"
)

// normalizeScopeProvenance maps a stored provenance value to one of the three
// known values. Empty (legacy) and unrecognized values become unknown so they
// are never reported as a confirmed grant.
func normalizeScopeProvenance(p string) string {
	switch p {
	case ScopeProvenanceGranted, ScopeProvenanceRequestedAssumed:
		return p
	default:
		return ScopeProvenanceUnknown
	}
}

// safeAccountArg is the account text that may be appended to a re-auth command.
// Emails and simple labels match. Shell metacharacters do not.
var safeAccountArg = regexp.MustCompile(`^[A-Za-z0-9._%+\-@]+$`)

// loggedMissingScopes records the last missing-scope notice per account so
// repeated token loads do not emit the same line. The value is the joined
// missing-scope list, or scopesNotRecorded when the token has no scope list.
var loggedMissingScopes sync.Map

// MissingScopes returns DefaultScopes that granted does not include, in
// DefaultScopes order. Opt-in Chat, Meet, Drive Activity, and Apps Script
// scopes are not included; use MissingScopesForConfig for the set
// ScopesForConfig requests.
// An empty granted list means the token did not record scopes; the result is
// nil so callers do not treat "unknown" as "everything is missing".
func MissingScopes(granted []string) []string {
	return missingFrom(granted, DefaultScopes)
}

// MissingScopesForConfig returns scopes required by cfg that granted does not
// include, in ScopesForConfig order. An empty granted list means the token did
// not record scopes; the result is nil.
func MissingScopesForConfig(granted []string, cfg config.Config) []string {
	return missingFrom(granted, ScopesForConfig(cfg))
}

// MissingOptionalScopes returns enabled opt-in scopes that granted does not
// include. An empty granted list returns nil, matching MissingScopes.
func MissingOptionalScopes(granted []string, cfg config.Config) []string {
	return missingFrom(granted, OptionalScopes(cfg))
}

func missingFrom(granted, required []string) []string {
	if len(granted) == 0 {
		return nil
	}
	var missing []string
	for _, scope := range required {
		if !slices.Contains(granted, scope) {
			missing = append(missing, scope)
		}
	}
	return missing
}

// CredentialScopes returns the scopes stored for email.
// recorded is false when the credential file has an empty scope list.
// Token values are not returned. Loading still logs scope gaps.
func CredentialScopes(email string) (scopes []string, recorded bool, err error) {
	tok, err := loadTokenFromFile(email)
	if err != nil {
		return nil, false, err
	}
	if len(tok.Scopes) == 0 {
		return nil, false, nil
	}
	return slices.Clone(tok.Scopes), true, nil
}

// configuredScopes is the consent set for the current config. A config that
// exists but cannot be read is logged and treated as features-off so optional
// scopes are not reported missing when the flags themselves could not be read.
func configuredScopes() []string {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Printf("[oauth] missing-scope check: loading config: %v", err)
	}
	return ScopesForConfig(cfg)
}

// LogMissingScopesForStoredAccounts compares each stored token's granted
// scopes with ScopesForConfig and logs gaps. It reads local credential files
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
			// loadErr is never logged verbatim: a malformed credential file can make
			// the decoder echo token content. Log only the account and a category.
			log.Printf("[oauth] missing-scope check: account=%q load failed: %s", email, credentialLoadFailureSummary(loadErr))
		}
	}
}

// logMissingGrantedScopes logs scopes that granted does not include.
// The comparison set is ScopesForConfig for the current config, so enabled
// opt-in features are included. granted empty means the token did not record
// scopes; that is logged once per account. A recorded list whose provenance is
// not "granted" (including legacy credentials with no provenance) is reported
// as unconfirmed, never as complete. Token values are never included.
func logMissingGrantedScopes(account string, granted []string, provenance string) {
	if account == "" {
		log.Printf("[oauth] missing-scope check: account label empty — skipped")
		return
	}
	if len(granted) == 0 {
		if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == scopesNotRecorded {
			return
		}
		loggedMissingScopes.Store(account, scopesNotRecorded)
		log.Printf("[oauth] account=%q granted scopes not recorded — cannot compare with requested scopes", account)
		return
	}

	provenance = normalizeScopeProvenance(provenance)
	missing := missingFrom(granted, configuredScopes())
	if len(missing) == 0 {
		if provenance == ScopeProvenanceGranted {
			loggedMissingScopes.Delete(account)
			return
		}
		key := "unconfirmed:" + provenance
		if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == key {
			return
		}
		loggedMissingScopes.Store(account, key)
		log.Printf("[oauth] account=%q scope_provenance=%s recorded scopes are not confirmed as granted by Google — cannot verify they are complete", account, provenance)
		return
	}
	joined := strings.Join(missing, ",")
	key := joined + "|" + provenance
	if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == key {
		return
	}
	loggedMissingScopes.Store(account, key)
	log.Printf("[oauth] account=%q scope_provenance=%s missing_scopes=%s — %s", account, provenance, joined, reauthGuidance(account))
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
	guidance := reauthGuidance(account)
	return msg + strings.ToUpper(guidance[:1]) + guidance[1:], true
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

// reauthCommand is the CLI form verified in cmd/gsuite-mcp: `gsuite-mcp auth`,
// optionally followed by the account to sign in as. runAuth ignores extra
// arguments; the account is included so the message names which login to use.
func reauthCommand(account string) string {
	if account == "" || !safeAccountArg.MatchString(account) {
		return "gsuite-mcp auth"
	}
	return "gsuite-mcp auth " + account
}

// reauthGuidance is the full re-auth instruction. `gsuite-mcp auth` takes over
// the OAuth callback port and can terminate a running MCP server, so the server
// is stopped first; the browser sign-in must use the named account. An account
// that is not safe to echo is replaced by a generic description.
func reauthGuidance(account string) string {
	who := "the account that needs the scope"
	if account != "" && safeAccountArg.MatchString(account) {
		who = account
	}
	return "stop any running gsuite-mcp MCP server first (gsuite-mcp auth can terminate it), then sign in as " + who + " with: " + reauthCommand(account)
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
