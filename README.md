# gsuite-mcp

[![Go 1.27.3+](https://img.shields.io/badge/Go-1.27.3+-00ADD8?logo=go)](https://go.dev)
[![MCP](https://img.shields.io/badge/MCP-compatible-blue)](https://modelcontextprotocol.io)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Complete Google Workspace MCP server — Gmail, Calendar, Drive, Docs, Tasks, Sheets, Slides, Forms, Contacts, Search Console, Meet, Drive Activity, Chat, and opt-in Apps Script and Analytics (GA4). Single Go binary with true multi-account support.

## Quick Start

**[→ Full Installation Guide](INSTALLATION.md)** — Get running in under 10 minutes

```bash
git clone https://github.com/aliwatters/gsuite-mcp.git
cd gsuite-mcp
./install.sh

# Authenticate
gsuite-mcp auth you@example.com

# Add to your MCP client config
```

For an existing OAuth project, see [Adding Another Workspace Account](docs/ADDING_WORKSPACE_ACCOUNT.md).

`install.sh` builds the MCP harness binary to `~/.local/libexec/gsuite-mcp` and also installs a PATH/CLI copy at `~/.local/bin/gsuite-mcp`. It skips a rebuild only when both installed binaries match HEAD. Re-run with `--force` or `FORCE_REBUILD=1` to force a rebuild. Set `INSTALL_PREFIX` to change the install location.

## Why gsuite-mcp?

- **Multi-account**: Switch accounts per operation with `"account": "you@example.com"`
- **Complete coverage**: Gmail, Calendar, Drive, Docs, Tasks, Sheets, Slides, Forms, Contacts, Search Console, Meet, Drive Activity, Chat, and opt-in Apps Script and Analytics (GA4)
- **Single binary**: No Python, no Node, no runtime dependencies
- **MCP native**: JSON Schema 2020-12, proper tool descriptions

<details>
<summary>Comparison with google-workspace MCP</summary>

| Feature | google-workspace | gsuite-mcp |
|---------|------------------|------------|
| Multi-account | User-level | Per-operation |
| JSON Schema | draft-07 (Claude errors) | 2020-12 |
| Services | Gmail only | Full Workspace |
| Runtime | Python + uv | Single Go binary |
| Batch operations | Limited | Full support |

</details>

## Tools Overview

### Gmail (55 tools)
Full inbox management: search, read, send, reply, forward, archive, trash, labels, filters, drafts, threads, batch operations, raw `.eml` export, vacation responder, send-as aliases, delegation.

### Calendar (13 tools)
Complete calendar control: list and create secondary calendars, list events, create/update/delete, recurring events (with RFC 5545 `RRULE`/`EXDATE` and `transparency` Free/Busy support), free/busy queries, Google Meet integration.

### Drive (25 tools)
File management with shared drive support: search (with friendly file type filter), upload, download, directory sync, list, create folders, move, copy, trash, delete, share, permissions, shareable links, comments & replies, version history (revisions).

### Docs (29 tools)
Document creation and editing: create, read, structure, append, insert, replace, delete, formatting (bold, italic, headings, format-by-find), lists, tables, images, headers/footers, markdown export, PDF export, import, named ranges, suggested edits.

### Tasks (10 tools)
Task management: lists, tasks, subtasks, due dates, completion, reordering.

### Sheets (16 tools)
Spreadsheet operations: read, write, append, batch operations, create, cell formatting, conditional formatting, data validation, charts, pivot tables.

### Slides (5 tools)
Presentation operations: get presentation metadata and structure, get individual slide details, slide thumbnails, create presentations, batch update (add/modify/delete slides, text, shapes, images).

### Forms (5 tools)
Form management: get form structure and questions, create forms, batch update (add/update/delete questions, settings), list responses, get individual responses.

### Contacts (12 tools)
Contact management: list, search, create, update, delete, contact groups.

### Search Console (5 tools)
Verified sites, sitemaps, search analytics, and URL inspection. Uses the full `webmasters` OAuth scope so sitemap submit can write. Accounts authenticated before this scope was added need one `gsuite-mcp auth <email>` re-run. Other services keep working until then, and startup logs the missing scope.

### Meet (6 tools, opt-in)
Conference record retrieval: list/get conference records, list participants, list/get transcripts, get transcript entries for meeting summarization. Registered only when `features.meet` is true. See [Optional Chat, Meet, Drive Activity, and Apps Script tools](#optional-chat-meet-drive-activity-and-apps-script-tools).

### Drive Activity (1 tool, opt-in)
Audit trail queries: query activity history for Drive files and folders (who edited, created, moved, shared, with time range and action type filters). Registered only when `features.drive_activity` is true.

### Chat (9 tools, opt-in)
Google Chat management: list/get/create spaces, list/get/send messages, thread replies, add/remove reactions, list space members. Registered only when `features.chat` is true.

### Apps Script (3 tools, opt-in)
Create or update a private standalone Apps Script project from a built-in recipe or custom source, read the project back, and list executions. Registered only when `features.apps_script` is true. Every call requires `account` and does not fall back to the default account. See [Optional Chat, Meet, Drive Activity, and Apps Script tools](#optional-chat-meet-drive-activity-and-apps-script-tools).

### Analytics (3 tools, opt-in)
Read-only Google Analytics 4 queries: list GA4 account summaries and property resource names (`properties/<id>`), run realtime reports, and run historical reports with date ranges, dimension filters, and sorting. Registered only when `features.analytics` is true (`false` by default) and uses the read-only `https://www.googleapis.com/auth/analytics.readonly` scope. See [Optional Chat, Meet, Drive Activity, and Apps Script tools](#optional-chat-meet-drive-activity-and-apps-script-tools).

<details>
<summary>Full tool reference</summary>

#### Gmail Core
| Tool | Description |
|------|-------------|
| `gmail_search` | Search messages with Gmail query syntax |
| `gmail_get` | Get single message with full content |
| `gmail_get_message` | Alias for `gmail_get` |
| `gmail_get_messages` | Batch get messages (max 25) |
| `gmail_get_thread` | Get full conversation thread |
| `gmail_send` | Send new email, optionally with local attachments and a verified `from` alias |
| `gmail_reply` | Reply to existing thread, optionally with local attachments and a verified `from` alias |
| `gmail_forward` | Forward a message inline or as a `message/rfc822` attachment, with an optional verified `from` alias and post-send labeling/archiving of the original (see [Forwarding mail](#forwarding-mail)) |
| `gmail_draft` | Create draft, optionally with local attachments and a verified `from` alias |
| `gmail_list_labels` | List all labels with counts |

**Header detail on `gmail_get`/`gmail_get_message`/`gmail_get_messages`/`gmail_get_thread`/`gmail_get_draft`** (breaking change): these tools return a curated, lowercase `headers` map whenever Gmail returns a message payload (`format: "minimal"` returns none) (`date`, `from`, `to`, `cc`, `bcc`, `subject`, `message-id`, `reply-to`, `sender`, `delivered-to`, `x-original-to`, `return-path`, `in-reply-to`, `references`, `list-unsubscribe`, `list-unsubscribe-post`, `list-id`, `auto-submitted`, `precedence`, `content-type`, `authentication-results`, `received-spf`, plus `dkim-signature=present` when available). Gmail's full ordered raw MIME header list — `payload_headers`, which preserves repeated headers like multiple `Received` lines — is **no longer included by default**. Pass `headers: "raw"` to opt in for SPF/DKIM/ARC debugging; a batch of messages with `payload_headers` inlined can blow past output size limits (#199). `body_format` defaults to `"text"`, which already returns just the decoded plain-text body with no MIME multipart scaffolding.

#### Gmail Management
| Tool | Description |
|------|-------------|
| `gmail_modify_message` | Add/remove labels (a call that removes `SPAM` and adds `TRASH` is refused: call `gmail_not_spam` first, then trash separately) |
| `gmail_archive` | Remove from inbox |
| `gmail_trash` / `gmail_untrash` | Move to/from trash |
| `gmail_mark_read` / `gmail_mark_unread` | Mark read status |
| `gmail_star` / `gmail_unstar` | Star/unstar |
| `gmail_spam` / `gmail_not_spam` | Spam management for one message (`message_id`), a batch of messages (`message_ids`, max 1000) or a batch of threads (`thread_ids`, max 100). Provide exactly one selector; combining them is rejected. `gmail_spam` adds `SPAM` and removes `INBOX`; `gmail_not_spam` removes `SPAM` and adds `INBOX`. IDs are validated (no empty arrays, non-strings or blank IDs) and de-duplicated; thread failures are reported per thread. These are label changes only, with no claim about Gmail filter training |

#### Gmail Batch
| Tool | Description |
|------|-------------|
| `gmail_batch_modify` | Batch label changes (same `SPAM`→`TRASH` guard as `gmail_modify_message`) |
| `gmail_batch_archive` | Archive multiple |
| `gmail_batch_trash` | Trash multiple |

#### Gmail URL / Web-ID Resolution
| Tool | Description |
|------|-------------|
| `gmail_resolve_web_id` | Resolve a Gmail web-UI ID (from a browser URL) to API message/thread IDs. Accepts a full Gmail URL (`https://mail.google.com/mail/u/0/#inbox/FMfcg…`) or bare ID in any form: `FMfcg…` (current), `thread-f:<decimal>` (legacy), `msg-f:<decimal>` (legacy), or an already-API hex ID. `FMfcg…` candidates are validated against the selected account before IDs are returned; if validation fails, use `gmail_search` with subject, sender, or date terms. |

**Example:**
```
gmail_resolve_web_id(id="https://mail.google.com/mail/u/0/#inbox/FMfcgzQgLrxVJjTVKwvFRgbdLPFsxXfj")
# → { thread_id: "552634d52b0bc546", message_id: "6dd2cf16cc577e3", id_kind: "FMfcg" }
# If those decoded IDs are not fetchable for the selected account, the tool returns
# an explicit error recommending gmail_search instead of returning unusable IDs.

gmail_resolve_web_id(id="thread-f:1821570065795440641")
# → { thread_id: "19478452e138e001", id_kind: "thread-f" }
```

#### Gmail Extended
| Tool | Description |
|------|-------------|
| `gmail_get_attachment` | Download attachment as base64 data |
| `gmail_list_attachments` | List downloadable attachments on a message (`part_id` is the stable handle) |
| `gmail_download_attachment` | Save a message attachment to a local file (select by `part_id`) |
| `gmail_export` | Archive messages as raw `.eml` files into a new private directory with `index.jsonl` and a SHA-256 `MANIFEST.json` (see [Exporting mail](#exporting-mail)) |
| `gmail_list_filters` / `gmail_create_filter` / `gmail_delete_filter` | Filter management |
| `gmail_create_label` / `gmail_update_label` / `gmail_delete_label` | Label management |
| `gmail_list_drafts` / `gmail_get_draft` / `gmail_update_draft` / `gmail_delete_draft` / `gmail_send_draft` | Draft management. `gmail_update_draft` preserves the draft's verified From and thread and refuses multipart drafts; `gmail_send_draft` re-validates the stored From before sending (see [Updating and sending drafts](#updating-and-sending-drafts)) |
| `gmail_thread_archive` / `gmail_thread_trash` / `gmail_thread_untrash` / `gmail_modify_thread` | Thread operations (`gmail_modify_thread` has the same `SPAM`→`TRASH` guard) |
| `gmail_get_profile` | Account info |
| `gmail_get_vacation` / `gmail_set_vacation` | Vacation responder |
| `gmail_list_send_as` / `gmail_get_send_as` | List/get send-as aliases |
| `gmail_create_send_as` / `gmail_update_send_as` / `gmail_delete_send_as` | Manage send-as aliases |
| `gmail_verify_send_as` | Verify external send-as alias |
| `gmail_list_delegates` / `gmail_create_delegate` / `gmail_delete_delegate` | Delegation management |

#### Calendar
| Tool | Description |
|------|-------------|
| `calendar_list_events` | List events with filtering (supports event_types filter) |
| `calendar_get_event` | Get event details (includes conference data) |
| `calendar_create_event` | Create event (supports `recurrence`, `transparency`, and optional Google Meet) |
| `calendar_update_event` | Update event (supports `recurrence` and `transparency`) |
| `calendar_delete_event` | Delete event |
| `calendar_list_calendars` | List available calendars |
| `calendar_create_calendar` | Create a secondary calendar (`summary`, optional `description` and IANA `time_zone`) |
| `calendar_quick_add` | Create from natural language |
| `calendar_free_busy` | Query availability across calendars |
| `calendar_list_instances` | List recurring event instances |
| `calendar_update_instance` | Update single recurrence |
| `calendar_create_focus_time` | Create Focus Time with auto-decline |
| `calendar_create_out_of_office` | Create Out of Office with auto-decline |

#### Drive
| Tool | Description |
|------|-------------|
| `drive_search` | Search files with query syntax (includes shared drives) |
| `drive_get` | Get file metadata |
| `drive_download` | Download file content (text or base64) |
| `drive_upload` | Upload new file from inline content or a local `file_path` (resumable streaming); returns id, name, size, md5Checksum |
| `drive_update_file` | Replace a file's body and/or rename it (no delete) |
| `drive_sync_dir` | Sync a local directory with a Drive folder. `direction` is required (`up` or `down`). Skips unchanged files, can `dry_run`, and deletes only when `delete_extraneous` is true |
| `drive_list` | List files in folder (optional exact `name` filter; returns size and md5Checksum) |
| `drive_create_folder` | Create folder |
| `drive_move` | Move file to different folder |
| `drive_copy` | Copy a file |
| `drive_trash` | Move file to trash |
| `drive_delete` | Permanently delete file |
| `drive_share` | Share file with users |
| `drive_get_permissions` | Get file permissions |
| `drive_get_shareable_link` | Get shareable URL with sharing status |
| `drive_list_comments` | List comments on a file |
| `drive_get_comment` | Get a specific comment |
| `drive_create_comment` | Create a comment |
| `drive_update_comment` | Update a comment |
| `drive_delete_comment` | Delete a comment |
| `drive_list_replies` | List replies on a comment |
| `drive_create_reply` | Reply to a comment |
| `drive_list_revisions` | List file version history |
| `drive_get_revision` | Get revision metadata |
| `drive_download_revision` | Download a specific revision |

#### Docs
| Tool | Description |
|------|-------------|
| `docs_create` | Create new document |
| `docs_get` | Get content as plain text |
| `docs_get_metadata` | Get title, word count |
| `docs_get_structure` | Get document structure with character indices |
| `docs_append_text` | Append to end |
| `docs_insert_text` | Insert at position |
| `docs_replace_text` | Find and replace |
| `docs_delete_text` | Delete range |
| `docs_insert_table` | Insert table |
| `docs_insert_link` | Insert hyperlink |
| `docs_format_text` | Bold, italic, color, font |
| `docs_format_by_find` | Find text and apply formatting (no position math) |
| `docs_clear_formatting` | Remove formatting |
| `docs_set_paragraph_style` | Headings, alignment |
| `docs_create_list` / `docs_remove_list` | Bullet/numbered lists |
| `docs_insert_page_break` | Page breaks |
| `docs_insert_image` | Insert image from URL |
| `docs_create_header` / `docs_create_footer` | Headers/footers |
| `docs_batch_update` | Raw API access |
| `docs_get_as_markdown` | Get content as markdown |
| `docs_find_and_replace` | Find and replace text |
| `docs_export_to_pdf` | Export Doc/Sheet/Slides to PDF |
| `docs_import_to_google_doc` | Import text/HTML/markdown as Google Doc |
| `docs_list_named_ranges` | List all named ranges in a document |
| `docs_create_named_range` | Create a named range (stable editing anchor) |
| `docs_delete_named_range` | Delete a named range by ID |
| `docs_get_suggested_edits` | Get suggested edits (insertions, deletions, formatting) |

#### Tasks
| Tool | Description |
|------|-------------|
| `tasks_list_tasklists` | List all task lists |
| `tasks_list` | List tasks in a list |
| `tasks_get` | Get task details |
| `tasks_create` | Create task |
| `tasks_update` | Update task |
| `tasks_complete` | Mark complete |
| `tasks_delete` | Delete task |
| `tasks_create_tasklist` / `tasks_update_tasklist` / `tasks_delete_tasklist` | Task list management |
| `tasks_move` | Reorder or make subtask |
| `tasks_clear_completed` | Clear completed |

#### Sheets
| Tool | Description |
|------|-------------|
| `sheets_get` | Get spreadsheet metadata |
| `sheets_read` | Read cell range |
| `sheets_write` | Write to cells |
| `sheets_append` | Append rows |
| `sheets_create` | Create spreadsheet |
| `sheets_batch_read` | Read multiple ranges |
| `sheets_batch_write` | Write multiple ranges |
| `sheets_clear` | Clear cell range |
| `sheets_format_cells` | Background, font, bold, alignment, number format |
| `sheets_add_conditional_format` | Boolean or gradient formatting rules |
| `sheets_add_data_validation` | Dropdowns, number constraints, custom formulas |
| `sheets_create_chart` | Create embedded chart (bar, line, pie, etc.) |
| `sheets_update_chart` | Update chart title or type |
| `sheets_delete_chart` | Delete embedded chart |
| `sheets_create_pivot_table` | Create pivot table for data summarization |
| `sheets_batch_update` | Raw API access for advanced operations |

#### Contacts
| Tool | Description |
|------|-------------|
| `contacts_list` | List all contacts |
| `contacts_get` | Get contact details |
| `contacts_search` | Search contacts |
| `contacts_create` | Create contact |
| `contacts_update` | Update contact |
| `contacts_delete` | Delete contact |
| `contacts_list_groups` | List contact groups |
| `contacts_get_group` | Get group with members |
| `contacts_create_group` / `contacts_update_group` / `contacts_delete_group` | Group management |
| `contacts_modify_group_members` | Add/remove from group |

#### Search Console
| Tool | Description |
|------|-------------|
| `searchconsole_list_sites` | List verified sites and the account's permission level |
| `searchconsole_list_sitemaps` | List sitemaps for a site, optionally under one sitemap index |
| `searchconsole_submit_sitemap` | Submit a sitemap URL or path for a site |
| `searchconsole_query_analytics` | Query clicks, impressions, CTR, and position |
| `searchconsole_inspect_url` | Inspect a URL's index status, plus mobile usability and rich results when present |

`searchconsole_query_analytics` dates are `YYYY-MM-DD`. `dimensions` is any of `query`, `page`, `country`, `device`, `date`, `searchAppearance`. `type` is `web`, `image`, `video`, `news`, `discover`, or `googleNews`. `data_state` is `all` or `final`. `row_limit` is 1–25000 (default 100). Filter with `query_filter`, `page_filter`, `country_filter`, and `device_filter`, or with `dimension_filter_groups`.

#### Slides
| Tool | Description |
|------|-------------|
| `slides_get_presentation` | Get presentation metadata, slide list with text previews |
| `slides_get_page` | Get full details of a single slide (shapes, images, tables, text) |
| `slides_get_thumbnail` | Get slide thumbnail image URL |
| `slides_create` | Create new presentation |
| `slides_batch_update` | Batch update (add/modify/delete slides, text, shapes, images) |

#### Forms
| Tool | Description |
|------|-------------|
| `forms_get` | Get form metadata, questions, and structure |
| `forms_create` | Create new form |
| `forms_batch_update` | Batch update (add/update/delete questions, settings) |
| `forms_list_responses` | List all form responses |
| `forms_get_response` | Get a single form response |

#### Meet
| Tool | Description |
|------|-------------|
| `meet_list_conference_records` | List conference records visible to the user |
| `meet_get_conference_record` | Get a specific conference record |
| `meet_list_participants` | List participants of a conference |
| `meet_list_transcripts` | List transcripts for a conference |
| `meet_get_transcript` | Get transcript details |
| `meet_list_transcript_entries` | Get transcript text entries for summarization |

#### Drive Activity
| Tool | Description |
|------|-------------|
| `driveactivity_query` | Query activity history for a Drive file or folder |

#### Chat
| Tool | Description |
|------|-------------|
| `chat_list_spaces` | List Chat spaces |
| `chat_get_space` | Get space details |
| `chat_create_space` | Create a new space |
| `chat_list_messages` | List messages in a space |
| `chat_get_message` | Get a specific message |
| `chat_send_message` | Send a message to a space |
| `chat_create_reaction` | Add a reaction to a message |
| `chat_delete_reaction` | Remove a reaction |
| `chat_list_members` | List members of a space |

#### Apps Script
| Tool | Description |
|------|-------------|
| `appsscript_provision_recipe` | Create or update a private standalone project from `gmail-newsletter-retention` or custom source. `account` is required. Reads the uploaded files back. Does not call `scripts.run` or install triggers |
| `appsscript_get_project` | Read project metadata, the editor URL, file SHA-256 hashes, and the manifest. Pass `include_source` to include file text |
| `appsscript_list_executions` | List executions for one project (`function_name`, `process_type`, `process_status`, `start_time`, `duration`) |

`appsscript_provision_recipe` creates a new project when `script_id` is omitted. It never picks an existing project by title. An existing `script_id` whose files already match is left unchanged. Replacing differing files requires `confirm_update_active` because execution history cannot rule out an installed trigger. `dry_run` returns the plan and does not write. `time_zone` is an IANA name and defaults to `UTC`.

#### Analytics (GA4, opt-in, read-only)
| Tool | Description |
|------|-------------|
| `analytics_list_properties` | List accessible GA4 account summaries and property resource names (for example `properties/200001`), with pagination via `page_size` and `page_token` |
| `analytics_run_realtime_report` | Run a read-only GA4 realtime report (`property`, `metrics`, optional `dimensions`, `minute_ranges`, `dimension_filter`, `limit`, `return_property_quota`) |
| `analytics_run_report` | Run a read-only GA4 report over historical `date_ranges` (`property`, `date_ranges`, `metrics`, optional `dimensions`, `dimension_filter`, `order_bys`, `limit`, `offset`, `return_property_quota`) |

</details>

## Usage Examples

### Non-interactive tool calls

Scripts can invoke registered tools directly. The `call` command does not start a browser or an auth server; authenticate separately with `gsuite-mcp auth <email>` when needed. Results are JSON on stdout, and errors are written to stderr. Exit codes are `0` for success, `1` for tool or argument errors, and `2` when authentication is required.

```bash
gsuite-mcp call drive_list --account user@example.com --args '{"folder_id":"root"}'
gsuite-mcp call drive_upload --account user@example.com --args-file upload-args.json
```

For uploads, pass `file_path` in the JSON arguments to stream a local file without loading it into the argument string. `drive_list` and `drive_search` return `next_page_token` (empty when complete) and `truncated` so scripts can follow every page.

### Syncing a directory

`drive_sync_dir` copies one way between an absolute local directory and an existing Drive folder. `direction` must be `up` (local files win) or `down` (Drive wins). There is no bidirectional mode.

`include` and `exclude` are optional lists of relative POSIX globs. A pattern with no `*`, `?`, or `[` matches that path and everything under it, so `notes` includes `notes/a.txt`. A wildcard uses `path.Match` against the full relative path (`sub/*.txt` is one level). A wildcard with no `/` also matches the base name, so `*.txt` matches `sub/a.txt`. `exclude` is applied after `include`. Paths that miss the filter are skipped and are not treated as extraneous.

`dry_run: true` returns the planned actions and `planned_bytes` without writing. Unchanged files are `skipped_unchanged` when Drive's `md5Checksum` matches a streaming local MD5, or when Drive has no checksum and the size and modification time match within 2 seconds. On `up`, a new local file with the same MD5 and size as an extraneous Drive file is moved or renamed on the server instead of uploaded again.

`delete_extraneous` defaults to false. When true, `up` moves extraneous Drive files to trash and never permanently deletes them. Google Workspace files (Docs, Sheets, Slides, Forms, and any other `application/vnd.google-apps.*` type except folders) are skipped with a warning and are never trashed. `down` deletes extraneous regular files only inside `local_dir`, then removes empty directories. Symlinks are skipped with a warning and are never followed.


### Multi-Account

All tools accept an optional `account` parameter:

```json
{"query": "is:unread", "account": "work"}
{"message_id": "abc123", "account": "personal"}
{"query": "from:amazon"}  // uses default account
```

### Common Workflows

For scheduled Google-hosted recipes, see the [Apps Script runbook](docs/APPS_SCRIPT_RUNBOOK.md).

<details>
<summary>Email triage</summary>

```
1. gmail_search({"query": "is:unread", "account": "support"})
2. gmail_get({"message_id": "...", "account": "support"})
3. gmail_reply({"message_id": "...", "body": "Thanks for reaching out...", "attachments": ["/abs/path/to/form.pdf"]})
4. gmail_batch_archive({"message_ids": [...]})
```

To inspect an inbound attachment:

```
1. gmail_list_attachments({"message_id": "...", "account": "support"})
2. gmail_download_attachment({"message_id": "...", "part_id": "1", "output_dir": "~/Desktop", "account": "support"})
```

`part_id` is the stable handle. Gmail mints a new `attachment_id` on every read, so
two listings of the same message report different `attachment_id` values for the same
file. Earlier tokens keep working — `gmail_download_attachment` passes an
`attachment_id` it does not recognise straight to the Gmail API rather than rejecting
it — but `part_id` is what you can hold on to and compare. When a message has exactly
one attachment, both selectors can be omitted.

</details>

<details>
<summary>Forwarding mail</summary>

<a id="forwarding-mail"></a>

`gmail_forward` sends an existing message on as a new message in a new thread:

```
gmail_forward({"message_id": "18c3...", "to": "accounting@example.com", "note": "Please file this."})
gmail_forward({"message_id": "18c3...", "to": "abuse@example.net", "as_attachment": true, "from": "support@example.com", "add_labels": ["Reported"], "archive_original": true})
```

- Parameters: `message_id` and `to` (required); `cc`, `bcc`, `note`; `as_attachment`
  (default `false`); `from` (verified send-as alias, same rules as `gmail_send`);
  `add_labels` (label IDs or exact names); `archive_original` (default `false`); `account`.
- Inline mode (default) prepends `note` and a `---------- Forwarded message ---------`
  block (original From, Date, Subject, To and Cc) to the original `text/plain` and
  `text/html` bodies. HTML text is escaped. Inline images (`Content-ID` parts), named
  attachments and their MIME headers are kept unchanged. Bodies are re-encoded as
  UTF-8 quoted-printable. Supported body charsets are UTF-8, US-ASCII, ISO-8859-1, and
  windows-1252. `ISO-8859-1` inline bodies are decoded using `windows-1252` per WHATWG
  Encoding conventions.
- Inline mode refuses, before sending, messages that are malformed, larger than 25 MiB,
  nested more than 16 multipart levels, have more than 256 MIME parts, or use an
  unsupported charset or transfer encoding. Retry those with `as_attachment: true`.
- `as_attachment: true` sends `note` (or a short default line) as the body and attaches
  the original byte-for-byte as `message/rfc822` (`forwarded-message.eml`) with a
  `7bit`, `8bit` or `binary` transfer encoding.
- The subject becomes `Fwd: <original>` unless it already starts with `Fwd:` or `Fw:`.
  Control characters in the original subject are replaced with spaces.
- `add_labels` is validated against the mailbox labels before sending; an unknown or
  ambiguous name refuses the forward. Labels and `archive_original` (removes `INBOX`)
  are applied to the original only after the forward is sent. If that update fails, the
  result is still a success: it carries the sent `id`/`thread_id`, `original_updated:
  false`, `original_update_error` and a `warning`. Do not resend in that case.
- The result includes the sender receipt fields (`requested_from`, `effective_from`,
  `sender_status`, `from_source`) as for `gmail_send`.

</details>

<details>
<summary>Exporting mail</summary>

<a id="exporting-mail"></a>

`gmail_export` archives messages byte-for-byte as raw RFC 822 `.eml` files:

```
gmail_export({"query": "from:billing@example.com", "output_dir": "~/exports/billing-2026", "account": "work"})
gmail_export({"thread_ids": ["18c2..."], "message_ids": ["18c3..."], "expand_threads": false, "output_dir": "/abs/path/new-dir"})
```

- `output_dir` must be absolute (or start with `~/`), must not exist yet, and its parent
  must exist. It is created exclusively with `0700` permissions; every write is confined
  beneath it, so an existing directory, a symlink at that path, or a concurrent export to
  the same path is refused.
- Selectors (`query`, `message_ids`, `thread_ids`) are unioned and de-duplicated; at least
  one is required. All query pages are read (at most 50000 messages per export).
  `expand_threads` (default `true`) adds the rest of each matched conversation.
  `include_spam_trash` (default `false`) controls whether Spam and Trash messages found by
  the query or thread expansion are included; explicit `message_ids` are always exported.
  Both booleans reject non-boolean values.
- Layout: `messages/<UTC YYYY>/<id>.eml` (`0600`), `index.jsonl` (one line per message,
  sorted by id: `id`, `thread_id`, `internal_date`, `labels`, `path`, `size`, `sha256`),
  and `MANIFEST.json` (relative path, size and SHA-256 of every `.eml` and `index.jsonl`,
  plus `file_count` and `size_bytes`).
- `MANIFEST.json` is published last, atomically, and only when discovery and every write
  succeeded. Without it, the directory is a partial archive: the tool result has
  `complete: false` and per-item errors, is flagged as an error, and `gsuite-mcp call`
  exits non-zero.
- The result is a summary only (counts, bytes, date range, errors); no mail content is
  returned. `mbox` output is not supported yet.

</details>

<details>
<summary>Schedule a meeting</summary>

```
calendar_create_event({
  "summary": "Team Standup",
  "start_time": "2024-02-05T09:00:00-08:00",
  "end_time": "2024-02-05T09:30:00-08:00",
  "attendees": ["colleague@example.com"],
  "add_conferencing": true
})
```

</details>

<details>
<summary>Create a secondary calendar with recurring free events</summary>

```
1. calendar_create_calendar({
     "summary": "Community Reference Schedule",
     "description": "Weekly informational events",
     "time_zone": "America/Los_Angeles"
   })
2. calendar_create_event({
     "calendar_id": "<returned-calendar-id>",
     "summary": "Weekly Office Hours",
     "start_time": "2026-10-26T09:00:00-07:00",
     "end_time": "2026-10-26T10:00:00-07:00",
     "timezone": "America/Los_Angeles",
     "recurrence": [
       "RRULE:FREQ=WEEKLY;BYDAY=MO",
       "EXDATE;TZID=America/Los_Angeles:20261123T090000"
     ],
     "transparency": "transparent"
   })
```

</details>

<details>
<summary>Create a formatted document</summary>

```
1. docs_create({"title": "Project Report"})
2. docs_append_text({"document_id": "...", "text": "Project Report\n\nIntroduction..."})
3. docs_set_paragraph_style({"document_id": "...", "start_index": 1, "end_index": 15, "named_style_type": "TITLE"})
```

</details>

## For AI Agents

If you're an AI agent or building integrations, see [docs/AGENTS.md](docs/AGENTS.md) for:
- Project architecture and patterns
- Tool registration patterns
- Error handling conventions
- Testing guidelines

### Natural Language Prompts

These prompts work well with gsuite-mcp:

- "Show my unread emails"
- "What meetings do I have today?"
- "Send an email to X about Y"
- "Create a task to review the PR by Friday"
- "Add a new contact for John Smith"
- "What's on my work calendar this week?" (uses account parameter)

## Configuration

See [INSTALLATION.md](INSTALLATION.md) for full setup instructions.

**Config location**: `~/.config/gsuite-mcp/`

```
~/.config/gsuite-mcp/
├── client_secret.json      # Your OAuth app credentials
├── config.json             # Settings (optional — created by `gsuite-mcp init`)
└── credentials/
    └── {email}.json        # Per-account tokens
```

### OAuth Callback Port

The default OAuth callback port is **38917**. Override it in `config.json`:

```json
{ "oauth_port": 9000 }
```

Or via environment variable: `GSUITE_MCP_OAUTH_PORT=9000`

### Vendor-Neutral OAuth Token Command Hook

Set `GSUITE_OAUTH_TOKEN_CMD` to supply OAuth refresh tokens from any external secret source
(password manager, vault, environment injection — any tool that can print a token to stdout).

**Contract**:
- The command receives the account identifier (email address) as its first argument.
- It must print the OAuth refresh token to stdout and exit 0.
- Non-zero exit = failure; gsuite-mcp logs the exit code and stderr, then returns a clear error.

```bash
# Example: use any secret-retrieval tool that accepts an account id and prints a token
export GSUITE_OAUTH_TOKEN_CMD="my-secret-tool get-oauth-token"

# gsuite-mcp will call: my-secret-tool get-oauth-token user@example.com
# and use the token printed to stdout as the OAuth refresh token for that account.
```

When `GSUITE_OAUTH_TOKEN_CMD` is **not set**, gsuite-mcp reads tokens from local JSON files
in the credentials directory (default behaviour — unchanged). The env var is process-wide:
all accounts use the hook when it is set.

The hook is secret-manager agnostic. It works with 1Password CLI, HashiCorp Vault,
`pass`, environment injection, or any other tool that follows the contract above.

### Drive Access Filtering

Restrict which shared drives are accessible via MCP tools. Add `drive_access` to `config.json`:

```json
{
  "oauth_port": 38917,
  "drive_access": {
    "allowed": ["Marketing", "Engineering"]
  }
}
```

**Modes** (choose one):
- **Allowlist**: `"allowed": ["Drive A", "Drive B"]` — only these shared drives + My Drive
- **Blocklist**: `"blocked": ["SENSITIVE", "HR"]` — everything except these drives

My Drive is always accessible. Setting both `allowed` and `blocked` is an error. Drives can be specified by name (case-insensitive) or ID. The filter applies to Drive, Docs, and Sheets tools.

### Optional Chat, Meet, Drive Activity, Apps Script, and Analytics tools
<a id="optional-chat-meet-drive-activity-and-apps-script-tools"></a>

Chat, Meet, Drive Activity, Apps Script, and Analytics tools are off unless you opt in (`false` by default). They are not registered, and their OAuth scopes are not requested, until the matching flag is true in `config.json` (or `"analytics"` is enabled in a specific account's `services` list):

```json
{
  "features": {
    "chat": true,
    "meet": true,
    "drive_activity": true,
    "apps_script": true,
    "analytics": true
  }
}
```

Enable only the flags you need. Then enable the matching API in the same Google Cloud project — [Chat API](https://console.cloud.google.com/apis/library/chat.googleapis.com), [Meet API](https://console.cloud.google.com/apis/library/meet.googleapis.com), [Drive Activity API](https://console.cloud.google.com/apis/library/driveactivity.googleapis.com), [Google Apps Script API](https://console.cloud.google.com/apis/library/script.googleapis.com), or for Analytics both [Google Analytics Admin API](https://console.cloud.google.com/apis/library/analyticsadmin.googleapis.com) and [Google Analytics Data API](https://console.cloud.google.com/apis/library/analyticsdata.googleapis.com) — and run `gsuite-mcp auth user@example.com` so the consent screen can grant the new scopes (Analytics uses `https://www.googleapis.com/auth/analytics.readonly`). For Apps Script, also turn on the per-account **Google Apps Script API** toggle at [Apps Script user settings](https://script.google.com/home/usersettings). Restart the MCP server after changing `features` so the new tools are registered. Existing tokens keep working for Gmail, Calendar, Drive, Docs, Sheets, Slides, Forms, Tasks, Contacts, and Search Console without that step. Search Console is part of the default tool set: accounts that signed in before the `webmasters` scope existed need one `gsuite-mcp auth <email>` re-run before Search Console calls succeed.

Apps Script provisioning uses `script.projects` to create and verify a private standalone project and `script.processes` to list executions. `appsscript_provision_recipe` stops after the verified upload. The owner previews and installs any daily trigger in the Apps Script editor. `scripts.run` is not used: an API executable deployment plus a shared standard Cloud project per account adds more setup than that handoff saves. Pass `account` explicitly (`user@example.com`). A first look is `dry_run: true` with `recipe` set to `gmail-newsletter-retention`. See [docs/APPS_SCRIPT_RUNBOOK.md](docs/APPS_SCRIPT_RUNBOOK.md).

### HTTP Auth Endpoint (MCP Server Mode)

When running as an MCP server, gsuite-mcp starts a persistent HTTP server on the OAuth port so agents and users can trigger re-authentication from a browser:

- **`http://localhost:38917/auth`** — starts OAuth flow (opens Google consent screen)
- **`http://localhost:38917/auth?account=user@gmail.com`** — pre-selects the Google account

When a tool encounters missing credentials, the error message includes a clickable auth URL. If the port is unavailable, the MCP server continues without the auth endpoint.

### Send-as aliases

Google requires a [Workspace service account with domain-wide delegation](https://developers.google.com/workspace/gmail/api/auth/scopes) and `https://www.googleapis.com/auth/gmail.settings.sharing` to create, delete, or verify a send-as alias. gsuite-mcp signs in with interactive user OAuth and does not request that scope, so `gmail_create_send_as`, `gmail_delete_send_as`, and `gmail_verify_send_as` return an error explaining this instead of a raw 403. To add an alias, use Gmail on the web (Settings > Accounts > "Send mail as"). Delegated credential support is tracked in [#254](https://github.com/aliwatters/gsuite-mcp/issues/254). Listing, reading, and updating send-as settings use `gmail.settings.basic`, which gsuite-mcp already requests.

### Choosing a From address

`gmail_send`, `gmail_reply`, `gmail_forward`, `gmail_draft`, and `gmail_update_draft` take an optional `from` address. `account` chooses which authenticated mailbox's credentials to use. `from` chooses the visible From address on that message. It must be that mailbox's primary address or a send-as alias whose verification status is `accepted`.

A primary mailbox can send as a free "Send mail as" alias (for example `support@yourdomain`) and as verified domain aliases configured on that same account. Gmail accepts only an address that is listed and verified for the authenticated account. A catch-all recipient, or any address that merely receives mail at the domain, is not authorized for outbound mail until it is added and verified under Settings > Accounts > "Send mail as".

Display name and Reply-To come from that alias's settings. There is no separate reply-to argument, and passing `from` does not change the account's default send-as address. If `from` is omitted, send and draft creation use the account default. A reply with `from` omitted is sent as an accepted non-default alias only when the inbound message was addressed to exactly one such alias (`from_source` is `inbound_recipient`). If more than one accepted alias matches, including the default alias together with another accepted alias, the reply fails and asks for `from`. Replies addressed only to the primary address, only to the default alias, or to no custom alias keep today's default sender.

Results include `requested_from`, `effective_from` (read back from the message Gmail stored, not copied from the request), `sender_status` (`confirmed`, `unconfirmed`, or `unknown`), and `from_source` (`explicit`, `inbound_recipient`, `existing_draft`, or `default`).

#### Updating and sending drafts

`gmail_update_draft` reads the draft before writing and replaces its content with a plain-text message:

- **Multipart drafts are refused.** A draft whose payload or raw `Content-Type` is `multipart/*` (for example, one with attachments), or a single-part attachment draft (a payload filename or `Content-Disposition: attachment`), is rejected before any write, because rebuilding it as plain text would silently drop its attachments and parts. Edit it in Gmail, or create a new draft with `gmail_draft` (which accepts `attachments`) and delete the old one.
- **`from` is preserved.** With `from` omitted, the From already stored on the draft is re-validated against the primary address and accepted send-as aliases and kept (`from_source` is `existing_draft`). If that address is no longer accepted, is present but blank, cannot be parsed, or the send-as list cannot be read, the update fails and asks for `from`; it never falls back to the account default. A draft with no stored From keeps the account default. Passing `from` validates and applies that alias instead (`from_source` is `explicit`).
- **The thread is preserved**, so reply drafts stay attached to their conversation: the draft's `threadId`, `In-Reply-To`, and `References` are carried forward, and an omitted or blank `subject` keeps the stored subject. Changing the subject of a draft that carries `In-Reply-To` or `References` is refused, because Gmail would split it into a new conversation.

`gmail_send_draft` re-validates the draft's stored From the same way before sending. An unknown, pending, or unparseable stored From, or a send-as lookup failure, blocks the send. Neither tool changes send-as settings.

### Re-authentication after a scope change

Search Console is requested with the default scopes (`https://www.googleapis.com/auth/webmasters`, not the read-only variant, because submitting a sitemap is a write). Accounts that signed in before that scope was added need one re-authentication. Gmail, Calendar, Drive, and the other previously granted services keep working until then. Startup logs the missing scope when the stored token records its grants.

If an operation is missing a scope supported by user OAuth, re-authenticate each affected account and accept the consent screen again:

```bash
gsuite-mcp auth
```

Stop the MCP server before running this command. Sign in as the same account, then restart the server to load the new credentials.

Tool errors for missing user OAuth scopes include the scope and the account to sign in as. When a stored token records its granted scopes, startup and token load log any missing user OAuth scopes for that account. Token values are never logged.

## Development

```bash
go build -o gsuite-mcp ./cmd/gsuite-mcp
go test ./...
go vet ./...
```

### E2E Tests

End-to-end tests run against live Google APIs using a dedicated test account. They are excluded from normal `go test` runs via the `e2e` build tag.

**Setup:**

1. Authenticate the test account: `./gsuite-mcp auth testaccount@gmail.com`
2. Create `.env` in the project root (see `e2e/.env.example`):
   ```
   E2E_TEST_ACCOUNT=testaccount@gmail.com
   ```

**Run:**

```bash
go test -tags=e2e -v -count=1 ./e2e/...
```

Tests create temporary artifacts (emails, labels, events, files, task lists) and clean up after themselves. The test account should be a dedicated account, not a production mailbox.

See [docs/AGENTS.md](docs/AGENTS.md) for contribution guidelines.

## Releases

gsuite-mcp uses a **patch-first** versioning policy — an intentional deviation from strict SemVer:

| Change type | Bump |
|---|---|
| Bug fix | patch |
| Small / low-risk additive feature (e.g. a new optional parameter) | **patch** |
| Larger feature set (multiple tools, new service area) | minor |
| Breaking change (removed/renamed tool or param, behavior change) | major |

See [RELEASING.md](RELEASING.md) for the full policy, rationale, and release process.

## Roadmap

See [docs/ROADMAP.md](docs/ROADMAP.md) for planned features and development phases.

## License

MIT
