package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/analytics"
	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/config"
)

func TestDescribeTokenCheckError(t *testing.T) {
	t.Run("expired or revoked refresh token", func(t *testing.T) {
		tokenErr := fmt.Errorf("outer: %w", fmt.Errorf("loading token for user@example.com: %w", auth.ErrAuthExpired))
		status, guidance := describeTokenCheckError(tokenErr)

		if status != "refresh token expired or revoked: outer: loading token for user@example.com: auth_expired" {
			t.Fatalf("status = %q", status)
		}
		wantGuidance := "Run 'gsuite-mcp auth' and sign in with this account to re-authenticate."
		if guidance != wantGuidance {
			t.Fatalf("guidance = %q", guidance)
		}
		if strings.Contains(guidance, "Retry") || strings.Contains(guidance, "only if this error persists") {
			t.Fatalf("expired token suggested a retry: %q", guidance)
		}
	})

	t.Run("transient network error", func(t *testing.T) {
		tokenErr := fmt.Errorf("refreshing token for user@example.com: %w", errors.New("dial tcp: i/o timeout"))
		status, guidance := describeTokenCheckError(tokenErr)

		if status != "transient credential or network error: refreshing token for user@example.com: dial tcp: i/o timeout" {
			t.Fatalf("status = %q", status)
		}
		wantGuidance := "Retry the check and verify network connectivity first. Run 'gsuite-mcp auth' only if this error persists."
		if guidance != wantGuidance {
			t.Fatalf("guidance = %q", guidance)
		}
		if !strings.Contains(status, "dial tcp: i/o timeout") {
			t.Fatalf("underlying error not preserved: %q", status)
		}
		if guidance == "Run 'gsuite-mcp auth' and sign in with this account to fix." ||
			guidance == "Run 'gsuite-mcp auth' and sign in with this account to re-authenticate." {
			t.Fatalf("transient error used unconditional re-auth guidance: %q", guidance)
		}
	})

	t.Run("invalid_grant text without sentinel stays transient", func(t *testing.T) {
		// Classification uses errors.Is(auth.ErrAuthExpired), not a substring match.
		tokenErr := errors.New("oauth2: invalid_grant")
		status, guidance := describeTokenCheckError(tokenErr)

		if strings.Contains(status, "expired or revoked") {
			t.Fatalf("status = %q", status)
		}
		if !strings.Contains(status, "oauth2: invalid_grant") {
			t.Fatalf("underlying error not preserved: %q", status)
		}
		if !strings.Contains(guidance, "only if this error persists") {
			t.Fatalf("guidance = %q", guidance)
		}
	})
}

func TestBuildAPIChecksIncludesSearchConsole(t *testing.T) {
	base := buildAPIChecks(config.Config{})
	found := false
	for _, check := range base {
		if check.apiID == searchConsoleAPIID {
			found = true
			if check.name != "Google Search Console API" {
				t.Fatalf("name = %q", check.name)
			}
		}
	}
	if !found {
		t.Fatal("default checks missing the Search Console probe")
	}
	enabled := buildAPIChecks(config.Config{Features: &config.Features{Chat: true, Meet: true, DriveActivity: true}})
	if !slices.Contains(apiCheckNames(enabled), "Google Search Console API") {
		t.Fatalf("enabled checks dropped Search Console: %v", apiCheckNames(enabled))
	}
}

func TestClassifySearchConsoleProbeError(t *testing.T) {
	const email = "owner@example.com"
	disabled := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Search Console API has not been used in project 123 before or it is disabled.",
	}
	insufficient := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Request had insufficient authentication scopes.",
		Errors: []googleapi.ErrorItem{{
			Reason:  "ACCESS_TOKEN_SCOPE_INSUFFICIENT",
			Message: "Request had insufficient authentication scopes.",
		}},
	}
	unauthorized := &googleapi.Error{Code: http.StatusUnauthorized, Message: "Invalid Credentials"}
	otherForbidden := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "The caller does not have permission",
		Errors:  []googleapi.ErrorItem{{Reason: "forbidden", Message: "The caller does not have permission"}},
	}

	tests := []struct {
		name   string
		err    error
		kind   string
		want   string
		unwant []string
	}{
		{
			name: "auth expired sentinel",
			err:  fmt.Errorf("Google Search Console API probe: %w", auth.ErrAuthExpired),
			kind: probeKindAuthExpired,
			want: "authentication expired or revoked — run 'gsuite-mcp auth " + email + "'",
			unwant: []string{
				"API not enabled",
				"lacks scope",
				"https://www.googleapis.com/auth/webmasters",
			},
		},
		{
			name: "unauthorized api response",
			err:  fmt.Errorf("Google Search Console API probe: %w", unauthorized),
			kind: probeKindAuthExpired,
			want: "authentication expired or revoked",
			unwant: []string{
				"API not enabled",
				"lacks scope",
				"webmasters",
			},
		},
		{
			name:   "invalid grant",
			err:    errors.New("oauth2: cannot fetch token: invalid_grant"),
			kind:   probeKindAuthExpired,
			want:   "authentication expired or revoked",
			unwant: []string{"API not enabled", "lacks scope"},
		},
		{
			name: "api disabled",
			err:  fmt.Errorf("Google Search Console API probe: %w", disabled),
			kind: probeKindAPIDisabled,
			want: "API not enabled",
			unwant: []string{
				"authentication expired",
				"lacks scope",
				"webmasters",
			},
		},
		{
			name: "missing webmasters scope",
			err:  fmt.Errorf("Google Search Console API probe: %w", insufficient),
			kind: probeKindMissingScope,
			want: "https://www.googleapis.com/auth/webmasters",
			unwant: []string{
				"API not enabled",
				"authentication expired",
				"webmasters.readonly",
			},
		},
		{
			name: "unrelated permission error",
			err:  otherForbidden,
			kind: probeKindOther,
			want: "The caller does not have permission",
			unwant: []string{
				"API not enabled",
				"authentication expired",
				"lacks scope",
			},
		},
		{
			name: "transport error",
			err:  errors.New("dial tcp: lookup searchconsole.googleapis.com: no such host"),
			kind: probeKindOther,
			want: "dial tcp: lookup searchconsole.googleapis.com",
			unwant: []string{
				"API not enabled",
				"authentication expired",
				"lacks scope",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			message, kind := classifySearchConsoleProbeError(email, tt.err)
			if kind != tt.kind {
				t.Fatalf("kind = %q, want %q (message %q)", kind, tt.kind, message)
			}
			if message != tt.want && !strings.Contains(message, tt.want) {
				t.Fatalf("message = %q, want %q", message, tt.want)
			}
			if tt.kind == probeKindMissingScope {
				if !strings.Contains(message, "lacks scope") || !strings.Contains(message, "gsuite-mcp auth "+email) {
					t.Fatalf("missing-scope message = %q", message)
				}
			}
			for _, phrase := range tt.unwant {
				if strings.Contains(message, phrase) {
					t.Fatalf("message %q contains %q", message, phrase)
				}
			}
		})
	}
}

func TestBuildAPIChecksOptionalFeatures(t *testing.T) {
	base := apiCheckNames(buildAPIChecks(config.Config{}))
	for _, name := range []string{"Google Chat API", "Google Meet API", "Google Drive Activity API", "Google Apps Script API", "Google Analytics Admin API"} {
		if slices.Contains(base, name) {
			t.Errorf("default checks include %s", name)
		}
	}

	all := apiCheckNames(buildAPIChecks(config.Config{Features: &config.Features{Chat: true, Meet: true, DriveActivity: true}}))
	if len(all) != len(base)+3 {
		t.Fatalf("enabled checks = %d, want %d (%v)", len(all), len(base)+3, all)
	}
	for _, name := range []string{"Google Chat API", "Google Meet API", "Google Drive Activity API"} {
		if !slices.Contains(all, name) {
			t.Errorf("enabled checks missing %s", name)
		}
	}
	for _, name := range base {
		if !slices.Contains(all, name) {
			t.Errorf("enabled checks dropped default probe %s", name)
		}
	}

	meetOnly := apiCheckNames(buildAPIChecks(config.Config{Features: &config.Features{Meet: true}}))
	if !slices.Contains(meetOnly, "Google Meet API") || slices.Contains(meetOnly, "Google Chat API") || slices.Contains(meetOnly, "Google Drive Activity API") || slices.Contains(meetOnly, "Google Apps Script API") || slices.Contains(meetOnly, "Google Analytics Admin API") {
		t.Fatalf("meet-only checks = %v", meetOnly)
	}

	scriptOnly := apiCheckNames(buildAPIChecks(config.Config{Features: &config.Features{AppsScript: true}}))
	if !slices.Contains(scriptOnly, "Google Apps Script API") || slices.Contains(scriptOnly, "Google Chat API") || slices.Contains(scriptOnly, "Google Analytics Admin API") {
		t.Fatalf("apps-script checks = %v", scriptOnly)
	}
	if len(scriptOnly) != len(base)+1 {
		t.Fatalf("apps script checks = %d, want %d", len(scriptOnly), len(base)+1)
	}

	analyticsOnly := apiCheckNames(buildAPIChecks(config.Config{Features: &config.Features{Analytics: true}}))
	if !slices.Contains(analyticsOnly, "Google Analytics Admin API") || slices.Contains(analyticsOnly, "Google Chat API") || slices.Contains(analyticsOnly, "Google Apps Script API") {
		t.Fatalf("analytics checks = %v", analyticsOnly)
	}
	if len(analyticsOnly) != len(base)+1 {
		t.Fatalf("analytics checks = %d, want %d", len(analyticsOnly), len(base)+1)
	}
}

func TestOptionalScopeCheck(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.MkdirAll(config.CredentialsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const email = "scope-check@example.com"
	writeScopeCredential(t, email, auth.DefaultScopes)

	if _, applicable := optionalScopeCheck(email, config.Config{}); applicable {
		t.Fatal("features off produced a scope check")
	}

	chatCfg := config.Config{Features: &config.Features{Chat: true}}
	res, applicable := optionalScopeCheck(email, chatCfg)
	if !applicable || res.OK {
		t.Fatalf("expected missing chat scopes, got ok=%v applicable=%v err=%q", res.OK, applicable, res.Error)
	}
	if !strings.Contains(res.Error, "https://www.googleapis.com/auth/chat.spaces.readonly") {
		t.Fatalf("error = %q", res.Error)
	}
	if strings.Contains(res.Error, "https://www.googleapis.com/auth/meetings.space.readonly") {
		t.Fatalf("meet scope reported for chat-only config: %q", res.Error)
	}
	if !strings.Contains(res.Error, "gsuite-mcp auth "+email) {
		t.Fatalf("error omitted re-auth command: %q", res.Error)
	}

	granted := slices.Concat(auth.DefaultScopes, auth.ChatScopes)
	writeScopeCredential(t, email, granted)
	res, applicable = optionalScopeCheck(email, chatCfg)
	if !applicable || !res.OK {
		t.Fatalf("granted chat scopes failed: ok=%v err=%q", res.OK, res.Error)
	}

	writeScopeCredential(t, email, nil)
	res, applicable = optionalScopeCheck(email, chatCfg)
	if !applicable || res.OK || !strings.Contains(res.Error, "not recorded") {
		t.Fatalf("unrecorded scopes: ok=%v applicable=%v err=%q", res.OK, applicable, res.Error)
	}
}

func TestOptionalScopeCheckDriveActivity(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.MkdirAll(config.CredentialsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const email = "activity-check@example.com"
	writeScopeCredential(t, email, auth.DefaultScopes)
	cfg := config.Config{Features: &config.Features{DriveActivity: true, Meet: true}}
	res, applicable := optionalScopeCheck(email, cfg)
	if !applicable || res.OK {
		t.Fatalf("expected missing optional scopes, got %+v applicable=%v", res, applicable)
	}
	if !strings.Contains(res.Error, auth.MeetScopes[0]) || !strings.Contains(res.Error, auth.DriveActivityScopes[0]) {
		t.Fatalf("error = %q", res.Error)
	}
	if strings.Contains(res.Error, auth.ChatScopes[0]) || strings.Contains(res.Error, auth.AppsScriptScopes[0]) {
		t.Fatalf("disabled feature scope reported: %q", res.Error)
	}
}

func TestOptionalScopeCheckAppsScript(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.MkdirAll(config.CredentialsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const email = "script-check@example.com"
	writeScopeCredential(t, email, auth.DefaultScopes)
	cfg := config.Config{Features: &config.Features{AppsScript: true}}
	res, applicable := optionalScopeCheck(email, cfg)
	if !applicable || res.OK {
		t.Fatalf("expected missing apps script scopes, got %+v applicable=%v", res, applicable)
	}
	if !strings.Contains(res.Error, auth.AppsScriptScopes[0]) || !strings.Contains(res.Error, auth.AppsScriptScopes[1]) {
		t.Fatalf("error = %q", res.Error)
	}
	if strings.Contains(res.Error, auth.ChatScopes[0]) {
		t.Fatalf("chat scope reported while chat is off: %q", res.Error)
	}
	if !strings.Contains(res.Error, "gsuite-mcp auth "+email) {
		t.Fatalf("error omitted re-auth command: %q", res.Error)
	}
}

func TestAnalyticsProbeGuidance(t *testing.T) {
	const email = "analytics-probe@example.com"
	msg, ok := guidanceForAccessProbe(analyticsAdminAPIID, email)
	if !ok || !strings.Contains(msg, "analyticsdata.googleapis.com") || !strings.Contains(msg, "gsuite-mcp auth "+email) {
		t.Fatalf("guidanceForAccessProbe = (%q, %v)", msg, ok)
	}
	if _, ok := guidanceForAccessProbe("gmail.googleapis.com", email); ok {
		t.Fatal("expected guidanceForAccessProbe to return false for gmail")
	}

	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.ClientSecretPath(), []byte(`{"installed":{"client_id":"test-client","client_secret":"test-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.ConfigPath(), []byte(`{"features":{"analytics":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeScopeCredential(t, email, slices.Concat(auth.DefaultScopes, auth.AnalyticsScopes))

	disabledErr := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Google Analytics Admin API has not been used in project 123456 before or it is disabled.",
	}
	deps := checkRunnerDeps{
		checkConfig: func() (*auth.Manager, string, error) { return &auth.Manager{}, "123456", nil },
		resolvePort: func() (int, bool, error) { return 38917, false, nil },
		getClient:   func(context.Context, *auth.Manager, string) (*http.Client, error) { return http.DefaultClient, nil },
		buildAPIs: func(cfg config.Config, acct string) []apiCheck {
			return []apiCheck{{
				name:    "Google Analytics Admin API",
				service: "analytics",
				apiID:   analyticsAdminAPIID,
				checkFunc: func(context.Context, *http.Client) error {
					return disabledErr
				},
			}}
		},
	}

	var stdout, stderr bytes.Buffer
	code := runCheckWithDeps([]string{"--json"}, &stdout, &stderr, deps)
	if code != checkExitStale {
		t.Fatalf("code = %d, want %d; stderr=%q", code, checkExitStale, stderr.String())
	}
	var report checkReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, api := range report.Accounts[0].APIs {
		if api.Name == "Google Analytics Admin API" {
			found = true
			if api.OK || !strings.Contains(api.Error, analytics.AccessGuidance(email)) || !strings.Contains(api.HelpURL, analyticsAdminAPIID) {
				t.Fatalf("unexpected analytics probe result: %+v", api)
			}
		}
	}
	if !found {
		t.Fatalf("Google Analytics Admin API missing from report: %+v", report.Accounts[0].APIs)
	}
}

func TestOptionalScopeCheckAnalytics(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.MkdirAll(config.CredentialsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const email = "analytics-check@example.com"
	writeScopeCredential(t, email, auth.DefaultScopes)
	cfg := config.Config{Features: &config.Features{Analytics: true}}
	res, applicable := optionalScopeCheck(email, cfg)
	if !applicable || res.OK {
		t.Fatalf("expected missing analytics scope, got %+v applicable=%v", res, applicable)
	}
	if !strings.Contains(res.Error, auth.AnalyticsScopes[0]) {
		t.Fatalf("error = %q", res.Error)
	}
	if strings.Contains(res.Error, auth.ChatScopes[0]) || strings.Contains(res.Error, auth.AppsScriptScopes[0]) {
		t.Fatalf("disabled feature scope reported: %q", res.Error)
	}
	if !strings.Contains(res.Error, "gsuite-mcp auth "+email) {
		t.Fatalf("error omitted re-auth command: %q", res.Error)
	}

	granted := slices.Concat(auth.DefaultScopes, auth.AnalyticsScopes)
	writeScopeCredential(t, email, granted)
	res, applicable = optionalScopeCheck(email, cfg)
	if !applicable || !res.OK {
		t.Fatalf("granted analytics scope failed: ok=%v err=%q", res.OK, res.Error)
	}
}

func TestBuildAPIChecksForAccountAndOptionalScopeFiltering(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{
		Features: &config.Features{Chat: true, AppsScript: true},
		Accounts: map[string]config.AccountProfile{
			"cal@example.com":     {Services: []string{"calendar", "tasks"}},
			"analyst@example.com": {Services: []string{"analytics"}},
			"team@example.com":    {ExcludeServices: []string{"gmail", "chat"}},
		},
	}

	calChecks := apiCheckNames(buildAPIChecksForAccount(cfg, "cal@example.com"))
	if !slices.Equal(calChecks, []string{"Google Calendar API", "Google Tasks API"}) {
		t.Fatalf("calChecks = %v", calChecks)
	}

	analystChecks := apiCheckNames(buildAPIChecksForAccount(cfg, "analyst@example.com"))
	if !slices.Equal(analystChecks, []string{"Google Analytics Admin API"}) {
		t.Fatalf("analystChecks = %v", analystChecks)
	}

	teamChecks := apiCheckNames(buildAPIChecksForAccount(cfg, "team@example.com"))
	if slices.Contains(teamChecks, "Gmail API") || slices.Contains(teamChecks, "Google Chat API") {
		t.Fatalf("excluded APIs present: %v", teamChecks)
	}
	if !slices.Contains(teamChecks, "Google Apps Script API") {
		t.Fatalf("expected enabled Apps Script probe for team: %v", teamChecks)
	}

	// cal@example.com does not have optional features enabled, so optionalScopeCheck must not fail.
	writeScopeCredential(t, "cal@example.com", []string{
		"openid",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/calendar.events",
		"https://www.googleapis.com/auth/tasks",
	})
	if _, applicable := optionalScopeCheck("cal@example.com", cfg); applicable {
		t.Fatal("expected optionalScopeCheck to be non-applicable for calendar/tasks-only account")
	}
}

func TestRunCheckSkipsBlockedAndExitsZeroWhenActivePass(t *testing.T) {
	previous := config.DefaultConfigDir()
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(config.ClientSecretPath(), []byte(`{"installed":{"client_id":"test-client","client_secret":"test-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgJSON := `{
  "features": {"apps_script": true},
  "accounts": {
    "cal@example.com": {"services": ["calendar", "tasks"]},
    "student@university.example": {"status": "blocked", "reason": "Error 400: admin_policy_enforced"},
    "retired@example.com": {"status": "disabled", "reason": "offboarded"}
  }
}`
	if err := os.WriteFile(config.ConfigPath(), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	writeScopeCredential(t, "alice@example.com", slices.Concat(auth.DefaultScopes, auth.AppsScriptScopes))
	writeScopeCredential(t, "cal@example.com", []string{
		"openid",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/calendar.events",
		"https://www.googleapis.com/auth/tasks",
	})

	var checkedTokens []string
	probedByEmail := make(map[string][]string)

	deps := checkRunnerDeps{
		checkConfig: func() (*auth.Manager, string, error) { return &auth.Manager{}, "123456", nil },
		resolvePort: func() (int, bool, error) { return 38917, false, nil },
		getClient: func(_ context.Context, _ *auth.Manager, email string) (*http.Client, error) {
			checkedTokens = append(checkedTokens, email)
			return http.DefaultClient, nil
		},
		buildAPIs: func(cfg config.Config, email string) []apiCheck {
			realChecks := buildAPIChecksForAccount(cfg, email)
			mocked := make([]apiCheck, 0, len(realChecks))
			for _, rc := range realChecks {
				name := rc.name
				mocked = append(mocked, apiCheck{
					name:    name,
					service: rc.service,
					apiID:   rc.apiID,
					checkFunc: func(context.Context, *http.Client) error {
						probedByEmail[email] = append(probedByEmail[email], name)
						return nil
					},
				})
			}
			return mocked
		},
	}

	var stdout, stderr bytes.Buffer
	code := runCheckWithDeps(nil, &stdout, &stderr, deps)
	if code != checkExitOK {
		t.Fatalf("runCheck text exit=%d, want 0; stdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}

	if slices.Contains(checkedTokens, "student@university.example") || slices.Contains(checkedTokens, "retired@example.com") {
		t.Fatalf("blocked/disabled accounts had tokens checked: %v", checkedTokens)
	}
	if !slices.Equal(probedByEmail["cal@example.com"], []string{"Google Calendar API", "Google Tasks API"}) {
		t.Fatalf("cal probes = %v, want Calendar + Tasks only", probedByEmail["cal@example.com"])
	}
	if !slices.Contains(probedByEmail["alice@example.com"], "Google Apps Script API") {
		t.Fatalf("alice should include Apps Script probe: %v", probedByEmail["alice@example.com"])
	}

	textOut := stdout.String()
	for _, want := range []string{
		"student@university.example — [blocked — Error 400: admin_policy_enforced] (skipped)",
		"retired@example.com — [disabled — offboarded] (skipped)",
		"All checks passed!",
	} {
		if !strings.Contains(textOut, want) {
			t.Fatalf("check output missing %q:\n%s", want, textOut)
		}
	}

	// JSON output mode
	stdout.Reset()
	stderr.Reset()
	code = runCheckWithDeps([]string{"--json"}, &stdout, &stderr, deps)
	if code != checkExitOK {
		t.Fatalf("runCheck --json exit=%d, want 0; stderr=%q", code, stderr.String())
	}
	var report checkReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal check --json: %v", err)
	}
	if !report.OK || report.Issues != 0 {
		t.Fatalf("report OK=%v Issues=%d", report.OK, report.Issues)
	}
	byEmail := make(map[string]checkAccountResult, len(report.Accounts))
	for _, acct := range report.Accounts {
		byEmail[acct.Email] = acct
	}
	if !byEmail["student@university.example"].Skipped || byEmail["student@university.example"].PolicyStatus != "blocked" {
		t.Fatalf("student report = %+v", byEmail["student@university.example"])
	}
	if !byEmail["retired@example.com"].Skipped || byEmail["retired@example.com"].PolicyStatus != "disabled" {
		t.Fatalf("retired report = %+v", byEmail["retired@example.com"])
	}
}

func apiCheckNames(checks []apiCheck) []string {
	names := make([]string, len(checks))
	for i, check := range checks {
		names[i] = check.name
	}
	return names
}

func writeScopeCredential(t *testing.T, email string, scopes []string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"token":         "access-token",
		"refresh_token": "refresh-token",
		"scopes":        scopes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail(email), body, 0o600); err != nil {
		t.Fatal(err)
	}
}
