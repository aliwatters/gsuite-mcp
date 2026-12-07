package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/config"
	"golang.org/x/oauth2"
)

func TestDiagnoseOAuthCallback(t *testing.T) {
	secret := "super-secret-value"
	tests := []struct {
		name         string
		code         string
		desc         string
		want         error
		unwant       []error
		title        string
		contains     []string
		excludes     []string
		helpContains []string
	}{
		{
			name:     "admin policy description",
			code:     "access_denied",
			desc:     "Admin policy restricts access",
			want:     ErrOAuthAdminPolicy,
			unwant:   []error{ErrOAuthAudience, ErrOAuthConsentCancelled},
			title:    "Workspace Admin Policy",
			contains: []string{"error=access_denied", "error_description=Admin policy restricts access"},
		},
		{
			name:     "admin policy error code",
			code:     "admin_policy_enforced",
			desc:     "",
			want:     ErrOAuthAdminPolicy,
			title:    "Workspace Admin Policy",
			contains: []string{"error=admin_policy_enforced"},
			excludes: []string{"error_description="},
		},
		{
			name:     "org internal audience",
			code:     "org_internal",
			desc:     "",
			want:     ErrOAuthAudience,
			unwant:   []error{ErrOAuthAdminPolicy, ErrOAuthConsentCancelled},
			title:    "Testing or Audience",
			contains: []string{"error=org_internal"},
			helpContains: []string{
				"Internal",
				"does not change the app's publishing status",
				"not detected automatically",
			},
		},
		{
			name:   "testing test-user description",
			code:   "access_denied",
			desc:   "The app is currently being tested, and can only be accessed by developer-approved testers.",
			want:   ErrOAuthAudience,
			unwant: []error{ErrOAuthAdminPolicy},
			title:  "Testing or Audience",
			contains: []string{
				"error=access_denied",
				"developer-approved testers.",
			},
			helpContains: []string{"Test users", "does not change the app's publishing status"},
		},
		{
			name:     "verification process is testing not admin",
			code:     "access_denied",
			desc:     "gsuite-mcp has not completed the Google verification process",
			want:     ErrOAuthAudience,
			unwant:   []error{ErrOAuthAdminPolicy},
			contains: []string{"has not completed the Google verification process"},
		},
		{
			name:     "testing restriction that mentions an administrator as a contact",
			code:     "access_denied",
			desc:     "Access is restricted to developer-approved testers. Contact your administrator for details.",
			want:     ErrOAuthAudience,
			unwant:   []error{ErrOAuthAdminPolicy},
			contains: []string{"Access is restricted to developer-approved testers. Contact your administrator for details."},
		},
		{
			name:     "user denied",
			code:     "access_denied",
			desc:     "User denied access",
			want:     ErrOAuthConsentCancelled,
			unwant:   []error{ErrOAuthAdminPolicy, ErrOAuthAudience, ErrOAuthAccessDenied},
			title:    "Consent Cancelled",
			contains: []string{"error_description=User denied access"},
		},
		{
			name:     "user canceled spelling",
			code:     "access_denied",
			desc:     "The user canceled the request",
			want:     ErrOAuthConsentCancelled,
			contains: []string{"The user canceled the request"},
		},
		{
			name:     "standard access denied wording leaves the actor unknown",
			code:     "access_denied",
			desc:     "The resource owner or authorization server denied the request.",
			want:     ErrOAuthAccessDenied,
			contains: []string{"The resource owner or authorization server denied the request."},
		},
		{
			name:     "explicit organization error wins over generic guidance",
			code:     "org_internal",
			desc:     "Contact your administrator for details.",
			want:     ErrOAuthAudience,
			contains: []string{"Contact your administrator for details."},
		},
		{
			name:     "generic instructions to contact an administrator are inconclusive",
			code:     "access_denied",
			desc:     "Contact your administrator for details.",
			want:     ErrOAuthAccessDenied,
			contains: []string{"Contact your administrator for details."},
		},
		{
			name:   "empty description is not an admin block",
			code:   "access_denied",
			desc:   "",
			want:   ErrOAuthAccessDenied,
			unwant: []error{ErrOAuthAdminPolicy, ErrOAuthAudience, ErrOAuthConsentCancelled},
			title:  "Access Denied",
			contains: []string{
				"error=access_denied",
			},
			excludes: []string{"error_description="},
			helpContains: []string{
				"cause not distinguished",
				"not detected automatically",
				"No credentials were saved",
			},
		},
		{
			name:     "unverified alone is not an admin block",
			code:     "access_denied",
			desc:     "unverified app",
			want:     ErrOAuthAccessDenied,
			unwant:   []error{ErrOAuthAdminPolicy},
			contains: []string{"error_description=unverified app"},
		},
		{
			name:     "restricted alone is not an admin block",
			code:     "access_denied",
			desc:     "restricted",
			want:     ErrOAuthAccessDenied,
			unwant:   []error{ErrOAuthAdminPolicy},
			contains: []string{"error_description=restricted"},
		},
		{
			name:     "unverified plus admin policy",
			code:     "access_denied",
			desc:     "unverified app blocked by admin policy",
			want:     ErrOAuthAdminPolicy,
			contains: []string{"unverified app blocked by admin policy"},
		},
		{
			name:     "redirect mismatch stays verbatim",
			code:     "redirect_uri_mismatch",
			desc:     "Bad Request",
			unwant:   []error{ErrOAuthAdminPolicy, ErrOAuthAudience, ErrOAuthConsentCancelled, ErrOAuthAccessDenied},
			contains: []string{"error=redirect_uri_mismatch", "error_description=Bad Request"},
		},
		{
			name:     "client secret is redacted",
			code:     "access_denied",
			desc:     "client_secret=" + secret,
			want:     ErrOAuthAccessDenied,
			contains: []string{"error=access_denied", "client_secret=[redacted]"},
			excludes: []string{secret},
		},
		{
			name:     "authorization code in the description is redacted",
			code:     "access_denied",
			desc:     "code=authcode-should-not-leak",
			want:     ErrOAuthAccessDenied,
			contains: []string{"code=[redacted]"},
			excludes: []string{"authcode-should-not-leak"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := diagnoseOAuthCallback(tt.code, tt.desc)
			if tt.want != nil && !errors.Is(got.Err, tt.want) {
				t.Fatalf("errors.Is(%v) = false, want %v", got.Err, tt.want)
			}
			for _, sentinel := range tt.unwant {
				if errors.Is(got.Err, sentinel) {
					t.Fatalf("error %v unexpectedly matches %v", got.Err, sentinel)
				}
			}
			for _, text := range tt.contains {
				if !strings.Contains(got.Err.Error(), text) || !strings.Contains(got.Original, text) || !strings.Contains(got.BrowserMessage, text) {
					t.Fatalf("missing %q in err=%v original=%q message=%q", text, got.Err, got.Original, got.BrowserMessage)
				}
			}
			for _, text := range tt.excludes {
				blob := got.Err.Error() + got.Original + got.BrowserMessage
				if strings.Contains(blob, text) {
					t.Fatalf("output contains %q", text)
				}
			}
			if tt.title != "" && !strings.Contains(got.Title, tt.title) {
				t.Fatalf("title %q does not contain %q", got.Title, tt.title)
			}
			if len(tt.helpContains) > 0 {
				var help bytes.Buffer
				got.writeHelp(&help)
				for _, text := range tt.helpContains {
					if !strings.Contains(help.String(), text) {
						t.Fatalf("help missing %q:\n%s", text, help.String())
					}
				}
			}
		})
	}
}

func TestReportOAuthCallbackErrorLogsOriginalWithoutCodeOrSecret(t *testing.T) {
	secret := "super-secret-value"
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	req := httptest.NewRequest(http.MethodGet,
		"/oauth2callback?state=test-state&error=access_denied&error_description="+url.QueryEscape("Admin policy restricts access")+"&code=authcode-should-not-leak&client_secret="+secret,
		nil)
	w := httptest.NewRecorder()
	err := reportOAuthCallbackError(w, req.URL.Query().Get("error"), req.URL.Query().Get("error_description"))
	if !errors.Is(err, ErrOAuthAdminPolicy) {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), "Admin policy restricts access") {
		t.Fatalf("original description missing: %v", err)
	}
	blob := logs.String() + w.Body.String() + err.Error()
	if strings.Contains(blob, "authcode-should-not-leak") || strings.Contains(blob, secret) {
		t.Fatal("callback log or page contains an authorization code or client secret")
	}
	if !strings.Contains(logs.String(), "[oauth] callback error: error=access_denied error_description=Admin policy restricts access") {
		t.Fatalf("log missing verbatim error: %s", logs.String())
	}
}

func TestReportOAuthCallbackErrorRedactsStructuredCredentials(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	desc := `Consent failed: {"client_secret":"fixture-secret-value", "refresh_token": "fixture-refresh-value"}, access_token: fixture-access-value`
	w := httptest.NewRecorder()
	err := reportOAuthCallbackError(w, "access_denied", desc)
	for _, output := range []string{w.Body.String(), err.Error(), logs.String()} {
		for _, secret := range []string{"fixture-secret-value", "fixture-refresh-value", "fixture-access-value"} {
			if strings.Contains(output, secret) {
				t.Fatal("callback diagnostic exposed credential material")
			}
		}
		if !strings.Contains(output, "Consent failed") || strings.Count(output, "[redacted]") != 3 {
			t.Fatal("callback diagnostic lost the failure or a redaction marker")
		}
	}
}

func TestOAuthCallbackTimeoutDoesNotClaimBrowserBlockDetected(t *testing.T) {
	msg := oauthCallbackTimeoutError().Error()
	if !strings.Contains(msg, "not visible here") || !strings.Contains(msg, "Error 403: access_denied") {
		t.Fatalf("timeout message = %q", msg)
	}
	if strings.Contains(strings.ToLower(msg), "detected") {
		t.Fatalf("timeout message claims the 403 was detected: %q", msg)
	}
}

func TestAuthCodeOptions(t *testing.T) {
	cfg := &oauth2.Config{
		ClientID:     "client-id",
		ClientSecret: "client-secret-should-not-appear",
		Endpoint:     oauth2.Endpoint{AuthURL: "https://accounts.google.com/o/oauth2/auth"},
		RedirectURL:  "http://localhost:38917/oauth2callback",
		Scopes:       []string{"openid"},
	}

	hinted, err := url.Parse(cfg.AuthCodeURL("state", authCodeOptions("new@workspace.example")...))
	if err != nil {
		t.Fatal(err)
	}
	if hinted.Query().Get("login_hint") != "new@workspace.example" {
		t.Fatalf("login_hint = %q", hinted.Query().Get("login_hint"))
	}
	if hinted.Query().Get("prompt") != "consent select_account" {
		t.Fatalf("prompt = %q", hinted.Query().Get("prompt"))
	}
	if hinted.Query().Get("access_type") != "offline" {
		t.Fatalf("access_type = %q", hinted.Query().Get("access_type"))
	}
	if strings.Contains(hinted.String(), "client-secret-should-not-appear") {
		t.Fatal("authorize URL contains the client secret")
	}

	plain, err := url.Parse(cfg.AuthCodeURL("state", authCodeOptions("")...))
	if err != nil {
		t.Fatal(err)
	}
	if plain.Query().Get("login_hint") != "" {
		t.Fatalf("login_hint = %q", plain.Query().Get("login_hint"))
	}
	if plain.Query().Get("prompt") != "consent" {
		t.Fatalf("prompt = %q", plain.Query().Get("prompt"))
	}
}

func TestStoreConsentedAccountMismatchDoesNotSaveOrChangeDefault(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	marker := []byte("{\"oauth_port\":9000,\"note\":\"unchanged\"}\n")
	if err := os.WriteFile(config.ConfigPath(), marker, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail("zebra@example.com"), []byte(`{"token":"old"}`), 0600); err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	token := &oauth2.Token{AccessToken: "access-token-do-not-leak", RefreshToken: "refresh-token-do-not-leak"}
	saved, err := m.storeConsentedAccount("new@workspace.example", "other@gmail.com", token)
	if saved != "" {
		t.Fatalf("saved %q on mismatch", saved)
	}
	if !errors.Is(err, ErrWrongAccountConsent) {
		t.Fatalf("error = %v", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "access-token-do-not-leak") || strings.Contains(msg, "refresh-token-do-not-leak") || strings.Contains(msg, "test-secret") {
		t.Fatal("mismatch error contains a credential secret")
	}
	for _, text := range []string{"new@workspace.example", "other@gmail.com", "no credentials were saved", "default account was not changed"} {
		if !strings.Contains(msg, text) {
			t.Fatalf("error %q missing %q", msg, text)
		}
	}
	if strings.Contains(logs.String(), "access-token-do-not-leak") || strings.Contains(logs.String(), "refresh-token-do-not-leak") {
		t.Fatal("mismatch log contains a token")
	}

	emails, err := config.GetAuthenticatedEmails()
	if err != nil {
		t.Fatal(err)
	}
	if len(emails) != 1 || emails[0] != "zebra@example.com" {
		t.Fatalf("credentials = %v", emails)
	}
	if got := config.GetDefaultEmail(); got != "zebra@example.com" {
		t.Fatalf("default = %q", got)
	}
	gotConfig, err := os.ReadFile(config.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(gotConfig) != string(marker) {
		t.Fatalf("config.json changed on mismatched consent")
	}
}

func TestStoreConsentedAccountNewMailboxKeepsPreviousDefault(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.ConfigPath(), []byte("{\"oauth_port\":9000,\"note\":\"keep-me\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail("zebra@example.com"), []byte(`{"token":"old"}`), 0600); err != nil {
		t.Fatal(err)
	}

	token := &oauth2.Token{AccessToken: "access-token-do-not-leak", RefreshToken: "refresh-token-do-not-leak"}
	saved, err := m.storeConsentedAccount("new@workspace.example", "new@workspace.example", token)
	if err != nil {
		t.Fatal(err)
	}
	if saved != "new@workspace.example" {
		t.Fatalf("saved = %q", saved)
	}
	if got := config.GetDefaultEmail(); got != "zebra@example.com" {
		t.Fatalf("default = %q, want previous account zebra@example.com", got)
	}
	if _, err := os.Stat(config.CredentialPathForEmail("new@workspace.example")); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(config.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "access-token-do-not-leak") || strings.Contains(string(data), "refresh-token-do-not-leak") || strings.Contains(string(data), "test-secret") {
		t.Fatal("config.json contains a credential secret")
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	if root["default_account"] != "zebra@example.com" || root["note"] != "keep-me" || root["oauth_port"] != float64(9000) {
		t.Fatalf("config.json = %#v", root)
	}
}

func TestStoreConsentedAccountReusesExistingFilename(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail("Owner@Workspace.example"), []byte(`{"token":"old"}`), 0600); err != nil {
		t.Fatal(err)
	}

	saved, err := m.storeConsentedAccount("owner@workspace.example", "owner@workspace.example", &oauth2.Token{
		AccessToken:  "access-2",
		RefreshToken: "refresh-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved != "Owner@Workspace.example" {
		t.Fatalf("saved = %q", saved)
	}
	emails, err := config.GetAuthenticatedEmails()
	if err != nil {
		t.Fatal(err)
	}
	if len(emails) != 1 || emails[0] != "Owner@Workspace.example" {
		t.Fatalf("credentials = %v", emails)
	}
}

func TestStoreConsentedAccountKeepsFallbackDefaultWhenOldPinReturns(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.ConfigPath(), []byte(`{"default_account":"alice@example.com"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail("zebra@example.com"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := config.GetDefaultEmail(); got != "zebra@example.com" {
		t.Fatalf("default before consent = %q", got)
	}
	if _, err := m.storeConsentedAccount("alice@example.com", "alice@example.com", &oauth2.Token{
		AccessToken: "access", RefreshToken: "refresh",
	}); err != nil {
		t.Fatal(err)
	}
	if got := config.GetDefaultEmail(); got != "zebra@example.com" {
		t.Fatalf("default after consent = %q, want the previous default zebra@example.com", got)
	}
}

func TestStoreConsentedAccountConcurrentFirstConsentsKeepDefault(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	for attempt := range 10 {
		config.SetConfigDir(filepath.Join(dir, strconv.Itoa(attempt)))
		if err := config.EnsureConfigDir(); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		done := make(chan error, 2)
		for _, email := range []string{"zebra@example.com", "alice@example.com"} {
			go func() {
				<-start
				_, err := m.storeConsentedAccount(email, email, &oauth2.Token{
					AccessToken: "fixture-access", RefreshToken: "fixture-refresh",
				})
				done <- err
			}()
		}
		close(start)
		for range 2 {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		if t.Failed() {
			return
		}
		cfg, err := config.LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DefaultAccount == "" || config.GetDefaultEmail() != cfg.DefaultAccount {
			t.Fatalf("attempt %d: second consent did not pin the first mailbox", attempt)
		}
	}
}
