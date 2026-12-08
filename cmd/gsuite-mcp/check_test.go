package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/googleapi"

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
	for _, name := range []string{"Google Chat API", "Google Meet API", "Google Drive Activity API", "Google Apps Script API"} {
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
	if !slices.Contains(meetOnly, "Google Meet API") || slices.Contains(meetOnly, "Google Chat API") || slices.Contains(meetOnly, "Google Drive Activity API") || slices.Contains(meetOnly, "Google Apps Script API") {
		t.Fatalf("meet-only checks = %v", meetOnly)
	}

	scriptOnly := apiCheckNames(buildAPIChecks(config.Config{Features: &config.Features{AppsScript: true}}))
	if !slices.Contains(scriptOnly, "Google Apps Script API") || slices.Contains(scriptOnly, "Google Chat API") {
		t.Fatalf("apps-script checks = %v", scriptOnly)
	}
	if len(scriptOnly) != len(base)+1 {
		t.Fatalf("apps script checks = %d, want %d", len(scriptOnly), len(base)+1)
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
