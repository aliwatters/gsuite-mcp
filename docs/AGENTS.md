# AI Agent Guidelines for gsuite-mcp

This document provides AI agents with project-specific context and guidelines for contributing to gsuite-mcp.

## Quick Reference

| Item | Value |
|------|-------|
| **Language** | Go 1.27.3+ |
| **Framework** | [Go MCP SDK](https://github.com/modelcontextprotocol/go-sdk) v1.9.1 (protocol `2026-07-28`) |
| **Config** | `~/.config/gsuite-mcp/` |
| **Build** | `go build -o gsuite-mcp ./cmd/gsuite-mcp` |
| **Test** | `go test ./...` |

## Project Overview

**gsuite-mcp** is a Go-based MCP (Model Context Protocol) server providing complete Google Workspace operations with true multi-account support.

### Key Differentiators
- Per-operation account selection via `account` parameter
- JSON Schema draft 2020-12 (not draft-07 which causes Claude errors)
- Single Go binary (no Python, Node, or runtime dependencies)
- Full inbox management: archive, trash, labels, batch operations

### Services Supported
- Gmail (45 tools)
- Google Calendar (12 tools)
- Google Drive (23 tools) — includes shared drive support, comments, revisions
- Google Docs (29 tools)
- Google Tasks (10 tools)
- Google Sheets (16 tools)
- Google Slides (5 tools) — read presentations, get slides, thumbnails, create, batch update
- Google Forms (5 tools) — get form structure, create forms, batch update, list/get responses
- Google Contacts (12 tools)
- Google Search Console (5 tools) — sites, sitemaps, search analytics, URL inspection
- Google Meet (6 tools) — conference records, participants, transcripts, transcript entries
- Google Drive Activity (1 tool) — audit trail queries for Drive files/folders
- Google Chat (9 tools) — spaces, messages, reactions, members
- Google Apps Script (3 tools, opt-in) — provision a recipe, read a project, list executions. Registered only when `features.apps_script` is true. `account` is required and is never defaulted
- Google Analytics 4 (3 tools, opt-in, read-only) — list properties, run realtime reports, run standard reports. Registered only when `features.analytics` is true (`false` by default) and uses `https://www.googleapis.com/auth/analytics.readonly`

## Architecture

### Directory Structure
```
gsuite-mcp/
├── main.go                 # Entry point, CLI, tool registration
├── AGENTS.md               # Agent entry point (pointers only)
├── internal/
│   ├── auth/               # OAuth2 authentication
│   ├── common/             # Shared helpers, constants, types
│   ├── config/             # Configuration and account management
│   ├── calendar/           # Google Calendar tools
│   ├── contacts/           # Google Contacts tools
│   ├── docs/               # Google Docs tools
│   ├── drive/              # Google Drive tools
│   ├── gmail/              # Gmail tools
│   ├── sheets/             # Google Sheets tools
│   ├── slides/             # Google Slides tools
│   ├── forms/              # Google Forms tools
│   ├── appsscript/         # Apps Script provisioning tools (opt-in)
│   ├── analytics/          # Google Analytics 4 read-only tools (opt-in)
│   ├── searchconsole/      # Google Search Console tools
│   ├── meet/               # Google Meet tools
│   ├── driveactivity/      # Google Drive Activity tools
│   ├── chat/               # Google Chat tools
│   └── tasks/              # Google Tasks tools
├── docs/
│   ├── AGENTS.md           # This file
│   └── ROADMAP.md          # Development phases
└── README.md               # User documentation
```

### Configuration Files
```
~/.config/gsuite-mcp/
├── client_secret.json      # Google OAuth app credentials
├── config.json             # Settings: oauth_port, drive_access (optional — created by init)
└── credentials/
    └── {email}.json        # Per-account OAuth tokens
```

### Drive Access Filtering

The `drive_access` config restricts which shared drives are accessible:

```json
{
  "drive_access": {
    "allowed": ["Marketing"]
  }
}
```

- **Allowlist** (`allowed`): Only these shared drives + My Drive are accessible
- **Blocklist** (`blocked`): Everything except these shared drives
- Cannot set both — validation error at startup
- Applies to Drive, Docs, and Sheets tools (all file-backed services)
- Drive names are case-insensitive; drive IDs also accepted
- Fails open on API errors (does not block if check cannot be performed)

## Key Rules

- Every tool must include the `account` parameter
- Use JSON Schema draft 2020-12 (not draft-07)
- Return errors via `common.NewToolResultError()`, not Go errors
- Update README.md when adding new tools
- Read relevant source files before making changes
- Check [ROADMAP.md](ROADMAP.md) for current priorities

## Zero PII in Public Repository (Mandatory)

`gsuite-mcp` is a public repository. Real personal, work, client, or operator data must **never** appear in tracked source files, tests, documentation, commit messages, pull request titles/bodies, or GitHub issues.

- **Email addresses**: Always use RFC 2606 / RFC 6761 reserved placeholders such as `user@example.com`, `alice@example.org`, `support@example.net`, `admin@workspace.example`, `student@university.example`, or `person@elsewhere.test`. Never commit real mailbox addresses or personal/work/client domains — even inside denylists or negative test cases (construct synthetic violating inputs dynamically in test code).
- **Google OAuth & GCP identifiers**: Use structural placeholders such as `<client-id>.apps.googleusercontent.com`, `1234567890-exampleclientid.apps.googleusercontent.com`, or `<project-number>`. Never commit real GCP project numbers, OAuth client IDs, or secrets.
- **Local paths & infrastructure**: Use generic paths (`/usr/local/bin/gsuite-mcp`, `/path/to/gsuite-mcp`, `~/.config/gsuite-mcp/`, or `/Users/example/` / `/home/example/`). Never commit developer-specific `/Users/<username>/` or `/home/<username>/` paths, internal hostnames, or private repository names.
- **Automated enforcement**: `internal/hygiene` runs as part of `go test ./...` (`TestTrackedFilesZeroPII`) and GitHub Actions CI (`TestMetadataZeroPII` on PR titles, PR bodies, and commit messages).

## Key Patterns

### 1. Account Resolution

All tools accept an optional `account` parameter. Resolution order:

1. If `account` provided: match by label first, then by email
2. If omitted: use `default_account` from config
3. If no default and single account: use that account
4. Otherwise: return error

```go
func handleTool(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
    accountParam := common.ParseStringArg(common.Args(request), "account", "")
    account, err := appConfig.ResolveAccount(accountParam)
    if err != nil {
        return common.NewToolResultError(err.Error()), nil
    }
    // Use account...
}
```

**Reference**: `internal/config/config.go:108-135`

### 2. Tool Registration

Tools use the builders in `internal/common`. `NewTool` emits an explicit JSON Schema object and checks it with the SDK's JSON Schema resolver at registration. `AddTool` does not validate call arguments; handlers keep the existing checks, including strict enum parsing. `common.Guard` rejects arguments that are not a JSON object before the handler runs.

```go
s.AddTool(common.NewTool("gmail_tool_name",
    common.WithDescription("Tool description"),
    common.WithString("required_param", common.Required(), common.Description("...")),
    common.WithString("optional_param", common.Description("...")),
    common.WithArray("array_param", common.Description("...")),
), common.Guard(handlerFunction))
```

**Every tool MUST include the account parameter:**
```go
common.WithString("account", common.Description("Account label or email (uses default if omitted)"))
```

Apps Script tools are the exception. `account` is required, and omitting it is an error. They do not use the default account. Register them only when `features.apps_script` is enabled. Their scopes live in `AppsScriptScopes` and are appended by `OptionalScopes`, not `DefaultScopes`.

**Reference**: `main.go:179-232`

### 3. Authentication

Get an authenticated HTTP client:

```go
import (
    "google.golang.org/api/gmail/v1"
    "google.golang.org/api/option"
)

client, err := authManager.GetClient(ctx, account)
if err != nil {
    return common.NewToolResultError(fmt.Sprintf("Authentication error: %v", err)), nil
}

srv, err := gmail.NewService(ctx, option.WithHTTPClient(client))
if err != nil {
    return common.NewToolResultError(fmt.Sprintf("Failed to create Gmail service: %v", err)), nil
}
```

**Reference**: `internal/auth/auth.go:78-110`

#### HTTP Auth Endpoint

When running as an MCP server, gsuite-mcp starts a persistent HTTP auth server on the OAuth port. If a tool encounters missing credentials, the error message includes a clickable URL (e.g., `http://localhost:38917/auth?account=user@example.com`). Agents should surface this URL to the user rather than suggesting CLI commands.

### 4. Error Handling

Return user-friendly errors via MCP:

```go
// For expected errors (bad input, not found, etc.)
return common.NewToolResultError("Clear error message"), nil

// For successful results
return common.NewToolResultText("Success message or JSON"), nil

// Only return Go errors for unexpected failures
return nil, fmt.Errorf("unexpected error: %w", err)
```

**Good error message:**
```go
return common.NewToolResultError("Account 'work' not found - check config.json or use 'gsuite-mcp accounts' to list available accounts"), nil
```

**Bad error message:**
```go
return common.NewToolResultError("not found"), nil  // Don't do this
```

## Testing

### Building and Running

```bash
# Build
go build -o gsuite-mcp ./cmd/gsuite-mcp

# Run MCP server (for integration)
./gsuite-mcp

# CLI commands for setup
./gsuite-mcp init           # Create default config
./gsuite-mcp auth you@example.com   # Authenticate an account
./gsuite-mcp accounts       # List configured accounts
./gsuite-mcp check          # Verify config, tokens, and API access
```

### Unit Tests

```bash
go test ./...
go test -v ./internal/config/
```

### Integration Testing

Since this is an MCP server, test tools by:
1. Adding to MCP config and using with Claude/Cursor/etc.
2. Using an MCP client library for programmatic testing

### MCP Configuration for Testing

```json
{
  "mcpServers": {
    "gsuite-mcp": {
      "command": "/path/to/gsuite-mcp"
    }
  }
}
```

## Common Tasks

### Adding a New Tool

1. Add tool registration in the appropriate `register*Tools()` function in `main.go`
2. Create handler function following the pattern:
   ```go
   func handleNewTool(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
       account, err := resolveAccountFromRequest(request)
       if err != nil {
           return common.NewToolResultError(err.Error()), nil
       }

       client, err := authManager.GetClient(ctx, account)
       if err != nil {
           return common.NewToolResultError(fmt.Sprintf("Authentication error: %v", err)), nil
       }

       // Create API service and make call
       srv, err := gmail.NewService(ctx, option.WithHTTPClient(client))
       // ...
   }
   ```
3. Update README.md tools table
4. Update ROADMAP.md if applicable

### Adding Configuration Options

1. Add field to `Config` struct in `internal/config/config.go`
2. Update `Validate()` if the field has constraints
3. Update `CreateDefault()` with sensible default
4. Document in README.md

## Code Style

- Follow standard Go conventions (`gofmt`, `go vet`)
- Use descriptive variable names
- Keep functions focused and small
- Document exported functions and types
- Prefer returning errors over panicking
- Use `fmt.Errorf` with `%w` for error wrapping

## Commit Messages

Use conventional commits with scope:

```
feat(gmail): add gmail_vacation_set tool
fix(auth): handle token refresh edge case
docs: update installation guide
refactor(config): simplify account resolution
test(config): add tests for multi-account
chore: update dependencies
```

## Common Mistakes to Avoid

1. **Don't commit credentials** - Never include real tokens, emails, or client secrets
2. **Don't break multi-account** - All tools must support the account parameter
3. **Don't use draft-07 schema** - This project uses JSON Schema draft 2020-12
4. **Don't add unnecessary dependencies** - Keep the binary lean
5. **Don't forget to update docs** - README.md tools table must stay current

## Quick Commands

```bash
# Development cycle
go build -o gsuite-mcp ./cmd/gsuite-mcp && ./gsuite-mcp accounts

# Run tests
go test ./...

# Check for issues
go vet ./...

# Format code
gofmt -w .

# Full build check
go build ./... && go test ./... && go vet ./...
```

## References

- [Gmail API](https://developers.google.com/gmail/api/reference/rest)
- [Calendar API](https://developers.google.com/calendar/api/v3/reference)
- [Docs API](https://developers.google.com/docs/api/reference/rest)
- [Tasks API](https://developers.google.com/tasks/reference/rest)
- [Sheets API](https://developers.google.com/sheets/api/reference/rest)
- [People API](https://developers.google.com/people/api/rest)
- [Search Console API](https://developers.google.com/webmaster-tools/v1/api_reference_index)
- [Apps Script API](https://developers.google.com/apps-script/api/reference/rest)
- [Google Analytics Data API v1beta](https://developers.google.com/analytics/devguides/reporting/data/v1)
- [Google Analytics Admin API v1beta](https://developers.google.com/analytics/devguides/config/admin/v1)
- [Meet REST API](https://developers.google.com/meet/api/reference/rest)
- [Go MCP SDK](https://github.com/modelcontextprotocol/go-sdk)
- [MCP Specification](https://modelcontextprotocol.io/)
- [ROADMAP.md](ROADMAP.md) — Development phases
