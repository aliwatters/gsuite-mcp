# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
This project uses a patch-first versioning policy — see [RELEASING.md](RELEASING.md) for the full policy.

## [Unreleased]

### Changed

- The MCP server uses `github.com/modelcontextprotocol/go-sdk` v1.9.1 (protocol `2026-07-28`) instead of `mark3labs/mcp-go`. Tool names, arguments, and handler checks are unchanged (#200)
- Google Chat, Meet, and Drive Activity tools and their OAuth scopes are opt-in via `config.json` `features` (`chat`, `meet`, `drive_activity`). Enable the matching Google API and run `gsuite-mcp auth <email>` after turning a flag on. Existing tokens are unchanged until then (#221)

### Fixed

- `SECURITY.md` lists the default OAuth scopes, notes that Chat, Meet, and Drive Activity scopes are requested only when those features are enabled, covers the full default untrusted-content surface, and names `gmail_send`, `gmail_draft`, `gmail_send_draft`, `drive_download`, and `gmail_download_attachment` (#221)

### Added

- Opt-in Apps Script tools (`appsscript_provision_recipe`, `appsscript_get_project`, `appsscript_list_executions`) when `features.apps_script` is true. The `script.projects` and `script.processes` scopes are requested only then. Provisioning creates a private standalone project and reads the source and manifest back. Replacing differing files in an existing project requires `confirm_update_active`. It does not call `scripts.run` or install triggers (#288)
- `drive_sync_dir` syncs a local directory and a Drive folder in an explicit direction (`up` or `down`), with dry-run, include/exclude globs, MD5 skip, server-side move/rename, bounded concurrency, and opt-in extraneous removal. Up trashes Drive files and never permanently deletes them; Workspace files and symlinks are skipped with a warning (#207)
- Search Console tools (`searchconsole_list_sites`, `searchconsole_list_sitemaps`, `searchconsole_submit_sitemap`, `searchconsole_query_analytics`, `searchconsole_inspect_url`) and the `webmasters` OAuth scope. Sitemap submit needs the full scope, not `webmasters.readonly`. Existing accounts need one `gsuite-mcp auth <email>` re-run to grant it; other services keep working until then, and startup logs the missing scope (#248)
- `drive_download` accepts an optional absolute `output_path` and streams the body (including Google Workspace exports) with no 10MB cap. The result omits `content` and includes `size` plus `md5_checksum` of the bytes written (`md5Checksum` remains a deprecated alias). Drive's checksum is compared when present and skipped when Drive has none (#241)
- `gsuite-mcp call` invokes registered tools non-interactively, prints JSON results to stdout, and uses exit code 2 when authentication is required (#236)
- `drive_list` and `drive_search` return `truncated` alongside `next_page_token` so callers can detect additional pages (#236)

## [0.6.1] - 2026-10-10

### Fixed

- The reported server version now matches the release; v0.6.0 binaries still reported `0.5.0` because the version constant was not bumped (#232)

## [0.6.0] - 2026-10-10

### Added

- `drive_upload` accepts an optional `file_path` (absolute local regular file) streamed with Drive's resumable upload; exactly one of `content` or `file_path` is required. Results include `id`, `name`, `size` and `md5Checksum` (#232)
- `drive_update_file` replaces a file's body and/or renames it without deleting anything (#232)
- `drive_list` and `drive_search` accept an exact `name` filter (and `drive_search` a `parent_id`), and results include `size` and `md5Checksum` (#232)

### Changed

- Drive upload/update errors are logged with the file name; 403 and 429 responses return Google's error reason and are never retried (#232)

## [0.5.0] - 2026-09-27

### Added

- `gmail_download_attachment` results now report whether an attachment ID was rematched (`attachment_id_rematched`) and how metadata was identified (`metadata_source`) (#210)

### Changed

- **Breaking:** Gmail read tools (`gmail_get`, `gmail_get_message`, `gmail_get_messages`, `gmail_get_thread`, `gmail_get_draft`) now return only the curated `headers` map by default; the full ordered raw MIME header list (`payload_headers`) requires `headers: "raw"` (#199)
- An unrecognized or non-string `headers` value on those tools is rejected before the Gmail API call — naming the value when it is a string, the type when it is not — rather than silently falling back to the default (#199)
- An unrecognized or non-string `body_format` value on Gmail read tools is rejected before the Gmail API call instead of silently falling back to text (#213)

### Fixed

- Fixed `gmail_download_attachment` rejecting attachment IDs Gmail re-mints between API calls, restoring the list-then-download flow (#210)

## [0.4.7] - 2026-07-10

### Fixed

- Corrected the embedded CLI/server version reported by `gsuite-mcp version`.

## [0.4.6] - 2026-07-10

### Added

- Added `gmail_list_attachments` and `gmail_download_attachment` for listing Gmail attachment metadata and saving attachments directly to local files (#192)

## [0.4.5] - 2026-06-22

### Changed

- Updated Go dependencies: `golang.org/x/sync` to `0.21.0`, `google.golang.org/api` to `0.284.0`, and `modernc.org/sqlite` to `1.52.0` (#184)

## [0.4.4] - 2026-06-22

### Changed

- Updated GitHub Actions workflows to use `actions/checkout@v7` (#186)

## [0.4.3] - 2026-06-22

### Changed

- Gmail message `headers` is now a curated convenience map again, widened with high-value routing, threading, list, content-type, and trust headers such as `reply-to`, `in-reply-to`, `references`, `list-unsubscribe`, and `authentication-results` (#188)

### Fixed

- Gmail message `headers` no longer includes verbose `Received` traces, arbitrary headers, or full `DKIM-Signature` values; full ordered headers remain available via `payload_headers` (#188)

## [0.4.2] - 2026-06-22

### Added

- Gmail message reads now include `payload_headers`, preserving Gmail's ordered `payload.headers[]` list and repeated headers such as `Received` (#187)

### Changed

- Gmail message `headers` now includes all returned message headers as lowercased lookup keys instead of a curated subset (#187)

### Fixed

- `gmail_get` with `format: "raw"` now returns Gmail's raw RFC822 base64url payload when provided by the API (#187)

## [0.2.0] - 2026-03-20

### Added

- **Multi-installation support**: `--config-dir` flag and `GSUITE_MCP_CONFIG_DIR` env var to run multiple instances with different GCP projects (#85)
- **Citation tools** (11 tools): Large document indexing with chunking, FTS5 search, concept extraction, and citation formatting (feature-flagged via `large_doc_indexing`)
- **Google Forms** (5 tools): Get form structure, create forms, batch update, list/get responses (#78)
- **Google Slides** (5 tools): Read presentations, get slides, thumbnails, create, batch update (#77)
- **Gmail send-as aliases and delegation** (9 tools): Manage send-as identities and delegate access (#79)
- **Drive access filtering**: Configurable allowlist/blocklist for shared drives (#76)
- **Docs enhancements**: Markdown export, find-replace, PDF export, doc import (#74)
- **Docs styling and Sheets formatting**: Paragraph styles, charts, pivot tables (#73)
- **Calendar enhancements**: Focus Time, OOO events, conference data, free/busy (#72)
- **Drive enhancements**: Shareable links, file type filter, comments, revisions (#71)
- Protocol-level MCP tests for regression prevention (#83)

### Changed

- Default OAuth port changed from `8100` to `38917` to avoid conflicts with common dev servers

## [0.1.0] - 2026-02-09

### Added

- **Gmail** (36 tools): Search, read, send, reply, archive, trash, labels, filters, drafts, threads, batch operations, vacation responder
- **Calendar** (10 tools): List events, create/update/delete, recurring events, free/busy queries, Google Meet integration
- **Docs** (16 tools): Create, read, append, insert, replace, delete, formatting, lists, tables, images, headers/footers
- **Tasks** (10 tools): Lists, tasks, subtasks, due dates, completion, reordering
- **Sheets** (8 tools): Read, write, append, batch operations, create, clear
- **Contacts** (12 tools): List, search, create, update, delete, contact groups
- **Drive** (13 tools): Search, get, download, upload, list, create folder, move, copy, trash, delete, share, permissions
- Multi-account support with per-operation `account` parameter
- Dynamic OAuth2 credential discovery
- CLI subcommands: `init`, `auth`, `accounts`
