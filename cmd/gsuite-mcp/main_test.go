package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/config"
	"github.com/aliwatters/gsuite-mcp/internal/gmail"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	gmailapi "google.golang.org/api/gmail/v1"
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
	registry := server.NewMCPServer("test", "test")
	registry.AddTool(mcp.NewTool("example"), func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if req.GetArguments()["account"] != "user@example.com" {
			t.Fatalf("account argument = %v", req.GetArguments()["account"])
		}
		return mcp.NewToolResultText(`{"ok":true}`), nil
	})
	var stdout, stderr bytes.Buffer
	code := executeCall(registry, "example", "user@example.com", map[string]any{"account": "user@example.com"}, &stdout, &stderr)
	if code != 0 || stdout.String() != "{\"ok\":true}\n" || stderr.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestExecuteCallReturnsToolError(t *testing.T) {
	registry := server.NewMCPServer("test", "test")
	registry.AddTool(mcp.NewTool("example"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultError("bad arguments"), nil
	})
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
	registry := server.NewMCPServer("test", "test")
	registry.AddTool(mcp.NewTool("gmail_export"), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return gmail.TestableGmailExport(ctx, req, fixtures.Deps)
	})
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
	registry := server.NewMCPServer("test", "test")
	registry.AddTool(mcp.NewTool("example"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultError("auth_expired: run 'gsuite-mcp auth user@example.com' to re-authenticate"), nil
	})
	var stdout, stderr bytes.Buffer
	code := executeCall(registry, "example", "user@example.com", nil, &stdout, &stderr)
	if code != callExitAuthRequired || stdout.Len() != 0 || !strings.Contains(stderr.String(), "gsuite-mcp auth user@example.com") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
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
	assertPrefixCount(t, names, "citation_", 0)

	body := []byte(`{"features":{"chat":true}}`)
	if err := os.WriteFile(config.ConfigPath(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	names = registeredToolNames(t, newRegisteredServer())
	assertPrefixCount(t, names, "chat_", 9)
	assertPrefixCount(t, names, "meet_", 0)
	assertPrefixCount(t, names, "driveactivity_", 0)

	body = []byte(`{"features":{"chat":true,"meet":true,"drive_activity":true}}`)
	if err := os.WriteFile(config.ConfigPath(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	names = registeredToolNames(t, newRegisteredServer())
	assertPrefixCount(t, names, "chat_", 9)
	assertPrefixCount(t, names, "meet_", 6)
	assertPrefixCount(t, names, "driveactivity_", 1)
	assertPrefixCount(t, names, "citation_", 0)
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
	logged := buf.String()
	if !strings.Contains(logged, "parsing config.json") || !strings.Contains(logged, "optional features stay disabled") {
		t.Fatalf("config load error was not logged: %q", logged)
	}
}

func TestRunAccountsReportsConfigLoadError(t *testing.T) {
	previous := config.DefaultConfigDir()
	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir(previous) })
	if err := os.MkdirAll(config.CredentialsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		config.ClientSecretPath():                         `{"installed":{"client_id":"test","redirect_uris":["http://localhost"]}}`,
		config.ConfigPath():                               `{`,
		config.CredentialPathForEmail("user@example.com"): `{}`,
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	out, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	oldArgs, oldStdout := os.Args, os.Stdout
	os.Args, os.Stdout = []string{serverName, "accounts"}, out
	defer func() { os.Args, os.Stdout = oldArgs, oldStdout }()
	runAccounts()

	printed, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(printed), "parsing config.json") {
		t.Fatalf("config load error was not reported: %q", printed)
	}
}

func registeredToolNames(t *testing.T, s *server.MCPServer) []string {
	t.Helper()
	initMsg := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)
	s.HandleMessage(context.Background(), initMsg)
	listMsg := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	data, err := json.Marshal(s.HandleMessage(context.Background(), listMsg))
	if err != nil {
		t.Fatalf("marshal tools/list: %v", err)
	}
	var result struct {
		Result struct {
			Tools []mcp.Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(result.Result.Tools) == 0 {
		t.Fatal("tools/list returned no tools")
	}
	names := make([]string, len(result.Result.Tools))
	for i, tool := range result.Result.Tools {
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
