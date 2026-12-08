# Gmail newsletter retention

Keep individually approved newsletters for 30 days, then move eligible messages to recoverable Trash. Gmail filters label new mail. They do not age it out. This recipe uses existing `gsuite-mcp` Gmail tools for labels, narrow filters, and zero-mutation checks, and a private Apps Script project for the daily job. Google runs the trigger. There is no local daemon. With `features.apps_script` left off, this recipe adds no OAuth scope. Turning that flag on requests `script.projects` and `script.processes` so `gsuite-mcp` can provision the project and list its executions.

The template is [`gmail-newsletter-retention.gs`](gmail-newsletter-retention.gs). Paste it into an Apps Script project the mailbox owner controls, or provision that project with `appsscript_provision_recipe`. Do not commit mailbox addresses, list ids, Script Property values, Apps Script project ids, or GCP project numbers. Examples below use `user@example.com` and `script-id-123`.

## What this recipe does

| Piece | Where it runs | Mutates mail? |
| --- | --- | --- |
| `gmail_list_labels`, `gmail_list_filters`, `gmail_search`, `gmail_get_thread` | `gsuite-mcp` | No |
| `gmail_create_label`, `gmail_create_filter` | `gsuite-mcp` | Yes: one label or one narrow filter |
| `previewNewsletterRetention` | Apps Script | No |
| `runNewsletterRetention` while dry-run is on | Apps Script | No |
| `runNewsletterRetention` after the owner turns dry-run off | Apps Script | Yes: `Gmail.Users.Messages.trash` on eligible ids only |
| `installDailyTrigger` / `removeTriggers` | Apps Script | Schedule only |
| `appsscript_provision_recipe` | `gsuite-mcp`, only when `features.apps_script` is true | No. Uploads the project. Does not trash mail or install the trigger |
| `appsscript_list_executions` | `gsuite-mcp`, same flag | No |

`appsscript_provision_recipe` can create the standalone project when `features.apps_script` is true. It uploads this template and the Gmail advanced service, then reads them back. It does not install the trigger. With the flag off, paste the template and do not enable the Apps Script API for that manual setup. `scripts.run` is not used. An API executable deployment plus a shared standard Cloud project per account adds more setup than the editor handoff saves. Leave the script on its default Apps Script-managed Cloud project. Do not link it to the `gsuite-mcp` OAuth client.

The script’s only mail mutation is [`users.messages.trash`](https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/trash) by message id. That is recoverable Trash. It never calls `Users.Messages.delete`, `Users.Threads.trash`, or a GmailApp trash helper. Do not implement the daily job with `gmail_trash`, `gmail_batch_trash`, or a thread trash tool. Those skip the protection checks below.

## Rules the script enforces

A message is eligible only when all of these are true:

- It has the label `newsletters-retention`.
- It matches an approved sender or an approved `List-Id`.
- Its internal date is at least `RETENTION_DAYS` old (default 30).
- It is not in Trash, Spam, Drafts, Sent, or Chat.

These protection reasons skip an otherwise eligible message:

| Reason | When it applies |
| --- | --- |
| `starred` | That message has `STARRED` |
| `important` | That message has `IMPORTANT` |
| `snoozed` | That message or another message in the thread has `SNOOZED`, or Gmail search returned it from `is:snoozed` |
| `explicit_keep_label` | That message or another message in the thread has `newsletters-keep` |
| `thread_has_user_reply` | A different message in the thread has `SENT` and does not have `DRAFT` |

The script reads the thread again immediately before each trash call. A reply or keep label that appears after the first pass stops that trash. A star or `IMPORTANT` mark protects the message that carries it. A star on a different message in the thread does not, unless that other message is the user’s reply. Snooze and the keep label protect the whole thread.

Mail that fails the label, age, or identity check is out of scope. The report uses `scope_reasons` such as `not_approved_sender_or_list` and `newer_than_retention`. Those messages are not trashed.

Gmail empties Trash on its own schedule (about 30 days). This recipe cannot undo that later purge. Restore from Trash before then. Restoring a message without starring it, applying `newsletters-keep`, or turning dry-run back on means the next live run can trash it again.

## Privacy

- Put real sender addresses and list ids only in the private Apps Script project’s Script Properties, and only in the live `gmail_create_filter` / `gmail_search` arguments the owner supplied.
- Do not copy those values, message subjects, snippets, bodies, or header addresses into this repository, an issue, a pull request, or a commit.
- Tool output may contain addresses. Use message ids, label ids, and the script’s reason codes in notes.
- The script log and its return value contain counts, Gmail ids, and reason codes. Queries are not logged. Addresses in an error string are redacted.
- `example.com` in the template comments shows the property shape. The filter arrays in the file are empty. `example.com` is not an approved sender.
- Prefer the account label from `gsuite-mcp accounts` in the `account` argument. Do not paste the mailbox address into the recipe.

Every tool call below takes `"account": "<account-label>"`. Use the same account for the whole recipe, and sign in to Apps Script as that same mailbox.

## 1. Confirm the account and the labels

`gmail_list_labels` is read-only.

```json
{ "account": "<account-label>" }
```

Reuse a label when `labels[].name` is already `newsletters-retention` or `newsletters-keep`. Copy that row’s `id`. Create a missing label only after the owner has agreed to these two names:

```json
{ "account": "<account-label>", "name": "newsletters-retention" }
```

```json
{ "account": "<account-label>", "name": "newsletters-keep" }
```

`gmail_create_label` returns `id` and `name`. If create fails because the name exists, list labels again and reuse the id. Do not create a second label under a different name. Nested names with `/` are a poor fit for Gmail search, so these names use hyphens.

Filters and `gmail_modify_message` need the label **id**, not the display name.

## 2. Add one narrow filter per approved sender or list

`gmail_list_filters` is read-only. The list payload uses `criteria.from`, `criteria.query`, and `action.add_labels`. Create uses different argument names: `from` or `query`, and `add_label_ids`.

```json
{ "account": "<account-label>" }
```

Create a filter only for an identity the owner named. One sender or one list per filter. Do not use `category:promotions`, `is:unread`, or a public mailbox domain unless the owner explicitly wants every message from that domain.

Sender filter:

```json
{
  "account": "<account-label>",
  "from": "<approved-sender>",
  "add_label_ids": ["<retention-label-id>"]
}
```

List filter. The query value is the list id token only, with a `list:` prefix. Do not put the owner’s address in it.

```json
{
  "account": "<account-label>",
  "query": "list:<approved-list-id>",
  "add_label_ids": ["<retention-label-id>"]
}
```

Before each create, reuse an existing filter when either of these is already true:

- `criteria.from` equals the approved sender (ignore case) and `action.add_labels` contains `<retention-label-id>`.
- `criteria.query` is exactly `list:<approved-list-id>` or `list:"<approved-list-id>"` and `action.add_labels` contains `<retention-label-id>`.

Stop if some other filter already adds `<retention-label-id>` and its criteria are wider than one approved sender or list. Do not delete that filter automatically. The owner decides whether to call `gmail_delete_filter`. The script still refuses mail that does not match an approved identity, but a wide filter would put unrelated mail under the retention label.

Gmail applies a new filter to mail that arrives after creation. It does not relabel the existing mailbox. That is the safe default. Existing newsletters stay put until the owner labels specific messages for a test, or labels them later in Gmail.

## 3. Preview with `gmail_search` and `gmail_get_thread`

Both calls are read-only. `gmail_search` returns ids, not bodies. `max_results` is 1–100 (default 20). Follow `next_page_token` with `page_token` when it is present.

```json
{
  "account": "<account-label>",
  "max_results": 20,
  "query": "label:newsletters-retention older_than:30d -in:trash -in:spam -in:drafts -in:sent -in:chats (<approved-identity-clause>)"
}
```

Replace `<approved-identity-clause>` privately with the same sender and list terms the owner put in the filters, joined by ` OR `. Example shape, not a real subscription: `from:sender@example.com OR list:list-name.example.com`.

This search does not explain protection reasons. For a handful of `thread_id` values, read labels only:

```json
{
  "account": "<account-label>",
  "thread_id": "<thread-id>",
  "format": "metadata"
}
```

Use `label_ids`. `SENT` on a different message in the thread means `thread_has_user_reply`. `STARRED`, `IMPORTANT`, and `SNOOZED` are the other system labels. Do not copy `headers`, `snippet`, or `body` into notes. `format: "metadata"` still returns header fields; leave them out of anything that will be stored.

A manual age search is the fallback when the script is not installed yet. It is for inspection. One-off cleanup still goes through the script so the protection checks run.

## 4. One-time steps the mailbox owner does in Google

Preview, approval, the live run, and `installDailyTrigger()` stay in the editor. An agent can upload the project when `features.apps_script` is true. It cannot finish those later steps. With the flag off, no `gsuite-mcp` scope is added.

### Provision with gsuite-mcp

Set `features.apps_script` to true. Enable the Google Apps Script API in the GCP project and the per-account toggle at [Apps Script user settings](https://script.google.com/home/usersettings). Run `gsuite-mcp auth user@example.com` and restart the server. A 403 means one of those three is still missing.

Call `appsscript_provision_recipe` with `account` set to `user@example.com`, `recipe` set to `gmail-newsletter-retention`, and `dry_run` true. The tool does not fall back to the default account and does not choose a project by title. Call it again with `dry_run` false to create a private standalone project. The response includes `script_id`, `editor_url` (`https://script.google.com/d/script-id-123/edit` for that example id), `verified_readback`, and `next_steps`.

When `verified_readback` is true, skip steps 1, 3, and 5 below. The manifest already enables Gmail v1 with user symbol `Gmail`, runtime V8, and Stackdriver logging. Do steps 4, 6, and 7: Script Properties, `previewNewsletterRetention`, and the admin-block check. Retry a failed upload with the returned `script_id`. If that project already has code or a time-driven execution, the tool returns `confirmation_required` and does not write until `confirm_update_active` is true. Pause triggers before that overwrite.

### Paste the template

Use this path when `features.apps_script` is off.

1. Open [https://script.google.com](https://script.google.com) while signed in as the mailbox this recipe is for. Create a standalone project. A generic name such as `Newsletter retention` is enough. Do not put the mailbox address in the project title if that title would be copied into a note.
2. Project settings: leave the Chrome V8 runtime enabled (the default). Set the project time zone. The daily trigger uses hour 3 in that time zone. Leave the default Cloud project. Do not switch it to the `gsuite-mcp` OAuth client and do not deploy as an API executable.
3. Replace `Code.gs` with the full text of [`gmail-newsletter-retention.gs`](gmail-newsletter-retention.gs). Confirm the constants at the top are still `DRY_RUN = true`, `RETENTION_DAYS = 30`, `MAX_MESSAGES_PER_RUN = 25`, empty approved-filter arrays, and the two label names created above. If the labels were named differently, change those two constants in the private project to the exact label names. Do not commit that edit.
4. Project settings → Script properties. Add the real identities here, not in the file:

   | Property | Shape | Required |
   | --- | --- | --- |
   | `APPROVED_SENDERS` | Comma-separated emails or domains | At least one of these two |
   | `APPROVED_LISTS` | Comma-separated list-id tokens (`Name <id>` is accepted; the token inside `<>` is used) | At least one of these two |
   | `DRY_RUN` | `true` until approval | Optional override of the constant |
   | `RETENTION_DAYS` | Integer 1–3650 | Optional |
   | `MAX_MESSAGES_PER_RUN` | Integer 1–500 | Optional |

   Entries must be plain emails, domains, or list ids. Search operators are rejected and the value is not echoed in the error.
5. Editor → Services (or the `+` next to Services) → Gmail API → identifier exactly `Gmail` → v1 → Add. If Google asks to enable the Gmail API on the script’s own Cloud project, the owner enables it there. Do not record the project number. This is the Advanced Gmail service, not the Apps Script API.
6. Choose `previewNewsletterRetention` in the function dropdown and Run. Google shows a consent screen. Complete it as the mailbox owner. `gmail.modify` is the narrowest scope that can trash, and Google’s consent text says the app can permanently delete mail. This template does not call the permanent-delete method. A later `installDailyTrigger` run may ask the owner to allow the script to run when they are not present. That consent is for this private project only.
7. Workspace admins sometimes block Apps Script or the Gmail API on the script’s default project. If the Services dialog or the first run says the API is disabled, the owner (or an admin) has to allow it. That is a hard stop until they do.

`previewNewsletterRetention` forces dry-run even if Script Property `DRY_RUN` is already `false`.

## 5. Dry-run in Apps Script, then stop for approval

Build a small test corpus the owner picks. Label only those messages `newsletters-retention` (Gmail UI, or `gmail_modify_message` with `add_labels` set to the retention label **id** and `message_id` set to an id the owner named). Among messages older than 30 days, include:

- one starred message
- one marked important, if the owner has one
- one snoozed conversation
- one with `newsletters-keep`
- one thread the owner has replied in
- one that should be eligible

Run `previewNewsletterRetention`. The execution log and the return value are the preview. `mutation_count` must be `0` and `mode` must be `dry_run`.

```text
mode, retention_days, max_messages_per_run
approved_sender_count, approved_list_count
candidates, truncated, snooze_scan
eligible_count, protected_count, out_of_scope_count
trashed_count, mutation_count, failed_count
reason_counts: starred, important, snoozed, explicit_keep_label, thread_has_user_reply
messages[]: message_id, thread_id, disposition, protection_reasons, scope_reasons, trash_verified
failures[]: message_id, operation, detail
```

`disposition` is `eligible`, `protected`, `out_of_scope`, or `failed`. In a dry-run, eligible rows have `trash_verified: false`. There is no `trashed` row.

Do not approve a preview when `truncated` is `true`, `snooze_scan` is `not_run`, or `failed_count` is not `0`. `snooze_scan: not_run` means the cap was filled before the snoozed query. Raise Script Property `MAX_MESSAGES_PER_RUN` (maximum 500) and preview again. Gmail does not promise oldest-first order, so a small cap can be a page of protected mail only.

The run refuses to start when both approved lists are empty, when a property is not a plain email, domain, or list id, or when either label is missing. Fix that in Script Properties or by creating the label. The error does not include the rejected address.

**Stop here.** Do not set `DRY_RUN` to `false`, do not run `runNewsletterRetention`, and do not run `installDailyTrigger` until the mailbox owner has read the eligible count and the per-message protection reasons and explicitly approved a live trash.

## 6. Bounded live run and Trash readback

After that approval:

1. Set Script Property `DRY_RUN` to `false`. Leave the constant in the file as `true` so a fresh paste does not by itself turn live mode on. The property overrides the constant.
2. Set Script Property `MAX_MESSAGES_PER_RUN` to a small bound that still covers the test corpus (for example `10`, and not more than the corpus the owner is willing to trash).
3. In the editor, run `runNewsletterRetention` once. Do not install the trigger yet.
4. Require `mode: live`, `stopped_early: false`, and `failed_count: 0`. `trashed_count` must equal `mutation_count`. Every trashed row has `trash_verified: true`. Eligible messages that were trashed are counted in `eligible_count` and shown as `disposition: trashed`.

Read the same ids back with `gsuite-mcp`. `gmail_get_message` with `format: minimal` still returns `label_ids` and does not ask for the body.

```json
{
  "account": "<account-label>",
  "message_id": "<trashed-message-id>",
  "format": "minimal"
}
```

Every trashed id’s `label_ids` must include `TRASH`. Every protected id from that same report must not include `TRASH`. A supporting count is `gmail_search` with `in:trash label:newsletters-retention`. Old mail stays old after it is trashed, so do not add `newer_than:` to that query. Id readback is the exact check. Search is only a cross-check.

If readback does not match, or the script threw, do not install the trigger. Go to [Disable and restore](#8-disable-the-trigger-and-restore-from-trash).

When readback matches, delete Script Property `MAX_MESSAGES_PER_RUN` so the daily job uses the constant `25`, or set it to the bound the owner wants (1–500). A backlog drains across days. Each run trashes at most that many newly eligible messages and then stops.

## 7. Install the daily trigger

Run `installDailyTrigger` from the editor after the live readback. It refuses while the effective mode is still dry-run.

The helper:

- Reuses the existing clock trigger on `runNewsletterRetention` when exactly one exists.
- Deletes extras when more than one exists, then keeps a single trigger.
- Creates one daily trigger at hour 3 in the project time zone when none exists.
- Reads the trigger list again and throws if the count is not 1.

The return value is `{ installed, reused, created, count, handler, mode }` with `count: 1` and `mode: live`. Run `listRetentionTriggers` to confirm `{ count: 1, duplicates: false }` without creating another trigger.

The same day’s editor run is the proof that trash works. The clock trigger is a later execution. After the first scheduled interval, confirm one completed `TIME_DRIVEN` run of `runNewsletterRetention`. With `features.apps_script` on, call `appsscript_list_executions` with `account` and `script_id`. Otherwise open the Apps Script project → Executions. `process_status` of `FAILED` is the execution failure, and Google emails the script owner. Do not claim the trigger has already fired on the day it is installed.

`installDailyTrigger` is safe to run again. It must not stack a second daily trigger.

## 8. Disable the trigger and restore from Trash

1. Run `removeTriggers`. It deletes only triggers whose handler is `runNewsletterRetention`, then throws if any remain. A second run returns `{ removed: 0, remaining: 0 }`.
2. Confirm `listRetentionTriggers` returns `count: 0`, and confirm the Triggers UI agrees.
3. Set Script Property `DRY_RUN` back to `true`.
4. For each message id to restore:

```json
{ "account": "<account-label>", "message_id": "<message-id>" }
```

That is `gmail_untrash`. Then `gmail_get_message` with `format: minimal` and confirm `TRASH` is absent.

5. If that message should survive a later live run, star it or apply `newsletters-keep` (Gmail UI, or `gmail_modify_message` with `add_labels` set to the keep label id). Untrash alone does not protect it.

The owner can also restore from the Gmail Trash UI. Either way, restoration has to happen before Gmail purges Trash.

## 9. Reapply

Doing the recipe again reuses what is already there.

| Object | How a second pass reuses it |
| --- | --- |
| Labels | `gmail_list_labels`; create only if the name is missing |
| Filters | `gmail_list_filters`; create only the missing narrow filter |
| Script | Paste an updated template into the **same** project. Script Properties stay. Run `previewNewsletterRetention` before the next live run. Set `DRY_RUN` to `true` first if the updated template should not trash yet. The property, not the constant, is the live switch |
| Trigger | `installDailyTrigger` dedupes. `removeTriggers` clears it |

There is still no Apps Script API call and no local scheduler.

## Failures

| Result | Meaning |
| --- | --- |
| `refusing to run: no approved sender or list filters` | Script Properties are empty and the arrays in the file are empty. The script will not search by label alone |
| `An APPROVED_SENDERS entry is not a plain email or domain` | Fix the property. The bad value is not included in the error |
| `retention label is missing` / `keep label is missing` | Create the label, or make the private constant match the label name |
| `Advanced Gmail service is not enabled` | Add the Gmail advanced service with identifier `Gmail` |
| `installDailyTrigger refused: effective mode is dry-run` | Approval is not recorded yet. Finish the preview and the bounded live run first |
| `expected 1 trigger, found N` | Run `installDailyTrigger` again, or `removeTriggers` if the schedule should be off |
| `another run holds the script lock` | A preview, live run, or trigger install is already in progress |
| `trash readback failed` or `stopped_early: true` | At least one id may or may not be in Trash. Do not install the trigger. Read those ids back, then restore if needed |
| `truncated: true` on a preview | The page is incomplete. Raise the cap and preview again before approval |
| Dry-run invariant error | The script counted a trash while dry-run was on. Do not turn live mode on. Treat the template copy as unsafe and remove any trigger |

A non-zero `failed_count` throws after the report is written to the execution log, so the trigger failure is visible. The exception text contains message ids and counts, not addresses or subjects.

## What this recipe will not do

- It will not add OAuth scopes to `gsuite-mcp` or call the Apps Script API.
- It will not permanently delete mail, trash a whole thread, or trash mail outside the retention label and the approved identities.
- It will not apply Workspace Admin retention or Vault expiry. Those can bypass recoverable Trash.
- It will not run a scheduler on the machine that hosts `gsuite-mcp`.
