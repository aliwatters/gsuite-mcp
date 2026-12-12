# Adding Another Workspace Account

Add a Google Workspace user to the OAuth client gsuite-mcp already uses. Do not create a second GCP project or a second OAuth client for that user.

Setup and diagnostics stay on the CLI: `gsuite-mcp check` and `gsuite-mcp accounts`. There is no MCP auth-status tool. After the account is connected, pass `account` on every tool call. The first-time project setup is [GCP_SETUP.md](GCP_SETUP.md).

Use two addresses you control:

- `NEW` — the Workspace user to add, for example `new-user@workspace.example`
- `OWNER` — an already authenticated mailbox you can read, for example `owner@gmail.com`

## 1. Identify the existing OAuth project

`gsuite-mcp check` prints the GCP project number without printing the client secret:

```text
OAuth client ID (project: 123456789012)
```

`gsuite-mcp check --json` includes the same value as `project_number`. Text mode prints the project line even when no mailbox is authenticated yet.

Open Google Cloud Console **as the project owner** (the account that administers this project) and select that project:

- [Google Auth Platform → Audience](https://console.cloud.google.com/auth/audience)
- [Credentials](https://console.cloud.google.com/apis/credentials)

Do not paste `client_secret.json`, files under `credentials/`, access tokens, or refresh tokens into a shell log, issue, or chat. The project number is not the client secret. You do not need to open `client_secret.json` for this step.

## 2. Project-owner login is not the Workspace user

These are different Google accounts:

| Login | Used for |
| --- | --- |
| GCP project owner | Cloud Console: read the audience, add test users, confirm APIs. Often the person who created the OAuth client. |
| Target Workspace user (`NEW`) | The mailbox gsuite-mcp should call. This is the address you pass to `gsuite-mcp auth`. |

Signing into the Console as `NEW` does not add `NEW` as a test user. Adding `NEW` as a test user does not authenticate gsuite-mcp. A browser already signed in as the project owner will try to consent as the owner unless you switch accounts.

## 3. Check audience, then add the exact test user

On [Audience](https://console.cloud.google.com/auth/audience), still signed in as the project owner:

| Audience | Who can consent |
| --- | --- |
| Internal | Only members of the project's Cloud organization can consent. Check organization membership, including any secondary domains, before considering an External audience. |
| External, Testing | Only listed test users. Add the exact `NEW` address. An alias is not a substitute. |
| External, In production | Any Google account can attempt consent. An unverified-app warning may appear. |

While the app is External and **Testing**, open Test users → Add users and enter `NEW` exactly. The address must match the account that will consent, not a send-as alias.

This runbook does not publish the app or change publishing status. Whether to move to In production is [#209](https://github.com/aliwatters/gsuite-mcp/issues/209).

## 4. Authenticate, then read back the connected email

If the MCP server is running, open the authentication URL from its missing-credentials error. It has the form `http://localhost:<port>/auth?account=NEW`, with the exact target email in `account`. The server checks the consenting address before saving the grant.

If the MCP server is stopped, use the CLI to start the local callback. The port appears in `gsuite-mcp check` and defaults to `38917`. The CLI can take over the port by stopping an existing gsuite-mcp process, so use the server's URL when it is available.

```bash
gsuite-mcp auth new-user@workspace.example
```

Sign in as `NEW`. Both flows send `login_hint` for that address. Use Google's account switcher if a different account is displayed. When consent finishes, gsuite-mcp reads the connected email from Google.

- If that email is `NEW`, credentials are saved only for `NEW`.
- If Google consented a different account, gsuite-mcp fails and names both addresses. **No credential file is written** for the other account, and the default account is not changed. Restart the same flow and choose `NEW`.

`gsuite-mcp accounts` is the check that the connected mailbox is the one you asked for. `valid` means the token could be used. It is not a send/receive test.

When a tool call omits `account`, it uses the mailbox pinned by `default_account` in `config.json`. Without a usable pin, it uses the alphabetically first saved mailbox. Adding another mailbox preserves the current default. If the pin is missing or its credential file was removed, onboarding pins the current fallback before saving the new mailbox. To choose a different default, set `default_account` to an authenticated email. Pass `account` on every onboarding call.

## 5. Missing test user: the 403 page often never comes back

Google's **Error 403: access_denied** page for a missing test user (or a similar audience block) usually **stays on the Google consent screen** and does not redirect to the localhost callback.

When that happens, the CLI waits for a callback and eventually times out. **That browser-only block is not detected automatically.** A timeout alone gives no diagnosis. Check the audience and test-user list in the Console (step 3), then restart the flow from step 4.

If Google does redirect to the callback, the terminal repeats the original `error` and `error_description` and classifies them only when those values distinguish the case:

| Callback evidence | What it means |
| --- | --- |
| `admin_policy_enforced`, or a description that explicitly identifies an admin restriction | Workspace policy blocked the request. Ask your administrator to review the OAuth client ID and the requested services, or see [section 9](#9-handling-admin_policy_enforced-and-per-account-service-profiles) to authenticate with a reduced service list or mark the account blocked. |
| `org_internal`, or a description that the app is being tested, is limited to test users, or has not completed verification | Audience or Testing-mode test users. Add the exact email, or switch an Internal client to External if the user is outside that organization. |
| A description that the user denied or cancelled | Consent was cancelled. No credentials were saved. |
| `access_denied` with an empty or unrecognized description | The cause is not distinguished. The original text is still printed. Do not treat it as an admin block. |

Tokens and the client secret are not written into that output. Publishing status is not changed.

## 6. Send, receive, and reply smoke test

Use only `NEW` and `OWNER`. Pass `--account` on every call using the spelling shown by `gsuite-mcp accounts`. Set `from` to the sender's primary address so a default send-as or a reply alias cannot change the identity under test.

Keep the four stages separate. A successful tool response is not delivery, a From header, or an SPF/DKIM/DMARC result.

### (a) API acceptance

```bash
gsuite-mcp call gmail_get_profile --account "new-user@workspace.example" --args '{}'
```

Acceptance is a JSON object whose `email_address` matches `NEW`, ignoring case. Stop before sending mail if the call fails or returns another mailbox.

### (b) Recipient delivery

```bash
gsuite-mcp call gmail_send \
  --account "new-user@workspace.example" \
  --args '{"from":"new-user@workspace.example","to":"owner@gmail.com","subject":"gsuite-mcp onboarding OnboardingR4D82","body":"onboarding check"}'
```

A result with `id` means Gmail accepted the send for the `NEW` mailbox. `sender_status` describes the From header stored on that sent message. Neither one means `OWNER` received it.

Replace `OnboardingR4D82` with a fresh marker for every attempt. Search the owner's inbox for that same marker and the intended sender and recipient:

```bash
gsuite-mcp call gmail_search \
  --account "owner@gmail.com" \
  --args '{"query":"in:inbox from:new-user@workspace.example to:owner@gmail.com subject:OnboardingR4D82","max_results":5}'
```

A matching recipient message ID confirms inbox delivery for this run. An empty result leaves delivery unconfirmed. Allow time for delivery, then retry the search. Check Spam and filters separately if the message stays out of the inbox.

### (c) From and reply identity

Read the copy in the **recipient** mailbox, not the sender's Sent label:

```bash
gsuite-mcp call gmail_get \
  --account "owner@gmail.com" \
  --args '{"message_id":"MESSAGE_ID","format":"metadata","headers":"raw"}'
```

The address in `headers.from` must match `NEW`, and `headers.to` must include `OWNER`. Check both before replying. `sender_status: confirmed` on the send result describes the sender's copy.

Reply from the owner, then back from the Workspace user. Pass `account` each time:

```bash
gsuite-mcp call gmail_reply \
  --account "owner@gmail.com" \
  --args '{"from":"owner@gmail.com","message_id":"MESSAGE_ID","body":"reply from owner"}'
```

Search `NEW` using the same marker with the sender and recipient swapped. Read the resulting message and confirm From is `OWNER` and To includes `NEW` before using its ID:

```bash
gsuite-mcp call gmail_reply \
  --account "new-user@workspace.example" \
  --args '{"from":"new-user@workspace.example","message_id":"REPLY_ID","body":"reply from workspace"}'
```

Search `OWNER` again. Read the new, distinct message ID to confirm the From address is `NEW` and the To address includes `OWNER`.

### (d) SPF, DKIM, and DMARC

On the same recipient `gmail_get` result (`headers=raw`), find the receiving provider's `Authentication-Results` in `payload_headers`. Use the recipient's own result if several mail servers added headers. Record three separate results for this message:

- SPF records the reported `spf=` result. The receiver's `Received-SPF` can also report this result. Record it as absent if the receiver reported neither.
- DKIM records the reported `dkim=` result for the sending domain, or absent. `dkim-signature=present` means a signature existed.
- DMARC records the reported `dmarc=` result, such as pass, fail, or none. Record it as absent if the receiver omitted it. An omitted result does not establish whether a DNS policy exists, including one inherited from the organizational domain.

Do not collapse these into one "authentication passed" line.

## 7. Aliases are not separate accounts

A send-as alias is an identity on `NEW` and uses that mailbox's credentials. Alias selection is [#242](https://github.com/aliwatters/gsuite-mcp/issues/242). Outbound From provenance is [#243](https://github.com/aliwatters/gsuite-mcp/issues/243). With `from` omitted, a new message uses the mailbox's default send-as. A reply can select the verified alias that received the original message. The `account` parameter still selects the mailbox.

## 8. Token lifetime and re-auth

Google's refresh-token rules are documented at [OAuth 2.0 token expiration](https://developers.google.com/identity/protocols/oauth2#expiration).

- An **External** app left in **Testing** gets refresh tokens that Google documents as expiring in 7 days. `gsuite-mcp accounts` shows `expired`. Follow step 4 and sign in as that same user.
- Publishing to In production removes that Testing-mode 7-day limit. This runbook does not publish the app or change publishing status. See [#209](https://github.com/aliwatters/gsuite-mcp/issues/209).
- An **Internal** app is not in that External Testing 7-day program. Revoke, password change, and inactivity can still require re-auth.
- Unexpected re-auth, including tokens that died sooner than 7 days, is [#208](https://github.com/aliwatters/gsuite-mcp/issues/208). The Testing-mode note in [GCP_SETUP.md](GCP_SETUP.md#2c-set-user-type) covers the refresh-token behavior fixed in v0.2.3.

`gsuite-mcp accounts` is the status check. Re-auth does not switch the default account.

## 9. Handling `admin_policy_enforced` and per-account service profiles

Some Google Workspace administrators block third-party access to specific APIs (most commonly Gmail) while still permitting others such as Calendar, Tasks, or Drive. When Google returns `Error 400: admin_policy_enforced`, you can either request consent for an allowed subset of services or mark the account blocked so `gsuite-mcp check` and MCP tool calls skip it cleanly.

### Authenticate with a reduced service profile

Use `--services` (allowlist) or `--exclude-services` (denylist) with `gsuite-mcp auth`:

```bash
# Request only Calendar, Tasks, and Drive scopes for this account
gsuite-mcp auth student@university.example --services calendar,tasks,drive

# Or include all globally enabled services except Gmail
gsuite-mcp auth alice@example.com --exclude-services gmail
```

When consent succeeds, `gsuite-mcp` requests only the OAuth scopes required for those services (base `identity` scopes are always included implicitly) and writes the profile into `~/.config/gsuite-mcp/config.json` (mode `0600`). Valid service keys are `gmail`, `calendar`, `docs`, `tasks`, `drive`, `sheets`, `slides`, `forms`, `contacts`, and `searchconsole` (plus opt-in feature keys `chat`, `meet`, `driveactivity`, and `appsscript` when enabled).

### Mark an account blocked or unblock it later

If an organization blocks all OAuth access, mark the account `blocked` so diagnostics and background checks skip it without failing:

```bash
gsuite-mcp accounts block student@university.example --reason "Error 400: admin_policy_enforced"
```

Later, clear the block either with `accounts unblock` or directly during partial-service re-authentication:

```bash
gsuite-mcp accounts unblock student@university.example
# Or unblock and save a narrower service allowlist in one command:
gsuite-mcp auth student@university.example --services calendar,tasks --unblock
```

### Config file format

Per-account profiles live under `"accounts"` in `~/.config/gsuite-mcp/config.json` (mode `0600`), keyed by lowercase email address:

```json
{
  "default_account": "alice@example.com",
  "accounts": {
    "student@university.example": {
      "status": "blocked",
      "reason": "Error 400: admin_policy_enforced"
    },
    "team@workspace.example": {
      "services": ["calendar", "drive", "docs"]
    },
    "alice@example.com": {
      "exclude_services": ["searchconsole"]
    }
  }
}
```

- `status` accepts `"active"` (default), `"blocked"`, or `"disabled"`.
- `services` and `exclude_services` are mutually exclusive for the same account.
- Accounts omitted from `"accounts"` stay `"active"` with all globally enabled services.

### Runtime and CLI behavior

- `gsuite-mcp accounts` (and `--json`) reports `blocked` / `disabled` accounts with their `reason` and effective services without attempting OAuth token refreshes.
- `gsuite-mcp check` skips token refresh and API probes for `blocked` / `disabled` accounts, probes only enabled services for subset-scoped `active` accounts, and exits `0` when all `active` accounts pass.
- Default account selection skips `blocked` and `disabled` accounts.
- MCP tool calls targeting a `blocked`/`disabled` account or a disabled service fail fast before token refresh with the configured reason or enabled services list.
