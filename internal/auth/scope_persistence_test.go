package auth

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestRefreshPreservesUnknownGrantWhenScopeOmitted(t *testing.T) {
	t.Setenv(oauthTokenCmdEnv, "")
	m := newTestManager(t, t.TempDir())
	const email = "unknown-grant@example.com"
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"access_token":"refreshed-access","token_type":"Bearer","expires_in":3600}`)); err != nil {
			t.Errorf("writing token response: %v", err)
		}
	}))
	t.Cleanup(endpoint.Close)
	m.oauthConfig.Endpoint.TokenURL = endpoint.URL
	if err := m.saveTokenWithScopeFallback(email, &oauth2.Token{
		AccessToken:  "legacy-access",
		RefreshToken: "legacy-refresh",
		Expiry:       time.Now().Add(-time.Hour),
	}, nil, ""); err != nil {
		t.Fatalf("save legacy credential: %v", err)
	}

	if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load refreshed credential: %v", err)
	}
	if stored.Token != "refreshed-access" || stored.RefreshToken != "legacy-refresh" || len(stored.Scopes) != 0 {
		t.Fatal("refresh should save the new access token while preserving the refresh token and unknown scope metadata")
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
	if !slices.Equal(stored.Scopes, m.oauthConfig.Scopes) {
		t.Errorf("saved grant scopes = %v, want %v", stored.Scopes, m.oauthConfig.Scopes)
	}
}
