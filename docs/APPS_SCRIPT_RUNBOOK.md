# Google Apps Script runbook

Use this runbook to install a trusted Google Apps Script recipe and verify that
Google runs it on schedule. The recipe supplies the source, configuration,
required services, preview function, and live function. See the
[Gmail newsletter retention recipe](recipes/gmail-newsletter-retention.md) for a
worked example.

## Provision from gsuite-mcp

When `features.apps_script` is true, `appsscript_provision_recipe` creates a
private standalone project, uploads the recipe and `appsscript.json`, and reads
those files back. `account` is required and is never taken from the default
account. Pass `dry_run: true` before the write. Omitting `script_id` always
creates a new project. The tool does not search for an existing project by
title, does not call `scripts.run`, and does not install a trigger.

`scripts.run` needs an API executable deployment and a standard Cloud project
shared by the script and the calling OAuth client. That is more setup than the
editor handoff saves. The owner opens `editor_url`, runs the recipe preview,
approves it, and runs the trigger installer once. Google's time-driven trigger
runs the job. gsuite-mcp does not host the schedule.

1. In `config.json`, set `features.apps_script` to true. Enable the
   [Google Apps Script API](https://console.cloud.google.com/apis/library/script.googleapis.com)
   in the GCP project, and enable the per-account **Google Apps Script API**
   toggle at [Apps Script user settings](https://script.google.com/home/usersettings).
   Run `gsuite-mcp auth user@example.com` and restart the server. A 403 from
   these tools means one of those three steps is still missing.
2. Call `appsscript_provision_recipe` with `account` set to `user@example.com`
   and `recipe` set to `gmail-newsletter-retention`. Use the returned
   `script_id` (docs use `script-id-123`) on any retry. If readback fails, the
   error still includes `script_id` so the next call updates that project
   instead of creating another one.
3. Open the editor URL and confirm the Apps Script account. Set Script
   Properties in the project. Run `previewNewsletterRetention`. It is
   zero-mutation and reports per-rule counts. Stop until the owner approves
   that preview. Only then set `DRY_RUN` to false, run the live function once,
   and run `installDailyTrigger()` once.
4. After the first scheduled interval, call `appsscript_list_executions` with
   the same `account` and `script_id`, or open Apps Script **Executions**.
   Confirm one completed `TIME_DRIVEN` run. `process_status` of `FAILED` is the
   execution failure. To pause, run `removeTriggers()` in the editor or delete
   the trigger in the Triggers UI, then confirm the trigger count is 0.

A later call with the same `script_id` returns `action: "unchanged"` when the
files already match and does not write. Replacing differing files requires
`confirm_update_active` because execution history cannot rule out an installed
trigger. Check the project's Triggers page and pause any trigger before that
overwrite.

`appsscript_get_project` reads metadata, file hashes, and the manifest.
`include_source` adds the file text. Both inspection tools are read-only.

## Set up the project

Use these steps when `features.apps_script` is off, or when you paste the
source yourself.

1. Open [Apps Script](https://script.google.com/home) directly. Open the
   Google account menu in the top right and confirm the account that should own
   and run the script. Check the account again after switching accounts.
2. Under **My Projects**, look for the recipe's project. Open the existing
   project if you can verify its owner and purpose. Otherwise, create a **New
   project** if this is a first install. Give it a descriptive name. If an
   existing project has a live trigger, review and pause that trigger before
   changing the code it runs.
3. In **Editor**, open the recipe's file, usually `Code.gs`. Add the reviewed
   source and save. In **Project Settings**, confirm the time zone and enter
   any required **Script properties**. Keep account-specific values in the
   project and private records.
4. If the recipe needs an advanced Google service, select **+** next to
   **Services**, choose the named service and version, confirm the identifier,
   and select **Add**. For example, the Gmail API uses version `v1` and the
   identifier `Gmail`. On a standard Cloud project, enable the corresponding
   service API in that project when required.
   [Advanced Google services](https://developers.google.com/apps-script/guides/services/advanced)

## Preview and activate

1. Confirm the recipe's preview mode or dry-run setting. Choose its preview
   function from the **Editor** function menu and select **Run**. The account
   owner reviews the app identity and requested permissions before granting
   access. If an organization blocks the service or requested scopes, have its
   Workspace administrator review the restriction.
2. In **Executions**, open the latest run for that function. Verify that it
   completed, review the per-rule counts or effects, and resolve any errors.
   Share the summary with the owner and get approval before a live run or
   schedule activation.
3. Enable the recipe's live mode as documented and verify one manual run.
   Check the affected records or counts against the approved scope.
4. Open **Triggers**. Run the recipe's trigger installer if it provides one,
   or select **Add Trigger**, choose the live function and the **Time-driven**
   event source, then set the interval. Verify there is exactly one trigger for
   the intended function and schedule under the account that created it.
5. After the first scheduled interval, use **Executions** to confirm a completed
   time-driven run of the intended function. Record the project name, schedule
   and time zone, and verification result in private notes.
   [Installable triggers](https://developers.google.com/apps-script/guides/triggers/installable) ·
   [Execution logging](https://developers.google.com/apps-script/guides/logging)

To pause a recipe, open **Triggers** as its creator and remove the recipe's
trigger, or run the recipe's `removeTriggers()` function. Confirm the entry is
gone from **Triggers** while signed in as the trigger creator. Use
**Executions** or `appsscript_list_executions` to check past runs separately,
and follow the recipe's recovery instructions for any affected records. To
resume, repeat the preview and schedule checks.

## If the recipe uses the Apps Script API

`appsscript_provision_recipe` and `appsscript_list_executions` use the Apps
Script API to upload source and to list runs. They still do not call
`scripts.run`. Projects installed and run from the editor can use the default
Apps Script-managed Cloud project. API-based setup has additional requirements:

- Enable the **Google Apps Script API** in the calling application's Cloud
  project. In [Apps Script user settings](https://script.google.com/home/usersettings),
  confirm the intended account and enable **Google Apps Script API** for that
  account. Re-authenticate with `gsuite-mcp auth user@example.com` after
  `features.apps_script` is true. The requested scopes are `script.projects`
  and `script.processes`.
- In **Google Auth Platform → Audience**, check the OAuth user type and publishing
  status. If the app is **External** and in **Testing**, confirm the intended
  account is a test user. Grant only the scopes the recipe needs. Reauthorize the
  affected account if its required scopes change.
- A remote function call through `scripts.run` requires an API executable
  deployment and a shared standard Cloud project for the script and calling
  OAuth client. An editor-run recipe can create its own time-driven trigger
  using its documented setup function.
  [API access](https://developers.google.com/apps-script/api/how-tos/enable) ·
  [Remote execution requirements](https://developers.google.com/apps-script/api/how-tos/execute)
