package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gmailapi "google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/aliwatters/gsuite-mcp/internal/config"
	"github.com/aliwatters/gsuite-mcp/internal/gmail"
)

func TestParseAuthTarget(t *testing.T) {
	email, err := parseAuthTarget(nil)
	if err != nil || email != "" {
		t.Fatalf("no args = %q, %v", email, err)
	}

	email, err = parseAuthTarget([]string{"New.User@Workspace.example"})
	if err != nil || email != "New.User@Workspace.example" {
		t.Fatalf("email = %q, %v", email, err)
	}

	if _, err := parseAuthTarget([]string{"not an email"}); err == nil {
		t.Fatal("expected invalid email to be rejected")
	}
	if _, err := parseAuthTarget([]string{"--json"}); err == nil {
		t.Fatal("expected a flag to be rejected")
	}
	if _, err := parseAuthTarget([]string{"a@example.com", "b@example.com"}); err == nil {
		t.Fatal("expected extra arguments to be rejected")
	}
}

func TestExecuteCallWritesOnlyJSONToStdout(t *testing.T) {
	registry := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	registry.AddTool(common.NewTool("example"), common.Guard(func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if account := common.Args(req)["account"]; account != "user@example.com" {
			t.Errorf("account argument = %v", account)
		}
		return common.NewToolResultText(`{"ok":true}`), nil
	}))
	var stdout, stderr bytes.Buffer
	code := executeCall(registry, "example", "user@example.com", map[string]any{"account": "user@example.com"}, &stdout, &stderr)
	if code != 0 || stdout.String() != "{\"ok\":true}\n" || stderr.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestExecuteCallReturnsToolError(t *testing.T) {
	registry := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	registry.AddTool(common.NewTool("example"), common.Guard(func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return common.NewToolResultError("bad arguments"), nil
	}))
	var stdout, stderr bytes.Buffer
	code := executeCall(registry, "example", "user@example.com", nil, &stdout, &stderr)
	if code != callExitError || stdout.Len() != 0 || !strings.Contains(stderr.String(), "example account=user@example.com: bad arguments") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestExecuteCallIncompleteGmailExportExitsNonZero(t *testing.T) {
	fixtures := gmail.NewGmailTestFixtures()
	// A message without a raw payload makes the export incomplete.
	fixtures.MockService.Messages["m1"] = &gmailapi.Message{Id: "m1", ThreadId: "t1", InternalDate: 1709251200000}
	registry := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	registry.AddTool(common.NewTool("gmail_export"), common.Guard(func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return gmail.TestableGmailExport(ctx, req, fixtures.Deps)
	}))
	outDir := filepath.Join(t.TempDir(), "export")
	var stdout, stderr bytes.Buffer
	code := executeCall(registry, "gmail_export", "user@example.com", map[string]any{"query": "q", "output_dir": outDir, "expand_threads": false}, &stdout, &stderr)
	if code != callExitError || stdout.Len() != 0 || !strings.Contains(stderr.String(), `"complete":false`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Join(outDir, "MANIFEST.json")); !os.IsNotExist(err) {
		t.Fatalf("MANIFEST.json must not be published for an incomplete export: %v", err)
	}
}

func TestExecuteCallClassifiesAuthenticationRequired(t *testing.T) {
	registry := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	registry.AddTool(common.NewTool("example"), common.Guard(func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return common.NewToolResultError("auth_expired: run 'gsuite-mcp auth user@example.com' to re-authenticate"), nil
	}))
	var stdout, stderr bytes.Buffer
	code := executeCall(registry, "example", "user@example.com", nil, &stdout, &stderr)
	if code != callExitAuthRequired || stdout.Len() != 0 || !strings.Contains(stderr.String(), "gsuite-mcp auth user@example.com") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestExecuteCallLargeGmailAttachment(t *testing.T) {
	fixtures := gmail.NewGmailTestFixtures()
	const attachmentSize = 15 << 20
	payload := strings.Repeat("ABCD", attachmentSize/3)
	fixtures.MockService.AddAttachmentBody("attachment", &gmailapi.MessagePartBody{Data: payload, Size: attachmentSize})

	registry := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	registry.AddTool(common.NewTool("gmail_get_attachment"), common.Guard(func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return gmail.TestableGmailGetAttachment(ctx, req, fixtures.Deps)
	}))
	args := map[string]any{"message_id": "message", "attachment_id": "attachment"}
	var stdout, stderr bytes.Buffer
	code := executeCall(registry, "gmail_get_attachment", "test@example.com", args, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("15 MiB attachment returned exit %d, stderr = %q", code, stderr.String())
	}
	var result struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if result.Data != payload {
		t.Fatalf("attachment data differs from the original, length = %d, want %d", len(result.Data), len(payload))
	}
}

func TestRunCallArgumentErrorsAndArgsFile(t *testing.T) {
	t.Run("invalid JSON", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := runCall([]string{"example", "--account", "user@example.com", "--args", "{"}, &stdout, &stderr)
		if code != callExitError || stdout.Len() != 0 || !strings.Contains(stderr.String(), "invalid JSON arguments") {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
		}
	})
	t.Run("args file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "args.json")
		if err := os.WriteFile(path, []byte(`{"folder_id":"root"}`), 0600); err != nil {
			t.Fatal(err)
		}
		// File decoding succeeds before app initialization; use a missing tool to stop before credentials are needed.
		var stdout, stderr bytes.Buffer
		code := runCall([]string{"missing", "--account", "user@example.com", "--args-file", path}, &stdout, &stderr)
		if code != callExitError || !strings.Contains(stderr.String(), "unknown tool") {
			t.Fatalf("code=%d stderr=%q", code, stderr.String())
		}
	})
}

func TestRunCallDriveDownloadOutputPathArgsParse(t *testing.T) {
	previous := config.DefaultConfigDir()
	configDir := t.TempDir()
	config.SetConfigDir(configDir)
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.WriteFile(filepath.Join(configDir, "client_secret.json"), []byte(`{"installed":{"client_id":"test-client","client_secret":"test-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "episode.mp3")
	raw, err := json.Marshal(map[string]string{"file_id": "file-id", "output_path": out})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runCall([]string{"drive_download", "--account", "user@example.com", "--args", string(raw)}, &stdout, &stderr)
	if code != callExitAuthRequired || stdout.Len() != 0 || !strings.Contains(stderr.String(), "gsuite-mcp auth user@example.com") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stderr.String(), "invalid JSON") || strings.Contains(stderr.String(), "flag provided but not defined") {
		t.Fatalf("output_path args were not accepted: %s", stderr.String())
	}
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output_path was created before authentication: %v", err)
	}
}

func TestRunCallMissingCredentialsDoesNotStartAuthServer(t *testing.T) {
	previous := config.DefaultConfigDir()
	configDir := t.TempDir()
	config.SetConfigDir(configDir)
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.WriteFile(filepath.Join(configDir, "client_secret.json"), []byte(`{"installed":{"client_id":"test-client","client_secret":"test-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runCall([]string{"drive_get", "--account", "user@example.com", "--args", `{"file_id":"file-id"}`}, &stdout, &stderr)
	if code != callExitAuthRequired || stdout.Len() != 0 || !strings.Contains(stderr.String(), "gsuite-mcp auth user@example.com") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Join(configDir, "oauth-port.pid")); !os.IsNotExist(err) {
		t.Fatalf("auth server pidfile exists or stat failed: %v", err)
	}
}

func TestNewRegisteredServerOptionalFeatures(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })

	names := registeredToolNames(t, newRegisteredServer())
	assertPrefixCount(t, names, "chat_", 0)
	assertPrefixCount(t, names, "meet_", 0)
	assertPrefixCount(t, names, "driveactivity_", 0)
	assertPrefixCount(t, names, "appsscript_", 0)
	assertPrefixCount(t, names, "analytics_", 0)
	assertPrefixCount(t, names, "citation_", 0)
	assertPrefixCount(t, names, "searchconsole_", 5)

	body := []byte(`{"features":{"chat":true}}`)
	if err := os.WriteFile(config.ConfigPath(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	names = registeredToolNames(t, newRegisteredServer())
	assertPrefixCount(t, names, "chat_", 9)
	assertPrefixCount(t, names, "meet_", 0)
	assertPrefixCount(t, names, "driveactivity_", 0)
	assertPrefixCount(t, names, "appsscript_", 0)
	assertPrefixCount(t, names, "analytics_", 0)
	assertPrefixCount(t, names, "searchconsole_", 5)

	body = []byte(`{"features":{"chat":true,"meet":true,"drive_activity":true}}`)
	if err := os.WriteFile(config.ConfigPath(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	names = registeredToolNames(t, newRegisteredServer())
	assertPrefixCount(t, names, "chat_", 9)
	assertPrefixCount(t, names, "meet_", 6)
	assertPrefixCount(t, names, "driveactivity_", 1)
	assertPrefixCount(t, names, "appsscript_", 0)
	assertPrefixCount(t, names, "analytics_", 0)
	assertPrefixCount(t, names, "citation_", 0)
	assertPrefixCount(t, names, "searchconsole_", 5)

	body = []byte(`{"features":{"apps_script":true}}`)
	if err := os.WriteFile(config.ConfigPath(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	names = registeredToolNames(t, newRegisteredServer())
	assertPrefixCount(t, names, "appsscript_", 3)
	assertPrefixCount(t, names, "analytics_", 0)
	assertPrefixCount(t, names, "chat_", 0)
	assertPrefixCount(t, names, "meet_", 0)
	assertPrefixCount(t, names, "driveactivity_", 0)
	assertPrefixCount(t, names, "searchconsole_", 5)

	body = []byte(`{"features":{"analytics":true}}`)
	if err := os.WriteFile(config.ConfigPath(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	analyticsServer := newRegisteredServer()
	tools, err := common.ListServerTools(t.Context(), analyticsServer)
	if err != nil {
		t.Fatalf("list analytics tools: %v", err)
	}
	names = registeredToolNames(t, analyticsServer)
	assertPrefixCount(t, names, "analytics_", 3)
	assertPrefixCount(t, names, "appsscript_", 0)
	assertPrefixCount(t, names, "chat_", 0)
	assertPrefixCount(t, names, "meet_", 0)
	assertPrefixCount(t, names, "driveactivity_", 0)
	assertPrefixCount(t, names, "searchconsole_", 5)
	for _, tool := range tools {
		if strings.HasPrefix(tool.Name, "analytics_") && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
			t.Errorf("tool %q missing ReadOnlyHint=true annotation: %#v", tool.Name, tool.Annotations)
		}
	}
}

func TestNewRegisteredServerLogsConfigLoadError(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.WriteFile(config.ConfigPath(), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	names := registeredToolNames(t, newRegisteredServer())
	assertPrefixCount(t, names, "chat_", 0)
	assertPrefixCount(t, names, "meet_", 0)
	assertPrefixCount(t, names, "driveactivity_", 0)
	assertPrefixCount(t, names, "appsscript_", 0)
	assertPrefixCount(t, names, "analytics_", 0)
	assertPrefixCount(t, names, "searchconsole_", 5)
	logged := buf.String()
	if !strings.Contains(logged, "parsing config.json") || !strings.Contains(logged, "optional features stay disabled") {
		t.Fatalf("config load error was not logged: %q", logged)
	}
}

func registeredToolNames(t *testing.T, s *mcp.Server) []string {
	t.Helper()
	tools, err := common.ListServerTools(t.Context(), s)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(tools) == 0 {
		t.Fatal("tools/list returned no tools")
	}
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	return names
}

func assertPrefixCount(t *testing.T, names []string, prefix string, want int) {
	t.Helper()
	got := 0
	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			got++
		}
	}
	if got != want {
		t.Errorf("tools with prefix %q = %d, want %d", prefix, got, want)
	}
}

func TestParseAuthArgsAndResolveAuthPlan(t *testing.T) {
	previous := config.DefaultConfigDir()
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir(previous) })

	opts, err := parseAuthArgs([]string{"student@university.example", "--services", "calendar,tasks"})
	if err != nil {
		t.Fatalf("parseAuthArgs(post flags): %v", err)
	}
	if opts.email != "student@university.example" || !opts.servicesSet || !slices.Equal(opts.services, []string{"calendar", "tasks"}) {
		t.Fatalf("unexpected opts: %+v", opts)
	}

	optsPre, err := parseAuthArgs([]string{"--exclude-services=gmail,chat", "--unblock", "team@workspace.example"})
	if err != nil {
		t.Fatalf("parseAuthArgs(pre flags): %v", err)
	}
	if optsPre.email != "team@workspace.example" || !optsPre.excludeSet || !optsPre.unblock || !slices.Equal(optsPre.excludeServices, []string{"gmail", "chat"}) {
		t.Fatalf("unexpected optsPre: %+v", optsPre)
	}

	for _, badArgs := range [][]string{
		{"--services", "calendar", "--exclude-services", "gmail", "alice@example.com"},
		{"--services", "calendar"},
		{"--unblock"},
		{"alice@example.com", "--services", ""},
		{"alice@example.com", "--services", "identity"},
		{"alice@example.com", "--bogus"},
	} {
		if _, err := parseAuthArgs(badArgs); err == nil {
			t.Errorf("parseAuthArgs(%v) expected error, got nil", badArgs)
		}
	}

	cfg := config.Config{
		Features: &config.Features{AppsScript: true},
		Accounts: map[string]config.AccountProfile{
			"student@university.example": {
				Status: config.AccountStatusBlocked,
				Reason: "Error 400: admin_policy_enforced",
			},
		},
	}

	// Blocked without --unblock fails before OAuth.
	if _, err := resolveAuthPlan(opts, cfg); err == nil || !strings.Contains(err.Error(), "blocked") || !strings.Contains(err.Error(), "--unblock") {
		t.Fatalf("expected blocked gate error, got %v", err)
	}

	// Blocked WITH --unblock succeeds and resolves narrowed scopes only.
	opts.unblock = true
	scopes, err := resolveAuthPlan(opts, cfg)
	if err != nil {
		t.Fatalf("resolveAuthPlan(unblock): %v", err)
	}
	if !slices.Contains(scopes, "https://www.googleapis.com/auth/calendar") || !slices.Contains(scopes, "https://www.googleapis.com/auth/tasks") {
		t.Fatalf("missing requested scopes: %v", scopes)
	}
	if slices.Contains(scopes, "https://www.googleapis.com/auth/script.projects") || slices.Contains(scopes, "https://www.googleapis.com/auth/webmasters") {
		t.Fatalf("disallowed scopes leaked into scoped consent: %v", scopes)
	}

	// Post-consent persistence updates config.json mode 0600 cleanly.
	if err := os.WriteFile(config.ConfigPath(), []byte(`{"oauth_port":39001,"accounts":{"student@university.example":{"status":"blocked","reason":"policy"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := applyAuthConfigUpdate("student@university.example", opts); err != nil {
		t.Fatalf("applyAuthConfigUpdate: %v", err)
	}
	info, err := os.Stat(config.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config.json mode = %04o, want 0600", info.Mode().Perm())
	}
	loaded, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.IsAccountActive("student@university.example") {
		t.Fatal("expected account unblocked after applyAuthConfigUpdate")
	}
	if got := loaded.EnabledServicesForAccount("student@university.example"); !slices.Equal(got, []string{"calendar", "tasks"}) {
		t.Fatalf("EnabledServicesForAccount = %v, want [calendar tasks]", got)
	}
}

func TestRunAccountsBlockUnblockAndListJSON(t *testing.T) {
	previous := config.DefaultConfigDir()
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir(previous) })

	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"alice@example.com", "cal@example.com"} {
		if err := os.WriteFile(config.CredentialPathForEmail(email), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfgJSON := `{
  "accounts": {
    "cal@example.com": {"services": ["calendar", "tasks"]},
    "retired@example.com": {"status": "disabled", "reason": "offboarded"}
  }
}`
	if err := os.WriteFile(config.ConfigPath(), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	// Block student@university.example (even without a token file on disk).
	var stdout, stderr bytes.Buffer
	code := runAccountsWithIO([]string{"block", "student@university.example", "--reason", "Error 400: admin_policy_enforced"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "Marked student@university.example as blocked") {
		t.Fatalf("block exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	var probed []string
	checkToken := func(_ context.Context, _ *auth.Manager, email string) error {
		probed = append(probed, email)
		return nil
	}
	fakeMgr := func() (*auth.Manager, error) { return &auth.Manager{}, nil }

	stdout.Reset()
	stderr.Reset()
	code = runAccountsWithDeps([]string{"--json"}, &stdout, &stderr, fakeMgr, checkToken)
	if code != 0 {
		t.Fatalf("accounts --json exit=%d stderr=%q", code, stderr.String())
	}

	// Blocked and disabled accounts must NOT have been refreshed/probed.
	if slices.Contains(probed, "student@university.example") || slices.Contains(probed, "retired@example.com") {
		t.Fatalf("probed blocked/disabled accounts: %v", probed)
	}
	if !slices.Equal(probed, []string{"alice@example.com", "cal@example.com"}) {
		t.Fatalf("probed = %v, want [alice@example.com cal@example.com]", probed)
	}

	var infos []accountInfo
	if err := json.Unmarshal(stdout.Bytes(), &infos); err != nil {
		t.Fatalf("unmarshal accounts --json: %v\nbody=%s", err, stdout.String())
	}
	byEmail := make(map[string]accountInfo, len(infos))
	for _, inf := range infos {
		byEmail[inf.Email] = inf
	}

	if byEmail["student@university.example"].Status != "blocked" || byEmail["student@university.example"].Reason != "Error 400: admin_policy_enforced" {
		t.Fatalf("student info = %+v", byEmail["student@university.example"])
	}
	if byEmail["retired@example.com"].Status != "disabled" || byEmail["retired@example.com"].Reason != "offboarded" {
		t.Fatalf("retired info = %+v", byEmail["retired@example.com"])
	}
	if byEmail["cal@example.com"].Status != "valid" || !slices.Equal(byEmail["cal@example.com"].Services, []string{"calendar", "tasks"}) {
		t.Fatalf("cal info = %+v", byEmail["cal@example.com"])
	}
	if byEmail["alice@example.com"].Status != "valid" || len(byEmail["alice@example.com"].Services) == 0 {
		t.Fatalf("alice info = %+v", byEmail["alice@example.com"])
	}

	// Text output shows status, reason, and service restriction.
	stdout.Reset()
	stderr.Reset()
	code = runAccountsWithDeps(nil, &stdout, &stderr, fakeMgr, checkToken)
	if code != 0 {
		t.Fatalf("accounts text exit=%d stderr=%q", code, stderr.String())
	}
	outText := stdout.String()
	for _, want := range []string{
		"student@university.example  [blocked — Error 400: admin_policy_enforced]",
		"retired@example.com  [disabled — offboarded]",
		"cal@example.com  [valid | services: calendar, tasks]",
		"alice@example.com  [valid]",
	} {
		if !strings.Contains(outText, want) {
			t.Fatalf("text output missing %q:\n%s", want, outText)
		}
	}

	// Unblock resets status cleanly.
	stdout.Reset()
	stderr.Reset()
	code = runAccountsWithIO([]string{"unblock", "student@university.example"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "Unblocked student@university.example") {
		t.Fatalf("unblock exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunCallBlockedAndDisallowedAccountExitsError(t *testing.T) {
	previous := config.DefaultConfigDir()
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir(previous) })

	if err := os.WriteFile(config.ClientSecretPath(), []byte(`{"installed":{"client_id":"test-client","client_secret":"test-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgJSON := `{
  "accounts": {
    "student@university.example": {"status": "blocked", "reason": "admin_policy_enforced"},
    "cal@example.com": {"services": ["calendar", "tasks"]}
  }
}`
	if err := os.WriteFile(config.ConfigPath(), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := runCall([]string{"gmail_search", "--account", "student@university.example", "--args", `{"query":"test"}`}, &stdout, &stderr)
	if code != callExitError || !strings.Contains(stderr.String(), "blocked") {
		t.Fatalf("call blocked exit=%d stderr=%q", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = runCall([]string{"gmail_search", "--account", "cal@example.com", "--args", `{"query":"test"}`}, &stdout, &stderr)
	if code != callExitError || !strings.Contains(stderr.String(), "service_not_enabled_for_account") {
		t.Fatalf("call disallowed exit=%d stderr=%q", code, stderr.String())
	}
}
