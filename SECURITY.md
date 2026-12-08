# Security profile

<!-- deep-review-security-profile: hostile-public-service -->

This repository uses `hostile-public-service` as its review posture. The server exposes no public network endpoint; the label describes the trust boundaries around its data and capabilities, not its network topology.

Review tooling resolves a pull request's profile from its base commit. A pull request that introduces or changes this file is reviewed under the profile in its base; the new declaration applies to subsequent pull requests.

## In scope

- **Protected assets:** OAuth tokens for a real Google account. By default the server requests `openid`, `userinfo.email`, `gmail.modify`, `gmail.compose`, `gmail.labels`, `gmail.settings.basic`, `calendar`, `calendar.events`, `documents`, `drive`, `spreadsheets`, `presentations`, `forms.body`, `forms.responses.readonly`, `tasks`, `contacts`, and `webmasters`, and the operator's account data reachable through those scopes. Chat scopes (`chat.spaces.readonly`, `chat.spaces.create`, `chat.messages.readonly`, `chat.messages.create`, `chat.messages.reactions`, `chat.memberships.readonly`), the Meet scope `meetings.space.readonly`, and the Drive Activity scope `drive.activity.readonly` are requested only when `features.chat`, `features.meet`, or `features.drive_activity` is set in `config.json`. Apps Script scopes (`script.projects`, `script.processes`) are requested only when `features.apps_script` is set. Credential and token handling must protect those tokens and the account data the granted scopes can reach.
- **Untrusted content:** Anyone can send the operator email or a calendar invitation, share a Drive file, comment on a file, or place content in a Google Doc, Sheet, Slide, Form, Form response, Task, or Contact that these tools can read. Drive file metadata is untrusted content as well. Search Console site data these tools can read — sitemap entries, search queries, and inspected URLs — is untrusted content too. When `features.chat`, `features.meet`, or `features.drive_activity` is enabled, Chat messages, Meet conference records and transcripts, and Drive Activity entries are untrusted content too. When `features.apps_script` is enabled, Apps Script project source and execution records these tools can read are untrusted content too. That content is attacker-authored input.
- **Agent actions:** This MCP server exposes privileged capabilities to an agent whose context can contain that untrusted content. Instructions embedded in the content can influence calls to `gmail_send`, `gmail_draft`, `gmail_send_draft`, `drive_download`, and `gmail_download_attachment`. When Chat is enabled, the same boundary applies to `chat_send_message`. The same boundary applies to `searchconsole_submit_sitemap`. When Apps Script is enabled, the same boundary applies to `appsscript_provision_recipe`, which can create a project or overwrite one. An overwrite of a project that already has code or time-driven activity waits for `confirm_update_active`. Ordinary input validation alone does not address this prompt-injection boundary. Outward-facing or hard-to-reverse actions, including sending mail and changing calendar entries, warrant explicit review.
- **External code:** The repository is public and accepts external pull requests, so contributed code is within the review threat model.

The account-resolution path traversal reported in [#182](https://github.com/aliwatters/gsuite-mcp/issues/182), fixed by [#183](https://github.com/aliwatters/gsuite-mcp/pull/183) in v0.4.1, is a concrete example of a credential-boundary failure in scope.

## Out of scope

The local control plane retains a low-adversary assumption: operator-authored configuration and same-user processes are trusted, and a hostile local user is outside this profile. Externally supplied content remains untrusted when saved in operator-owned caches or files, and OAuth credentials stored there remain protected assets. Symlink, no-follow, TOCTOU, and path-identity guards over those operator-owned files, or signatures and attestation between the operator's own processes, need a reproduced failure to justify their cost. PCI, cardholder-data, and payment controls are also outside this profile.

## Mitigation standard

Every proposed mitigation should identify a reproduced failure, the trust boundary it protects, and why a smaller control is insufficient. Describing a change only as "defensive" or "hardening" does not establish its scope.
