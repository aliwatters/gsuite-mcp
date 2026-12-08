package auth

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
	searchconsole "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func writeCredentialFixture(t *testing.T, email string, fields map[string]any) {
	t.Helper()
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatalf("config dir: %v", err)
	}
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail(email), body, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
}

func tokenEndpoint(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(body)); err != nil {
			t.Errorf("writing token response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestScopeProvenance_GrantedWhenResponseHasScope(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	const email = "prov-granted@example.com"
	tok := (&oauth2.Token{AccessToken: "a", RefreshToken: "r", Expiry: time.Now().Add(time.Hour)}).
		WithExtra(map[string]any{"scope": "openid " + ScopeGmailSettingsBasic})
	if err := m.saveTokenForEmail(email, tok); err != nil {
		t.Fatalf("save: %v", err)
	}
	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if stored.ScopeProvenance != ScopeProvenanceGranted {
		t.Fatalf("provenance = %q, want %q", stored.ScopeProvenance, ScopeProvenanceGranted)
	}
}

func TestScopeProvenance_RequestedAssumedOnNewGrantWithoutScope(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	const email = "prov-assumed@example.com"
	if err := m.saveTokenForEmail(email, &oauth2.Token{AccessToken: "a", RefreshToken: "r"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if stored.ScopeProvenance != ScopeProvenanceRequestedAssumed {
		t.Fatalf("provenance = %q, want %q", stored.ScopeProvenance, ScopeProvenanceRequestedAssumed)
	}
}

func TestScopeProvenance_RefreshOmittingScopeNeverUpgrades(t *testing.T) {
	cases := []struct {
		name   string
		stored string // scope_provenance in the file; "" = legacy
		want   string
	}{
		{"legacy stays unknown", "", ScopeProvenanceUnknown},
		{"unknown stays unknown", ScopeProvenanceUnknown, ScopeProvenanceUnknown},
		{"requested-assumed stays", ScopeProvenanceRequestedAssumed, ScopeProvenanceRequestedAssumed},
		{"granted stays granted", ScopeProvenanceGranted, ScopeProvenanceGranted},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(oauthTokenCmdEnv, "")
			m := newTestManager(t, t.TempDir())
			email := "refresh-prov-" + string(rune('a'+i)) + "@example.com"
			m.oauthConfig.Endpoint.TokenURL = tokenEndpoint(t, `{"access_token":"refreshed","token_type":"Bearer","expires_in":3600}`).URL
			fields := map[string]any{
				"token":         "old",
				"refresh_token": "refresh",
				"scopes":        []string{"openid", ScopeGmailSettingsBasic},
				"expiry":        time.Now().Add(-time.Hour),
			}
			if tc.stored != "" {
				fields["scope_provenance"] = tc.stored
			}
			writeCredentialFixture(t, email, fields)

			if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			stored, err := loadTokenFromFile(email)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if stored.Token != "refreshed" {
				t.Fatalf("refreshed token not saved")
			}
			if stored.ScopeProvenance != tc.want {
				t.Fatalf("provenance = %q, want %q", stored.ScopeProvenance, tc.want)
			}
			if len(stored.Scopes) != 2 {
				t.Fatalf("scopes not preserved: %v", stored.Scopes)
			}
		})
	}
}

func TestScopeProvenance_RefreshWithScopeIsGranted(t *testing.T) {
	t.Setenv(oauthTokenCmdEnv, "")
	m := newTestManager(t, t.TempDir())
	const email = "refresh-granted@example.com"
	m.oauthConfig.Endpoint.TokenURL = tokenEndpoint(t, `{"access_token":"refreshed","token_type":"Bearer","expires_in":3600,"scope":"openid `+ScopeGmailSettingsBasic+`"}`).URL
	writeCredentialFixture(t, email, map[string]any{
		"token": "old", "refresh_token": "refresh", "scopes": []string{"openid"}, "expiry": time.Now().Add(-time.Hour),
	})
	if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if stored.ScopeProvenance != ScopeProvenanceGranted {
		t.Fatalf("provenance = %q, want granted", stored.ScopeProvenance)
	}
}

func TestLoadTokenViaCmd_KeepsScopeProvenance(t *testing.T) {
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	const email = "cmd-prov@example.com"
	writeCredentialFixture(t, email, map[string]any{
		"refresh_token": email, "scopes": []string{"openid"}, "scope_provenance": ScopeProvenanceRequestedAssumed,
	})
	tok, err := loadTokenViaCmd(email, "echo") // echo prints the account, which is the stored refresh token
	if err != nil {
		t.Fatalf("loadTokenViaCmd: %v", err)
	}
	if tok.ScopeProvenance != ScopeProvenanceRequestedAssumed {
		t.Fatalf("provenance = %q, want requested-assumed", tok.ScopeProvenance)
	}
}

func TestLogMissingGrantedScopes_LegacyProvenanceIsUnconfirmed(t *testing.T) {
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	buf := captureLog(t)
	const account = "legacy-complete@example.com"
	t.Cleanup(func() { loggedMissingScopes.Delete(account) })
	loggedMissingScopes.Delete(account)

	// A full scope list with no provenance must not be reported as complete.
	logMissingGrantedScopes(account, DefaultScopes, "")
	logMissingGrantedScopes(account, DefaultScopes, "")

	logged := buf.String()
	if !strings.Contains(logged, `account="`+account+`"`) || !strings.Contains(logged, "scope_provenance=unknown") ||
		!strings.Contains(logged, "not confirmed") {
		t.Fatalf("legacy credential not reported as unconfirmed: %q", logged)
	}
	if strings.Count(logged, "not confirmed") != 1 {
		t.Fatalf("unconfirmed notice should be logged once: %q", logged)
	}

	buf.Reset()
	const granted = "confirmed@example.com"
	t.Cleanup(func() { loggedMissingScopes.Delete(granted) })
	logMissingGrantedScopes(granted, DefaultScopes, ScopeProvenanceGranted)
	if buf.Len() != 0 {
		t.Fatalf("granted complete scopes should be silent: %q", buf.String())
	}
}

func TestLoadTokenFromFile_LegacyCredentialLoadsAsUnknown(t *testing.T) {
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	const email = "legacy-load@example.com"
	t.Cleanup(func() { loggedMissingScopes.Delete(email) })
	loggedMissingScopes.Delete(email)
	writeCredentialFixture(t, email, map[string]any{"token": "t", "refresh_token": "r", "scopes": DefaultScopes})
	buf := captureLog(t)
	tok, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if tok.ScopeProvenance != "" {
		t.Fatalf("loading must not invent provenance, got %q", tok.ScopeProvenance)
	}
	if !strings.Contains(buf.String(), "scope_provenance=unknown") {
		t.Fatalf("expected unconfirmed notice: %q", buf.String())
	}
}

func TestLogMissingGrantedScopes_ReportsMissingWebmastersScope(t *testing.T) {
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	const account = "webmasters-gap@example.com"
	t.Cleanup(func() { loggedMissingScopes.Delete(account) })
	loggedMissingScopes.Delete(account)

	granted := slices.DeleteFunc(slices.Clone(DefaultScopes), func(scope string) bool {
		return scope == searchconsole.WebmastersScope
	})
	if len(granted) != len(DefaultScopes)-1 {
		t.Fatal("webmasters was not in DefaultScopes")
	}

	buf := captureLog(t)
	logMissingGrantedScopes(account, granted, ScopeProvenanceGranted)
	logged := buf.String()
	if !strings.Contains(logged, searchconsole.WebmastersScope) {
		t.Fatalf("log omitted webmasters: %s", logged)
	}
	if strings.Contains(logged, searchconsole.WebmastersReadonlyScope) {
		t.Fatalf("log reported the readonly scope: %s", logged)
	}
	if !strings.Contains(logged, "gsuite-mcp auth "+account) {
		t.Fatalf("log omitted re-auth command: %s", logged)
	}
}

func TestLogMissingScopesForStoredAccounts_MalformedExpiryDoesNotLeak(t *testing.T) {
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	const (
		email  = "bad-expiry@example.com"
		secret = "SUPER-SECRET-EXPIRY-VALUE"
		access = "SUPER-SECRET-ACCESS"
	)
	loggedMissingScopes.Delete(email)
	writeCredentialFixture(t, email, map[string]any{"token": access, "refresh_token": "r", "expiry": secret})
	buf := captureLog(t)

	LogMissingScopesForStoredAccounts()

	logged := buf.String()
	for _, s := range []string{secret, access} {
		if strings.Contains(logged, s) {
			t.Fatalf("log leaked credential content: %q", logged)
		}
	}
	if !strings.Contains(logged, `account="`+email+`"`) || !strings.Contains(logged, `field="expiry"`) {
		t.Fatalf("expected quoted account and sanitized field, got %q", logged)
	}

	// The returned error from the loader must not echo content either.
	_, err := loadTokenFromFile(email)
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("loader error missing or leaking: %v", err)
	}
}

func TestLogMissingScopesForStoredAccounts_InvalidJSONDoesNotLeak(t *testing.T) {
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	const email = "bad-json@example.com"
	if err := os.WriteFile(config.CredentialPathForEmail(email), []byte(`{"token":"SECRET-TOKEN" oops`), 0o600); err != nil {
		t.Fatal(err)
	}
	buf := captureLog(t)
	LogMissingScopesForStoredAccounts()
	logged := buf.String()
	if strings.Contains(logged, "SECRET-TOKEN") || !strings.Contains(logged, `reason="invalid JSON"`) {
		t.Fatalf("unexpected log: %q", logged)
	}
}

func TestLogMissingGrantedScopes_QuotesAccountInUnknownNotice(t *testing.T) {
	buf := captureLog(t)
	const account = "weird label@example.com"
	t.Cleanup(func() { loggedMissingScopes.Delete(account) })
	loggedMissingScopes.Delete(account)
	logMissingGrantedScopes(account, nil, "")
	if !strings.Contains(buf.String(), `account="weird label@example.com"`) {
		t.Fatalf("unknown-scope notice did not quote the account: %q", buf.String())
	}
}

func TestReauthGuidance_StopsServerAndNamesAccount(t *testing.T) {
	g := reauthGuidance("a@example.com")
	for _, want := range []string{"stop any running gsuite-mcp MCP server first", "sign in as a@example.com", "gsuite-mcp auth a@example.com"} {
		if !strings.Contains(g, want) {
			t.Errorf("guidance missing %q: %s", want, g)
		}
	}
	if u := reauthGuidance("bad;rm"); strings.Contains(u, "bad;rm") {
		t.Errorf("unsafe account echoed: %s", u)
	}
}
