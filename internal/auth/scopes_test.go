package auth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
	searchconsole "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

const gmailModifyScope = "https://www.googleapis.com/auth/gmail.modify"

func TestInteractiveOAuthScopesExcludeGmailSettingsSharing(t *testing.T) {
	if slices.Contains(DefaultScopes, ScopeGmailSettingsSharing) {
		t.Error("interactive OAuth requested a delegated Gmail scope")
	}
	gmailScopes := ScopesByService["gmail"]
	if !slices.Contains(gmailScopes, ScopeGmailSettingsSharing) {
		t.Error("ScopesByService[gmail] missing gmail.settings.sharing")
	}
	if !slices.Contains(gmailScopes, ScopeGmailSettingsBasic) {
		t.Error("ScopesByService[gmail] missing gmail.settings.basic")
	}
}

func TestMissingScopes(t *testing.T) {
	if got := MissingScopes(nil); got != nil {
		t.Errorf("unrecorded scopes = %#v, want nil", got)
	}
	if got := MissingScopes([]string{}); got != nil {
		t.Errorf("empty scopes = %#v, want nil", got)
	}

	granted := []string{"openid", ScopeGmailSettingsBasic}
	missing := MissingScopes(granted)
	if !slices.Contains(missing, gmailModifyScope) {
		t.Errorf("missing list %#v does not include gmail.modify", missing)
	}
	if slices.Contains(missing, ScopeGmailSettingsBasic) {
		t.Errorf("granted settings.basic was reported missing: %#v", missing)
	}
	if slices.Contains(missing, "openid") {
		t.Errorf("granted openid was reported missing: %#v", missing)
	}

	if !slices.Contains(missing, searchconsole.WebmastersScope) {
		t.Errorf("missing list %#v does not include webmasters", missing)
	}
	if slices.Contains(missing, searchconsole.WebmastersReadonlyScope) {
		t.Errorf("readonly webmasters scope was reported missing: %#v", missing)
	}

	if got := MissingScopes(slices.Clone(DefaultScopes)); len(got) != 0 {
		t.Errorf("full grant reported missing %#v", got)
	}
}

func TestSearchConsoleWebmastersScopeIsDefault(t *testing.T) {
	if !slices.Contains(DefaultScopes, searchconsole.WebmastersScope) {
		t.Fatal("DefaultScopes missing webmasters")
	}
	if slices.Contains(DefaultScopes, searchconsole.WebmastersReadonlyScope) {
		t.Fatal("DefaultScopes includes webmasters.readonly")
	}
	if !slices.Equal(ScopesByService["searchconsole"], []string{searchconsole.WebmastersScope}) {
		t.Fatalf("ScopesByService[searchconsole] = %#v", ScopesByService["searchconsole"])
	}
	if !slices.Contains(ScopesForConfig(config.Config{}), searchconsole.WebmastersScope) {
		t.Fatal("features-off consent dropped webmasters")
	}
}

func TestInsufficientScopeMessage(t *testing.T) {
	scopeErr := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Request had insufficient authentication scopes.",
		Errors: []googleapi.ErrorItem{{
			Reason:  "ACCESS_TOKEN_SCOPE_INSUFFICIENT",
			Message: "Request had insufficient authentication scopes.",
		}},
	}
	wrapped := fmt.Errorf("listing send-as addresses: %w", scopeErr)

	msg, ok := InsufficientScopeMessage("support@example.com", ScopeGmailSettingsBasic, wrapped)
	if !ok {
		t.Fatal("expected insufficient-scope error")
	}
	if !strings.Contains(msg, ScopeGmailSettingsBasic) {
		t.Errorf("message missing scope: %s", msg)
	}
	if !strings.Contains(msg, "with: gsuite-mcp auth support@example.com") {
		t.Errorf("message missing re-auth command: %s", msg)
	}
	if !strings.Contains(msg, "Stop any running gsuite-mcp MCP server first") {
		t.Errorf("message does not tell the user to stop a running MCP server: %s", msg)
	}
	if !strings.Contains(msg, "sign in as support@example.com") {
		t.Errorf("message does not tell the user which account to sign in as: %s", msg)
	}
	if strings.Contains(msg, "Gmail API error") {
		t.Errorf("actionable error still looks like a raw API error: %s", msg)
	}

	other := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Permission denied",
		Errors:  []googleapi.ErrorItem{{Reason: "forbidden"}},
	}
	if _, ok := InsufficientScopeMessage("support@example.com", ScopeGmailSettingsSharing, other); ok {
		t.Fatal("unrelated 403 was treated as a missing scope")
	}
	if _, ok := InsufficientScopeMessage("support@example.com", ScopeGmailSettingsSharing, fmt.Errorf("connection refused")); ok {
		t.Fatal("plain error was treated as a missing scope")
	}
	if _, ok := InsufficientScopeMessage("support@example.com", ScopeGmailSettingsSharing, nil); ok {
		t.Fatal("nil error was treated as a missing scope")
	}

	stringErr := fmt.Errorf("googleapi: Error 403: Request had insufficient authentication scopes., ACCESS_TOKEN_SCOPE_INSUFFICIENT")
	msg, ok = InsufficientScopeMessage("support@example.com", ScopeGmailSettingsBasic, stringErr)
	if !ok {
		t.Fatal("expected string form of the Google 403 to match")
	}
	if !strings.Contains(msg, "gsuite-mcp auth support@example.com") {
		t.Errorf("string-form message missing command: %s", msg)
	}

	msg, ok = InsufficientScopeMessage("bad;rm -rf", ScopeGmailSettingsBasic, scopeErr)
	if !ok {
		t.Fatal("expected insufficient-scope match for unsafe account text")
	}
	if strings.Contains(msg, "bad;rm") || strings.Contains(msg, "rm -rf") {
		t.Fatalf("unsafe account text leaked into the error: %s", msg)
	}
	if !strings.HasSuffix(msg, "with: gsuite-mcp auth") {
		t.Fatalf("expected bare re-auth command: %s", msg)
	}
	if strings.Contains(msg, "gsuite-mcp auth bad") {
		t.Fatalf("unsafe account was appended to the command: %s", msg)
	}
}

func TestSaveTokenForEmail_PreservesGrantedScopesWhenRefreshOmitsScope(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	email := "scopes@example.com"

	initial := (&oauth2.Token{
		AccessToken:  "access-initial",
		RefreshToken: "refresh-original",
		Expiry:       time.Now().Add(time.Hour),
	}).WithExtra(map[string]any{
		"scope": "openid " + ScopeGmailSettingsBasic,
	})
	if err := m.saveTokenForEmail(email, initial); err != nil {
		t.Fatalf("initial save: %v", err)
	}

	refreshed := &oauth2.Token{
		AccessToken:  "access-refreshed",
		RefreshToken: "",
		Expiry:       time.Now().Add(time.Hour),
	}
	if err := m.saveTokenWithScopeFallback(email, refreshed, grantedScopes(initial), ScopeProvenanceGranted); err != nil {
		t.Fatalf("refresh save: %v", err)
	}

	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !slices.Contains(stored.Scopes, ScopeGmailSettingsBasic) {
		t.Fatalf("expected preserved settings.basic, got %#v", stored.Scopes)
	}
	if slices.Contains(stored.Scopes, ScopeGmailSettingsSharing) {
		t.Fatalf("refresh invented settings.sharing: %#v", stored.Scopes)
	}
	if len(stored.Scopes) == 1 && stored.Scopes[0] == "openid" {
		t.Fatal("granted scopes were replaced by the oauth config scope list")
	}
}

func TestSaveTokenForEmail_UpdatesGrantedScopesFromResponse(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	email := "scopes-update@example.com"

	initial := (&oauth2.Token{
		AccessToken:  "access-initial",
		RefreshToken: "refresh-original",
		Expiry:       time.Now().Add(time.Hour),
	}).WithExtra(map[string]any{
		"scope": "openid " + ScopeGmailSettingsBasic,
	})
	if err := m.saveTokenForEmail(email, initial); err != nil {
		t.Fatalf("initial save: %v", err)
	}

	updated := (&oauth2.Token{
		AccessToken:  "access-updated",
		RefreshToken: "refresh-new",
		Expiry:       time.Now().Add(time.Hour),
	}).WithExtra(map[string]any{
		"scope": "openid " + ScopeGmailSettingsBasic + " " + ScopeGmailSettingsSharing,
	})
	if err := m.saveTokenForEmail(email, updated); err != nil {
		t.Fatalf("update save: %v", err)
	}

	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !slices.Contains(stored.Scopes, ScopeGmailSettingsSharing) {
		t.Fatalf("expected settings.sharing from the token response, got %#v", stored.Scopes)
	}
}

func TestLoadTokenFromFile_LogsMissingScopesWithoutTokenValues(t *testing.T) {
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatalf("config dir: %v", err)
	}

	const (
		email         = "scope-gap@example.com"
		accessSecret  = "super-secret-access-token"
		refreshSecret = "super-secret-refresh-token"
		clientSecret  = "super-secret-client-secret"
	)
	loggedMissingScopes.Delete(email)

	body, err := json.Marshal(map[string]any{
		"token":         accessSecret,
		"refresh_token": refreshSecret,
		"token_uri":     "https://oauth2.googleapis.com/token",
		"client_id":     "client-id",
		"client_secret": clientSecret,
		"scopes":        []string{"openid", ScopeGmailSettingsBasic},
		"expiry":        time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	path := config.CredentialPathForEmail(email)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write token fixture: %v", err)
	}

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	if _, err := loadTokenFromFile(email); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := loadTokenFromFile(email); err != nil {
		t.Fatalf("second load: %v", err)
	}

	logged := buf.String()
	for _, secret := range []string{accessSecret, refreshSecret, clientSecret} {
		if strings.Contains(logged, secret) {
			t.Fatal("missing-scope log contained token material")
		}
	}
	if !strings.Contains(logged, `account="`+email+`"`) {
		t.Fatal("missing-scope log omitted the account label")
	}
	if !strings.Contains(logged, gmailModifyScope) {
		t.Fatal("missing-scope log omitted gmail.modify")
	}
	if strings.Contains(logged, ScopeGmailSettingsBasic) {
		t.Fatal("missing-scope log included a scope the token already has")
	}
	if !strings.Contains(logged, "gsuite-mcp auth "+email) {
		t.Fatal("missing-scope log omitted the re-auth command")
	}
	if strings.Count(logged, "missing_scopes=") != 1 {
		t.Fatalf("expected one missing-scope notice, got %d", strings.Count(logged, "missing_scopes="))
	}
}

func TestLogMissingGrantedScopes_QuotesUnsafeAccountLabel(t *testing.T) {
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	account := "backup (old)@example.com"
	t.Cleanup(func() { loggedMissingScopes.Delete(account) })
	logMissingGrantedScopes(account, []string{ScopeGmailSettingsBasic}, ScopeProvenanceGranted)

	logged := buf.String()
	if !strings.Contains(logged, `account="backup (old)@example.com"`) {
		t.Errorf("account label not quoted: %s", logged)
	}
	if strings.Contains(logged, "gsuite-mcp auth backup") || !strings.Contains(logged, "with: gsuite-mcp auth\n") {
		t.Errorf("unsafe label copied into the suggested command: %s", logged)
	}
}

func TestLogMissingScopesForStoredAccounts_LogsLoadFailure(t *testing.T) {
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatalf("config dir: %v", err)
	}

	const (
		badEmail = "broken@example.com"
		secret   = "super-secret-not-json"
	)
	loggedMissingScopes.Delete(badEmail)
	path := config.CredentialPathForEmail(badEmail)
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	LogMissingScopesForStoredAccounts()

	logged := buf.String()
	if strings.Contains(logged, secret) {
		t.Fatal("load-failure log contained token material")
	}
	if !strings.Contains(logged, `account="`+badEmail+`"`) || !strings.Contains(logged, "load failed") {
		t.Fatal("expected a logged load failure for the unreadable token")
	}
}
