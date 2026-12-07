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
| Internal | Only users in the same Cloud organization as the project. A Workspace user on another domain cannot consent. Use External for that user. |
| External, Testing | Only listed test users. Add the exact `NEW` address. An alias is not a substitute. |
| External, In production | Any Google account can attempt consent. An unverified-app warning may appear. |

While the app is External and **Testing**, open Test users → Add users and enter `NEW` exactly. The address must match the account that will consent, not a send-as alias.

This runbook does not publish the app or change publishing status. Whether to move to In production is [#209](https://github.com/aliwatters/gsuite-mcp/issues/209).

## 4. Authenticate, then read back the connected email

`gsuite-mcp auth` listens on the local OAuth callback (`http://localhost:<port>/oauth2callback`, port shown by `gsuite-mcp check`, default `38917`).

```bash
gsuite-mcp auth new-user@workspace.example
gsuite-mcp accounts
```

Sign in as `NEW`. The command sends `login_hint` for that address and shows the account chooser so you can leave the project-owner session. When consent finishes, gsuite-mcp reads the connected email from Google.

- If that email is `NEW`, credentials are saved only for `NEW`.
- If Google consented a different account, the command fails and names both addresses. **No credential file is written** for the other account, and the default account is not changed. Run `gsuite-mcp accounts` to confirm the saved address. A different address means the browser consented the wrong user; run `gsuite-mcp auth` again and choose `NEW`.

`gsuite-mcp accounts` is the check that the connected mailbox is the one you asked for. `valid` means the token could be used. It is not a send/receive test.

The first authenticated account is the one used when a tool call omits `account`. Adding another mailbox does not switch that default. The first time a second mailbox is saved, the previous default is recorded as `default_account` in `config.json` (other settings are left in place). `auth` does not point `default_account` at the new mailbox. Pass `account` on every call. To choose a different omitted-account mailbox later, set `default_account` to an authenticated email. If that pinned mailbox's credential file is removed, the alphabetically first remaining account is used.

A running MCP server may return `http://localhost:<port>/auth?account=NEW` when a tool has no credentials. That URL uses the same callback checks. Prefer `gsuite-mcp auth NEW` so the expected address is verified.

## 5. Missing test user: the 403 page often never comes back

Google's **Error 403: access_denied** page for a missing test user (or a similar audience block) usually **stays on the Google consent screen** and does not redirect to the localhost callback.

When that happens, `gsuite-mcp auth` only sees that no callback arrived. It waits, then times out. **That browser-only block is not detected automatically.** The timeout is not proof of a missing test user, an admin policy, or a cancelled consent. Fix the audience or test-user list in the Console (step 3), then run `gsuite-mcp auth NEW` again.

If Google does redirect to the callback, the terminal repeats the original `error` and `error_description` and classifies them only when those values distinguish the case:

| Callback evidence | What it means |
| --- | --- |
| `admin_policy_enforced`, or a description of an admin or Workspace policy | An administrator blocked the app. Ask them to trust the OAuth client ID. |
| `org_internal`, or a description that the app is being tested, is limited to test users, or has not completed verification | Audience or Testing-mode test users. Add the exact email, or switch an Internal client to External if the user is outside that organization. |
| A description that the user denied or cancelled | Consent was cancelled. No credentials were saved. |
| `access_denied` with an empty or unrecognized description | The cause is not distinguished. The original text is still printed. Do not treat it as an admin block. |

Tokens and the client secret are not written into that output. Publishing status is not changed.

## 6. Send, receive, and reply smoke test

Use only `NEW` and `OWNER`. Pass `--account` on every command. Do not omit it, and do not set `from` unless you mean a verified send-as alias (see [Aliases](#7-aliases-are-not-separate-accounts)).

Keep the four stages separate. A successful tool response is not delivery, a From header, or an SPF/DKIM/DMARC result.

### (a) API acceptance

```bash
gsuite-mcp call gmail_get_profile --account "new-user@workspace.example" --args '{}'
```

Acceptance is a JSON object whose `email_address` is exactly `NEW`. An error, or any other address, means stop. Do not send mail.

### (b) Recipient delivery

```bash
gsuite-mcp call gmail_send \
  --account "new-user@workspace.example" \
  --args '{"to":"owner@gmail.com","subject":"gsuite-mcp onboarding check","body":"onboarding check"}'
```

A result with `id` means Gmail accepted the send for the `NEW` mailbox. `sender_status` describes the From header stored on that sent message. Neither one means `OWNER` received it.

On the owner mailbox:

```bash
gsuite-mcp call gmail_search \
  --account "owner@gmail.com" \
  --args '{"query":"subject:\"gsuite-mcp onboarding check\" newer_than:1d","max_results":5}'
```

Delivery is a message in that result. An empty `messages` list means the send was accepted and not delivered. Do not record (a) as (b).

### (c) From and reply identity

Read the copy in the **recipient** mailbox, not the sender's Sent label:

```bash
gsuite-mcp call gmail_get \
  --account "owner@gmail.com" \
  --args '{"message_id":"MESSAGE_ID","format":"metadata","headers":"raw"}'
```

`headers.from` on that message must be `NEW` (or the one verified send-as you explicitly selected). `sender_status: confirmed` on the send result is only the sender-side receipt.

Reply from the owner, then back from the Workspace user. Pass `account` each time:

```bash
gsuite-mcp call gmail_reply \
  --account "owner@gmail.com" \
  --args '{"message_id":"MESSAGE_ID","body":"reply from owner"}'
```

Search `NEW` and confirm that reply arrived with From set to `OWNER`. Then:

```bash
gsuite-mcp call gmail_reply \
  --account "new-user@workspace.example" \
  --args '{"message_id":"REPLY_ID","body":"reply from workspace"}'
```

Search `OWNER` again and confirm that return message's From is `NEW`.

### (d) SPF, DKIM, and DMARC

On the same recipient `gmail_get` result (`headers=raw`), record three separate lines from `Authentication-Results`, `Received-SPF`, and `payload_headers`. The summary `headers` map includes `authentication-results`, `received-spf`, and `dkim-signature`.

- SPF: pass, fail, or absent (`received-spf`)
- DKIM: pass or fail is in `Authentication-Results`. `dkim-signature=present` only means a signature existed
- DMARC: pass, fail, none, or **absent**. DMARC is missing until a DMARC DNS record is published. Absence is not a pass

Do not collapse these into one "authentication passed" line.

## 7. Aliases are not separate accounts

A send-as alias is an identity on `NEW`, not another Workspace user and not another credential file. This runbook connects the account. Alias selection is [#242](https://github.com/aliwatters/gsuite-mcp/issues/242). Outbound From provenance is [#243](https://github.com/aliwatters/gsuite-mcp/issues/243). Omit `from` to use the account's default send-as. That does not change which account is selected when `account` is omitted.

## 8. Token lifetime and re-auth

Google's refresh-token rules are documented at [OAuth 2.0 token expiration](https://developers.google.com/identity/protocols/oauth2#expiration).

- An **External** app left in **Testing** gets refresh tokens that Google documents as expiring in 7 days. `gsuite-mcp accounts` shows `expired`. Re-run `gsuite-mcp auth NEW` and sign in as that same user.
- Publishing to In production removes that Testing-mode 7-day limit. This runbook does not publish the app or change publishing status. See [#209](https://github.com/aliwatters/gsuite-mcp/issues/209).
- An **Internal** app is not in that External Testing 7-day program. Revoke, password change, and inactivity can still require re-auth.
- Unexpected re-auth, including tokens that died sooner than 7 days, is [#208](https://github.com/aliwatters/gsuite-mcp/issues/208). The Testing-mode note in [GCP_SETUP.md](GCP_SETUP.md#2c-set-user-type) covers the refresh-token behavior fixed in v0.2.3.

`gsuite-mcp accounts` is the status check. Re-auth does not switch the default account.
