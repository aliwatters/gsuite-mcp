# Claude Code Guidelines for gsuite-mcp

See **[docs/AGENTS.md](docs/AGENTS.md)** for full development guidelines, architecture, and patterns.

## Commands

| Command | Description |
|---------|-------------|
| `go build -o gsuite-mcp ./cmd/gsuite-mcp` | Build the binary |
| `go test ./...` | Run unit tests |
| `go test -tags=e2e ./e2e/...` | Run E2E tests (requires `.env`) |
| `go vet ./...` | Check for issues |
| `gofmt -w .` | Format code |

## Re-authenticating Accounts

When an account token expires or gets revoked:

```bash
./gsuite-mcp auth you@example.com
```

Replace `you@example.com` with the full email address of the account that needs re-auth. If the MCP server is running, follow the [browser authentication steps](docs/ADDING_WORKSPACE_ACCOUNT.md#4-authenticate-then-read-back-the-connected-email).

To check which accounts are authenticated:

```bash
./gsuite-mcp accounts
```

## Documentation

- [docs/AGENTS.md](docs/AGENTS.md) — Development guidelines and patterns
- [docs/ROADMAP.md](docs/ROADMAP.md) — Development phases and planning
- [README.md](README.md) — User documentation and tool reference
