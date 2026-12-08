# Outbound provenance

Gmail outbound tools report who sent a message, from which authenticated mailbox, and what Gmail actually stored. That report is built when the tool runs. It is not written to SQLite, a local database, or any other on-disk store.

## What is not stored

`gmail_send`, `gmail_reply`, `gmail_forward`, `gmail_send_draft`, `gmail_draft`, and `gmail_update_draft` return a sender receipt in the tool result. `gmail_list_sent_audit` returns one page of reconstructed Sent records. Both exist only in that response.

This server does not keep a copy of outbound mail, recipients, subjects, or sender addresses after the call returns. It does not add a table, cache, or retention job for them. Gmail remains the system of record. To see older outbound mail, call `gmail_list_sent_audit` again. Gmail's own retention settings decide how long Sent mail stays available.

Receipts and audit records do not include message bodies, attachments, raw MIME, OAuth tokens, or API credentials. Logs record the operation, the authenticated account, object ids, and the error. They do not record bodies, raw MIME, attachments, or tokens. A sender-mismatch log can include the selected address and the address Gmail stored, because that difference is the failure being reported.

## API acceptance is not inbox delivery

`delivery_status` is `accepted_by_api` when Gmail's API accepts the send, reply, forward, or draft write. That means Gmail took the request. It does not mean a recipient mailbox accepted the message, that it left spam filtering, or that anyone read it.

Bounces, delays, and spam placement are outside this receipt. Sent mail later visible to `gmail_list_sent_audit` means Gmail filed the message in Sent. It is still not a delivery receipt.

Draft tools use the same `delivery_status` value. For `gmail_draft` and `gmail_update_draft` it means Gmail accepted the draft write. The draft has not been sent.

## Sender receipt

Existing fields stay in place: `id`, `thread_id`, `requested_from`, `effective_from`, `sender_status`, and `from_source`. The receipt adds:

| Field | Meaning |
| --- | --- |
| `account` | Authenticated mailbox the call used. This is the credential, not the visible From. |
| `operation` | `send`, `reply`, `forward`, `send_draft`, `draft_create`, or `draft_update`. |
| `effective_sender` | Mailbox from the stored RFC 5322 Sender header, when present and parseable. Gmail can store a distinct Sender when it sends on behalf of a From address. |
| `effective_reply_to` | Reply-To mailbox Gmail stored, when the metadata read contains one. Empty when the read did not return one. |
| `alias_rewritten` | True when Gmail normalized the selected address (case, dots in a gmail.com local part, or `googlemail.com`) or stored a different mailbox. |
| `mismatch` | Empty when the stored mailbox matches exactly. Otherwise a short explanation of the normalization or the replacement. |
| `delivery_status` | Always `accepted_by_api` on success. See above. |
| `timestamp` | When this process built the receipt, RFC3339 UTC. Not the recipient's delivery time. |
| `readback_status` | `verified` if the metadata read succeeded, `failed` if that read returned an error, `skipped` if it was not attempted. |
| `message_id` | Gmail message id when the call has one. |
| `draft_id` | Draft id for draft create/update. `gmail_send_draft` also returns the draft id that was sent, next to the new message id, so the draft and the sent message can be correlated. |
| `thread_id` | Unchanged. Still present on send results. |

`effective_from` is parsed from the message Gmail stored. It is not copied from the request.

`sender_status` distinguishes three outcomes:

- `confirmed` — the metadata read succeeded and the stored mailbox matches the selected sender. A normalization that is still the same mailbox stays `confirmed` and sets `alias_rewritten`.
- `unconfirmed` — a sender was selected but the stored metadata did not confirm it. This covers absent metadata, an unparseable From, and replacement with a different mailbox. A replacement sets `alias_rewritten` and explains the difference in `mismatch`.
- `unknown` — no sender was selected and the stored metadata had no mailbox.

`readback_status: verified` means the metadata request succeeded. It does not mean the sender matched. A failed read is logged and is returned as `readback_status: failed`. It is never returned as `verified`, and `sender_status` is not `confirmed` in that case.

`account` and `effective_from` are different on purpose. `account` is the mailbox whose credentials made the call. `effective_from` is the primary address or verified send-as alias Gmail stored. Two accounts do not share a receipt: each call resolves one account, and a send-as alias configured on one mailbox is not a sender for the other.

## `gmail_list_sent_audit`

The tool reads Gmail Sent metadata for a single authenticated account (`in:sent`). It does not fan out across accounts. To cover every configured mailbox, call it once per account with that account's `account` value. Omitting `account` uses the default account, same as other Gmail tools.

Optional filters:

- `from` or `alias` — one sender mailbox. If both are set they must be the same address.
- `message_id` — read that message instead of listing. It is included only when it is in Sent and matches the other filters. Do not combine it with `page_token`.
- `after` and `before` — calendar dates `YYYY-MM-DD`. A list call passes them to Gmail as `after:YYYY/MM/DD` and `before:YYYY/MM/DD`. The Gmail API interprets these dates as midnight Pacific Standard Time (PST). A `message_id` lookup applies the dates locally using the Date header or Gmail's internal date. `after` includes that UTC day and `before` excludes it. [Gmail API search date rules](https://developers.google.com/workspace/gmail/api/guides/filtering)
- `max_results` — default 20, maximum 50. Ignored for a `message_id` lookup.
- `page_token` — the `next_page_token` from the previous page.

Each record is `{account, message_id, thread_id, effective_from, effective_sender, sender_header, reply_to, subject, timestamp, to_count}`. `sender_header` is the stored From header with its display name, when available. `effective_sender` comes from the separate Sender header. `to_count` counts the mailboxes in the To header. `timestamp` is the message Date (or internal date) in RFC3339 UTC.

The response also includes:

- `count` — records reconstructed on this page
- `next_page_token` — empty when this is the last page
- `complete` — true when Gmail did not return another list page. For a `message_id` lookup it is always true
- `source` — `gmail_sent_metadata`

`complete` means there is no further list page. It does not mean every metadata read on the page succeeded. A message whose metadata read fails is omitted from `messages`, logged, and named in `errors`. The call still returns the records that could be built. A list or lookup that fails entirely is a tool error, not an empty success.

The audit result is not a second copy of Sent. The next call sees whatever Gmail still has.

For a list search, the sender mailbox cannot contain quotes, backslashes, whitespace, or control characters after parsing.
