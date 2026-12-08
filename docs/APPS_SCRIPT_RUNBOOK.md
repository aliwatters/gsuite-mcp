# Google Apps Script runbook

Use this runbook to install a trusted Google Apps Script recipe and verify that
Google runs it on schedule. The recipe supplies the source, configuration,
required services, preview function, and live function. See the
[Gmail newsletter retention recipe](recipes/gmail-newsletter-retention.md) for a
worked example.

## Set up the project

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
trigger. Confirm the entry is gone and follow the recipe's recovery instructions
for any affected records. To resume, repeat the preview and schedule checks.

## If the recipe uses the Apps Script API

Projects installed and run from the editor can use the default Apps
Script-managed Cloud project. API-based setup has additional requirements:

- Enable the **Google Apps Script API** in the calling application's Cloud
  project. In [Apps Script user settings](https://script.google.com/home/usersettings),
  confirm the intended account and enable **Google Apps Script API** for that
  account if it has approved the access.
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
