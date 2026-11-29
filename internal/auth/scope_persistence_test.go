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

	"github.com/aliwatters/gsuite-mcp/internal/config"
	"golang.org/x/oauth2"
)

func TestRefreshPreservesUnknownGrantWhenScopeOmitted(t *testing.T) {
	t.Run("no scope list", func(t *testing.T) {
		testRefreshWithUnknownScopes(t, nil)
	})
	t.Run("legacy requested scope list", func(t *testing.T) {
		testRefreshWithUnknownScopes(t, DefaultScopes)
	})
}

func testRefreshWithUnknownScopes(t *testing.T, legacyScopes []string) {
	t.Helper()
	t.Setenv(oauthTokenCmdEnv, "")
	m := newTestManager(t, t.TempDir())
	const email = "unknown-grant@example.com"
	loggedMissingScopes.Delete(email)
	t.Cleanup(func() { loggedMissingScopes.Delete(email) })
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"access_token":"refreshed-access","token_type":"Bearer","expires_in":3600}`)); err != nil {
			t.Errorf("writing token response: %v", err)
		}
	}))
	t.Cleanup(endpoint.Close)
	m.oauthConfig.Endpoint.TokenURL = endpoint.URL
	// The old writer stored requested scopes even for a partial grant.
	legacy := Token{
		Token:        "legacy-access",
		RefreshToken: "legacy-refresh",
		Scopes:       legacyScopes,
		Expiry:       time.Now().Add(-time.Hour),
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy credential: %v", err)
	}
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatalf("create credential directory: %v", err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail(email), data, 0o600); err != nil {
		t.Fatalf("write legacy credential: %v", err)
	}
	var buf bytes.Buffer
	writer := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(writer) })
	LogMissingScopesForStoredAccounts()
	if !strings.Contains(buf.String(), "granted scopes not recorded") {
		t.Fatal("expected startup to identify the legacy list as unrecorded grant metadata")
	}

	if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load refreshed credential: %v", err)
	}
	if stored.Token != "refreshed-access" || stored.RefreshToken != "legacy-refresh" || stored.ScopesRecorded || !slices.Equal(stored.Scopes, legacy.Scopes) {
		t.Fatal("refresh should retain the legacy list without treating it as granted scopes")
	}
}

func TestNewGrantUsesRequestedScopesWhenScopeOmitted(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	const email = "reauthorized@example.com"
	oldToken := &oauth2.Token{AccessToken: "old-access", RefreshToken: "old-refresh"}
	if err := m.saveTokenForEmail(email, oldToken); err != nil {
		t.Fatalf("save original grant: %v", err)
	}
	m.oauthConfig.Scopes = append(m.oauthConfig.Scopes, ScopeGmailSettingsBasic)
	newToken := &oauth2.Token{AccessToken: "new-access", RefreshToken: "new-refresh"}
	if err := m.saveTokenForEmail(email, newToken); err != nil {
		t.Fatalf("save new grant: %v", err)
	}
	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load new grant: %v", err)
	}
	if !stored.ScopesRecorded || !slices.Equal(stored.Scopes, m.oauthConfig.Scopes) {
		t.Errorf("saved grant scopes = %v (recorded=%t), want recorded %v", stored.Scopes, stored.ScopesRecorded, m.oauthConfig.Scopes)
	}
}
