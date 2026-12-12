package gmail

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const defaultGmailHeaderDescription = "The curated headers map (returned whenever Gmail returns a message payload; format=minimal returns none) includes lowercase date/from/to/cc/bcc/subject/message-id/reply-to/sender/delivered-to/x-original-to/return-path/in-reply-to/references/list-unsubscribe/list-unsubscribe-post/list-id/auto-submitted/precedence/content-type/authentication-results/received-spf, plus dkim-signature=present when available. Gmail's full ordered raw header list (payload_headers), which preserves repeated headers like multiple Received lines, is only included when headers=\"raw\" — pass that for SPF/DKIM/ARC debugging."

const gmailHeaderModeDescription = "Header detail: summary (default) returns only the curated headers map above; raw additionally includes payload_headers, Gmail's full ordered raw MIME header list (every Received/ARC-Seal/DKIM-Signature/X-Gm-* header), preserving repeated headers. Use raw only when debugging SPF/DKIM/ARC — it can be very large on messages with long delivery chains (#199)."

const gmailMessagesHeaderModeDescription = "Header detail: summary (default) returns only the curated headers map above; triage compacts headers to from, to, subject, date, reply-to, and list-id and adds a parsed auth summary (spf, dkim, dmarc, dkim_domain) for high-volume metadata triage; raw additionally includes payload_headers, Gmail's full ordered raw MIME header list (every Received/ARC-Seal/DKIM-Signature/X-Gm-* header), preserving repeated headers. Use raw only when debugging SPF/DKIM/ARC — it can be very large on messages with long delivery chains (#199)."

const gmailAccountParamDescription = "Authenticated account label or email. Selects credentials and that mailbox's send-as settings. This is not the visible From address. Uses the default account when omitted."

const gmailFromParamDescription = "Optional From address. Must be this account's primary address or a send-as alias whose verification status is accepted. Display name and Reply-To are taken from that alias (Gmail Settings > Accounts > Send mail as) and cannot be set here. Omit to use the account default. Does not change the account default. A catch-all recipient is not authorized for outbound mail unless it is a verified send-as alias."

const gmailReplyFromParamDescription = "Optional From address. Must be this account's primary address or a send-as alias whose verification status is accepted. When from is omitted and inbound recipients (Delivered-To, To, and Cc) match exactly one accepted non-default alias, the reply uses that alias. When more than one accepted alias matches, including the default alias together with another alias, the reply is refused until from is set. Display name and Reply-To are taken from that alias and cannot be set here. Does not change the account default."

const gmailUpdateDraftFromParamDescription = "Optional From address. Must be this account's primary address or a send-as alias whose verification status is accepted. Display name and Reply-To are taken from that alias and cannot be set here. When omitted, the From already stored on the draft is preserved after it is re-validated against the send-as list (refused if no longer accepted); a draft with no stored From keeps the account default. Multipart drafts are refused before any write. Does not change the account default."

const outboundReceiptResultDescription = " Also returns account, operation, effective_sender (the stored Sender mailbox when present), effective_reply_to, alias_rewritten, and mismatch when Gmail rewrites or replaces the sender, delivery_status (accepted_by_api means the Gmail API accepted the write, not that a recipient inbox delivered the message), timestamp (RFC3339 UTC), readback_status (verified, failed, or skipped; a failed readback is logged and is never reported as verified), plus message_id, thread_id, and draft_id when that object exists. gmail_send_draft includes draft_id so the sent message can be correlated with the draft."

// simpleMessageTool defines a tool that takes only message_id + account parameters.
type simpleMessageTool struct {
	name    string
	desc    string
	handler func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

// registerSimpleMessageTools registers tools that only require message_id + account.
func registerSimpleMessageTools(s *mcp.Server, tools []simpleMessageTool) {
	for _, t := range tools {
		s.AddTool(common.NewTool(t.name,
			common.WithDescription(t.desc),
			common.WithString("message_id", common.Required(), common.Description("Gmail message ID")),
			common.WithAccountParam(),
		), common.Guard(t.handler))
	}
}

// newSpamTool creates the gmail_spam / gmail_not_spam tool definition.
func newSpamTool(name, desc string) *mcp.Tool {
	return common.NewTool(name,
		common.WithDescription(desc),
		common.WithString("message_id", common.Description("Single Gmail message ID (mutually exclusive with message_ids and thread_ids)")),
		common.WithArray("message_ids", common.Description("Gmail message IDs, applied with one batch call (max 1000; mutually exclusive with message_id and thread_ids)"), common.WithStringItems()),
		common.WithArray("thread_ids", common.Description("Gmail thread IDs, each modified in turn with per-thread results (max 100; mutually exclusive with message_id and message_ids)"), common.WithStringItems()),
		common.WithAccountParam(),
	)
}

// newGetMessageTool creates the gmail_get / gmail_get_message tool definition.
func newGetMessageTool(name, desc string) *mcp.Tool {
	return common.NewTool(name,
		common.WithDescription(desc),
		common.WithString("message_id", common.Required(), common.Description("Gmail message ID")),
		common.WithString("format", common.Description("Response format: full (default, includes body), metadata, minimal, raw (includes Gmail raw RFC822 base64url payload)")),
		common.WithString("body_format", common.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		common.WithString("headers", common.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	)
}

// RegisterTools registers all Gmail tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	registerCoreTools(s)
	registerManagementTools(s)
	registerExtendedTools(s)
}

// registerCoreTools registers Phase 1: Gmail Core tools (search, read, send, reply, draft, labels).
func registerCoreTools(s *mcp.Server) {
	// gmail_search - Search messages with query
	s.AddTool(common.NewTool("gmail_search",
		common.WithDescription("Search Gmail messages with query. Returns message IDs for use with gmail_get/gmail_get_messages."),
		common.WithString("query", common.Required(), common.Description("Gmail search query (e.g., 'is:unread', 'from:amazon newer_than:7d')")),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 20)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleGmailSearch))

	// gmail_get / gmail_get_message - Read single message
	s.AddTool(newGetMessageTool("gmail_get",
		"Get a single Gmail message by ID. Returns message metadata, body/raw content when requested by format, and a curated convenience headers map. "+defaultGmailHeaderDescription,
	), common.Guard(HandleGmailGetMessage))

	s.AddTool(newGetMessageTool("gmail_get_message",
		"Alias for gmail_get. Get a single Gmail message by ID.",
	), common.Guard(HandleGmailGetMessage))

	// gmail_get_messages - Read batch of messages
	s.AddTool(common.NewTool("gmail_get_messages",
		common.WithDescription("Get multiple Gmail messages by ID (max 25). Each message includes a curated convenience headers map (or compact triage headers + parsed auth when headers=\"triage\"). "+defaultGmailHeaderDescription),
		common.WithArray("message_ids", common.Required(), common.Description("Array of Gmail message IDs (max 25)")),
		common.WithString("format", common.Description("Response format: full (default, includes body), metadata, minimal")),
		common.WithString("body_format", common.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		common.WithString("headers", common.Enum("summary", "raw", "triage"), common.Description(gmailMessagesHeaderModeDescription)),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetMessages))

	// gmail_get_thread - Read full conversation
	s.AddTool(common.NewTool("gmail_get_thread",
		common.WithDescription("Get all messages in a Gmail thread/conversation. Each message includes a curated convenience headers map. "+defaultGmailHeaderDescription),
		common.WithString("thread_id", common.Required(), common.Description("Gmail thread ID")),
		common.WithString("format", common.Description("Response format: full (default, includes body), metadata, minimal")),
		common.WithString("body_format", common.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		common.WithString("headers", common.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetThread))

	// gmail_get_threads - Read a batch of conversations
	s.AddTool(common.NewTool("gmail_get_threads",
		common.WithDescription("Get multiple Gmail threads by ID (max 25). Each result has the same shape as gmail_get_thread (thread_id, messages, count). Threads are fetched concurrently and returned in request order. A failure includes the thread_id and does not discard threads that succeeded. Each message includes a curated convenience headers map. "+defaultGmailHeaderDescription),
		common.WithArray("thread_ids", common.Required(), common.Description("Array of Gmail thread IDs (max 25). Duplicates are ignored; order is the first occurrence of each ID."), common.WithStringItems()),
		common.WithString("format", common.Description("Response format: full (default, includes body), metadata, minimal")),
		common.WithString("body_format", common.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		common.WithString("headers", common.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetThreads))

	// gmail_send - Send new email
	s.AddTool(common.NewTool("gmail_send",
		common.WithDescription("Send a new email message. For replies, use gmail_reply instead. Optional from selects a verified send-as alias; account selects the authenticated mailbox. Display name and Reply-To come from that alias and are not separate arguments."+outboundReceiptResultDescription),
		common.WithString("to", common.Required(), common.Description("Recipient email address(es), comma-separated")),
		common.WithString("subject", common.Required(), common.Description("Email subject")),
		common.WithString("body", common.Required(), common.Description("Email body (plain text)")),
		common.WithString("cc", common.Description("CC recipients, comma-separated")),
		common.WithString("bcc", common.Description("BCC recipients, comma-separated")),
		common.WithString("from", common.Description(gmailFromParamDescription)),
		common.WithArray("attachments", common.Description("Optional local file paths to attach, for example [\"/abs/path/to/resume.pdf\"]. Total outgoing message must stay under about 25 MiB.")),
		common.WithString("account", common.Description(gmailAccountParamDescription)),
	), common.Guard(HandleGmailSend))

	// gmail_reply - Reply to an email
	s.AddTool(common.NewTool("gmail_reply",
		common.WithDescription("Reply to an existing email. Keeps the conversation in the same thread with proper headers. Optional from selects a verified send-as alias. When from is omitted and inbound recipients match exactly one accepted non-default alias, the reply uses that alias. When more than one accepted alias matches, including the default alias together with another alias, the reply is refused until from is set. account selects the authenticated mailbox, not the From address. Display name and Reply-To come from the alias settings."+outboundReceiptResultDescription),
		common.WithString("message_id", common.Required(), common.Description("ID of the message to reply to")),
		common.WithString("body", common.Required(), common.Description("Reply body (plain text)")),
		common.WithBoolean("reply_all", common.Description("Reply to all recipients (default: false)")),
		common.WithString("to", common.Description("Override recipient (default: reply to sender)")),
		common.WithString("cc", common.Description("Additional CC recipients")),
		common.WithString("from", common.Description(gmailReplyFromParamDescription)),
		common.WithArray("attachments", common.Description("Optional local file paths to attach, for example [\"/abs/path/to/resume.pdf\"]. Total outgoing message must stay under about 25 MiB.")),
		common.WithString("account", common.Description(gmailAccountParamDescription)),
	), common.Guard(HandleGmailReply))

	// gmail_forward - Forward an existing email
	s.AddTool(common.NewTool("gmail_forward",
		common.WithDescription("Forward an existing email as a new message in a new thread. Inline mode (default) prepends a forwarded-message header (and optional note) to the original text and HTML bodies and keeps inline images and attachments. as_attachment: true attaches the original verbatim as message/rfc822 instead. Malformed, oversized (25 MiB), deeply nested or unsupported-charset messages are refused before sending; retry those with as_attachment: true. Optional from selects a verified send-as alias; account selects the authenticated mailbox. Display name and Reply-To come from the alias settings. add_labels and archive_original update the original message only after the forward is sent; if that update fails, the result is still a success with a warning, and the forward must not be resent."+outboundReceiptResultDescription),
		common.WithString("message_id", common.Required(), common.Description("ID of the message to forward")),
		common.WithString("to", common.Required(), common.Description("Recipient email address(es), comma-separated")),
		common.WithString("cc", common.Description("CC recipients, comma-separated")),
		common.WithString("bcc", common.Description("BCC recipients, comma-separated")),
		common.WithString("note", common.Description("Optional note placed above the forwarded message (inline mode) or used as the message body (as_attachment mode)")),
		common.WithBoolean("as_attachment", common.Description("Attach the original message verbatim as message/rfc822 (forwarded-message.eml) instead of forwarding inline (default: false)")),
		common.WithString("from", common.Description(gmailFromParamDescription)),
		common.WithArray("add_labels", common.Description("Label IDs or exact label names to add to the original message after the forward is sent. Every label is validated before sending; an unknown or ambiguous name refuses the forward."), common.WithStringItems()),
		common.WithBoolean("archive_original", common.Description("Remove INBOX from the original message after the forward is sent (default: false)")),
		common.WithString("account", common.Description(gmailAccountParamDescription)),
	), common.Guard(HandleGmailForward))

	s.AddTool(common.NewTool("gmail_list_sent_audit",
		common.WithDescription("List outbound messages from one authenticated account's Gmail Sent mail using metadata only. Nothing is stored locally: each call reconstructs records from Gmail (source gmail_sent_metadata) and returns them without message bodies, attachments, raw MIME, or tokens. This is not a delivery report; Sent means Gmail stored the message there after API acceptance (delivery_status accepted_by_api on send). Filters: optional from or alias (one sender mailbox), optional message_id lookup, optional after and before calendar dates (YYYY-MM-DD, passed to Gmail list search as after:/before:YYYY/MM/DD), max_results (default 20, maximum 50), and page_token. account selects a single mailbox and uses the default account when omitted. To audit every configured account, call this tool once per account; it does not fan out. message_id cannot be combined with page_token. A message_id lookup applies after/before as UTC calendar bounds (after inclusive, before exclusive) because it reads one message instead of running a search. The result includes count, next_page_token, complete (true when Gmail returns no further list page), and source. Metadata reads that fail are logged and listed in errors; they are not dropped silently. Records contain account, message_id, thread_id, effective_from, effective_sender (the stored Sender mailbox when present), sender_header, reply_to, subject, timestamp, and to_count."),
		common.WithString("from", common.Description("Optional From mailbox filter (primary address or send-as alias). Not the authenticated account.")),
		common.WithString("alias", common.Description("Optional alias of the from filter. If both from and alias are set, they must be the same address.")),
		common.WithString("message_id", common.Description("Optional Gmail API message id. Returns that message's Sent metadata when it is in Sent and matches from, after, and before. Cannot be combined with page_token.")),
		common.WithString("after", common.Description("Optional start date YYYY-MM-DD. List calls pass it to Gmail as after:YYYY/MM/DD and do not apply a second date filter. message_id lookup treats it as an inclusive UTC calendar day.")),
		common.WithString("before", common.Description("Optional end date YYYY-MM-DD. List calls pass it to Gmail as before:YYYY/MM/DD and do not apply a second date filter. message_id lookup treats it as an exclusive UTC calendar day.")),
		common.WithNumber("max_results", common.Description("Maximum Sent messages to return (1-50, default 20). Ignored for message_id lookup.")),
		common.WithString("page_token", common.Description("Page token from a previous gmail_list_sent_audit response. Cannot be combined with message_id.")),
		common.WithString("account", common.Description(gmailAccountParamDescription+" One account per call; repeat the call for each configured mailbox.")),
	), common.Guard(HandleGmailListSentAudit))

	// gmail_draft - Create draft
	s.AddTool(common.NewTool("gmail_draft",
		common.WithDescription("Create a draft email. Optional from selects a verified send-as alias for the draft From header. account selects the authenticated mailbox. Display name and Reply-To come from the alias settings. Does not change the account default."+outboundReceiptResultDescription),
		common.WithString("to", common.Description("Recipient email address(es)")),
		common.WithString("subject", common.Description("Email subject")),
		common.WithString("body", common.Description("Email body (plain text)")),
		common.WithString("cc", common.Description("CC recipients")),
		common.WithString("bcc", common.Description("BCC recipients")),
		common.WithString("from", common.Description(gmailFromParamDescription)),
		common.WithString("thread_id", common.Description("Thread ID for reply drafts")),
		common.WithArray("attachments", common.Description("Optional local file paths to attach, for example [\"/abs/path/to/resume.pdf\"]. Total outgoing message must stay under about 25 MiB.")),
		common.WithString("account", common.Description(gmailAccountParamDescription)),
	), common.Guard(HandleGmailDraft))

	// gmail_list_labels - List all labels
	s.AddTool(common.NewTool("gmail_list_labels",
		common.WithDescription("List all Gmail labels for an account with message/thread counts."),
		common.WithAccountParam(),
	), common.Guard(HandleGmailListLabels))
}

// registerManagementTools registers Phase 2: Gmail Management tools (modify, trash, archive, star, etc.).
func registerManagementTools(s *mcp.Server) {
	// gmail_modify_message - Add/remove labels from a message
	s.AddTool(common.NewTool("gmail_modify_message",
		common.WithDescription("Modify Gmail message labels (archive, mark read/unread, star, trash). Refuses remove_labels SPAM combined with add_labels TRASH in one call: use gmail_not_spam first, then trash separately."),
		common.WithString("message_id", common.Required(), common.Description("Gmail message ID")),
		common.WithAccountParam(),
		common.WithArray("add_labels", common.Description("Label IDs or exact label names to add (e.g., STARRED, TRASH, or a user label name). Every label is validated before modifying; an unknown or ambiguous name refuses the call.")),
		common.WithArray("remove_labels", common.Description("Label IDs or exact label names to remove (e.g., UNREAD, INBOX, or a user label name). Every label is validated before modifying; an unknown or ambiguous name refuses the call.")),
	), common.Guard(HandleGmailModifyMessage))

	// gmail_batch_modify - Batch modify multiple messages
	s.AddTool(common.NewTool("gmail_batch_modify",
		common.WithDescription("Batch modify labels on multiple Gmail messages. Refuses remove_labels SPAM combined with add_labels TRASH in one call: use gmail_not_spam first, then trash separately."),
		common.WithAccountParam(),
		common.WithArray("message_ids", common.Required(), common.Description("List of Gmail message IDs")),
		common.WithArray("add_labels", common.Description("Label IDs or exact label names to add to all messages. Every label is validated before modifying; an unknown or ambiguous name refuses the call.")),
		common.WithArray("remove_labels", common.Description("Label IDs or exact label names to remove from all messages. Every label is validated before modifying; an unknown or ambiguous name refuses the call.")),
	), common.Guard(HandleGmailBatchModify))

	// Simple message-ID tools (table-driven)
	registerSimpleMessageTools(s, []simpleMessageTool{
		{"gmail_trash", "Move Gmail message to trash", HandleGmailTrash},
		{"gmail_archive", "Archive Gmail message (remove INBOX label)", HandleGmailArchive},
		{"gmail_mark_read", "Mark Gmail message as read (remove UNREAD label)", HandleGmailMarkRead},
		{"gmail_untrash", "Restore Gmail message from trash", HandleGmailUntrash},
		{"gmail_mark_unread", "Mark Gmail message as unread (add UNREAD label)", HandleGmailMarkUnread},
		{"gmail_star", "Star a Gmail message (add STARRED label)", HandleGmailStar},
		{"gmail_unstar", "Unstar a Gmail message (remove STARRED label)", HandleGmailUnstar},
	})

	// gmail_spam / gmail_not_spam - single message, message batch or thread batch
	s.AddTool(newSpamTool("gmail_spam",
		"Apply the SPAM label and remove INBOX (add SPAM / remove INBOX) on a message, a batch of messages or a batch of threads. Provide exactly one of message_id, message_ids or thread_ids."),
		common.Guard(HandleGmailSpam))
	s.AddTool(newSpamTool("gmail_not_spam",
		"Remove the SPAM label and add INBOX (remove SPAM / add INBOX) on a message, a batch of messages or a batch of threads. Provide exactly one of message_id, message_ids or thread_ids. To trash spam, call this first and trash in a separate call."),
		common.Guard(HandleGmailNotSpam))

	// gmail_batch_archive - Archive multiple messages
	s.AddTool(common.NewTool("gmail_batch_archive",
		common.WithDescription("Archive multiple Gmail messages"),
		common.WithAccountParam(),
		common.WithArray("message_ids", common.Required(), common.Description("List of Gmail message IDs")),
	), common.Guard(HandleGmailBatchArchive))

	// gmail_batch_trash - Trash multiple messages
	s.AddTool(common.NewTool("gmail_batch_trash",
		common.WithDescription("Move multiple Gmail messages to trash"),
		common.WithAccountParam(),
		common.WithArray("message_ids", common.Required(), common.Description("List of Gmail message IDs")),
	), common.Guard(HandleGmailBatchTrash))
}

// registerExtendedTools registers Phase 3: Gmail Extended tools (attachments, filters, labels, drafts, threads, settings).
func registerExtendedTools(s *mcp.Server) {
	// gmail_get_attachment - Download attachment
	s.AddTool(common.NewTool("gmail_get_attachment",
		common.WithDescription("Download attachment content by ID. Returns base64-encoded data."),
		common.WithString("message_id", common.Required(), common.Description("Gmail message ID containing the attachment")),
		common.WithString("attachment_id", common.Required(), common.Description("Attachment ID from gmail_list_attachments or a message payload. Gmail mints a new token on every read, but previously issued tokens stay valid.")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetAttachment))

	// gmail_list_attachments - List attachment metadata
	s.AddTool(common.NewTool("gmail_list_attachments",
		common.WithDescription("List downloadable attachments on a Gmail message, including part_id, attachment_id, filename, MIME type, and size. part_id is the stable handle; attachment_id is regenerated on every read (older tokens keep working)."),
		common.WithString("message_id", common.Required(), common.Description("Gmail message ID containing the attachment")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailListAttachments))

	// gmail_download_attachment - Save attachment to a local file
	s.AddTool(common.NewTool("gmail_download_attachment",
		common.WithDescription("Download a Gmail attachment and write it to a local file. Prefer part_id to select among multiple attachments. If the message has exactly one attachment, both selectors can be omitted."),
		common.WithString("message_id", common.Required(), common.Description("Gmail message ID containing the attachment")),
		common.WithString("attachment_id", common.Description("Attachment ID from gmail_list_attachments or a message payload. Regenerated on every read, so it is passed through to the Gmail API rather than matched locally; prefer part_id.")),
		common.WithString("part_id", common.Description("Part ID from gmail_list_attachments. The stable handle, and the preferred way to select among multiple attachments.")),
		common.WithString("output_path", common.Description("Optional local file path to write. Parent directories are created. If omitted, writes to a temporary gsuite-mcp-attachments directory.")),
		common.WithString("output_dir", common.Description("Optional local directory to write the sanitized attachment filename into. Mutually exclusive with output_path.")),
		common.WithBoolean("overwrite", common.Description("Replace an existing output file (default: false)")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailDownloadAttachment))

	// gmail_export - Archive messages as raw .eml files with a SHA-256 manifest
	s.AddTool(common.NewTool("gmail_export",
		common.WithDescription("Export Gmail messages as raw RFC 822 .eml files into a NEW private (0700) local directory: messages/<UTC YYYY>/<id>.eml (0600), a deterministic index.jsonl, and MANIFEST.json (SHA-256 and size of every file), published last and only when the export is complete. Returns a summary only (counts, bytes, date range, per-item errors); an incomplete export is reported as an error and leaves no MANIFEST.json. Provide at least one of query, message_ids or thread_ids; selectors are unioned and de-duplicated."),
		common.WithString("output_dir", common.Required(), common.Description("Absolute (or ~/) path of a directory to create. It must not already exist; its parent must exist.")),
		common.WithString("query", common.Description("Gmail search query; all result pages are exported (at most 50000 messages per export)")),
		common.WithArray("message_ids", common.Description("Gmail message IDs to export (max 10000). Always exported, even when in Spam or Trash."), common.WithStringItems()),
		common.WithArray("thread_ids", common.Description("Gmail thread IDs whose messages are exported (max 1000)"), common.WithStringItems()),
		common.WithBoolean("expand_threads", common.Description("Also export every message in the threads of query hits and message_ids (default: true)")),
		common.WithBoolean("include_spam_trash", common.Description("Include Spam and Trash messages found by query or thread expansion (default: false)")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailExport))

	// gmail_list_filters - List all filters
	s.AddTool(common.NewTool("gmail_list_filters",
		common.WithDescription("List all Gmail filters for an account"),
		common.WithAccountParam(),
	), common.Guard(HandleGmailListFilters))

	// gmail_create_filter - Create new filter
	s.AddTool(common.NewTool("gmail_create_filter",
		common.WithDescription("Create a new Gmail filter with criteria and actions"),
		common.WithString("from", common.Description("Match messages from this sender")),
		common.WithString("to", common.Description("Match messages to this recipient")),
		common.WithString("subject", common.Description("Match messages with this subject")),
		common.WithString("query", common.Description("Gmail search query to match")),
		common.WithBoolean("has_attachment", common.Description("Match messages with attachments")),
		common.WithArray("add_label_ids", common.Description("Label IDs or exact label names to add to matching messages. Every label is validated before creating the filter; an unknown or ambiguous name refuses the call.")),
		common.WithArray("remove_label_ids", common.Description("Label IDs or exact label names to remove from matching messages. Every label is validated before creating the filter; an unknown or ambiguous name refuses the call.")),
		common.WithString("forward", common.Description("Email address to forward matching messages to")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailCreateFilter))

	// gmail_delete_filter - Delete filter
	s.AddTool(common.NewTool("gmail_delete_filter",
		common.WithDescription("Delete a Gmail filter by ID"),
		common.WithString("filter_id", common.Required(), common.Description("Filter ID to delete")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailDeleteFilter))

	// gmail_create_label - Create new label
	s.AddTool(common.NewTool("gmail_create_label",
		common.WithDescription("Create a new Gmail label"),
		common.WithString("name", common.Required(), common.Description("Label name")),
		common.WithString("label_list_visibility", common.Description("Visibility: labelShow, labelShowIfUnread, labelHide")),
		common.WithString("message_list_visibility", common.Description("Visibility: show, hide")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailCreateLabel))

	// gmail_delete_label - Delete label
	s.AddTool(common.NewTool("gmail_delete_label",
		common.WithDescription("Delete a Gmail label by ID"),
		common.WithString("label_id", common.Required(), common.Description("Label ID to delete")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailDeleteLabel))

	// gmail_update_label - Update label
	s.AddTool(common.NewTool("gmail_update_label",
		common.WithDescription("Update a Gmail label (rename or change visibility)"),
		common.WithString("label_id", common.Required(), common.Description("Label ID to update")),
		common.WithString("name", common.Description("New label name")),
		common.WithString("label_list_visibility", common.Description("Visibility: labelShow, labelShowIfUnread, labelHide")),
		common.WithString("message_list_visibility", common.Description("Visibility: show, hide")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailUpdateLabel))

	// gmail_list_drafts - List all drafts
	s.AddTool(common.NewTool("gmail_list_drafts",
		common.WithDescription("List all draft messages"),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 20)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleGmailListDrafts))

	// gmail_get_draft - Get draft content
	s.AddTool(common.NewTool("gmail_get_draft",
		common.WithDescription("Get draft content by ID. Returns the draft's message with body content shaped by body_format, and a curated convenience headers map. "+defaultGmailHeaderDescription),
		common.WithString("draft_id", common.Required(), common.Description("Draft ID")),
		common.WithString("format", common.Description("Response format: full (default), metadata, minimal")),
		common.WithString("body_format", common.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		common.WithString("headers", common.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetDraft))

	// gmail_update_draft - Update draft
	s.AddTool(common.NewTool("gmail_update_draft",
		common.WithDescription("Replace the content of an existing plain-text draft. The draft is read first: multipart drafts and single-part attachment drafts are refused before any write so attachments and From headers are never silently dropped. The draft's thread is preserved: threadId, In-Reply-To, and References are carried forward, an omitted subject keeps the stored subject, and changing the subject of a reply draft is refused. Optional from selects a verified send-as alias; when from is omitted, the draft's stored From is re-validated against the primary address and accepted send-as aliases and kept, and the update is refused if that alias is no longer accepted. account selects the authenticated mailbox. Display name and Reply-To come from the alias settings. Returns requested_from, effective_from, sender_status, and from_source (explicit, existing_draft, or default)."+outboundReceiptResultDescription),
		common.WithString("draft_id", common.Required(), common.Description("Draft ID to update")),
		common.WithString("to", common.Description("Recipient email address(es)")),
		common.WithString("subject", common.Description("Email subject")),
		common.WithString("body", common.Description("Email body (plain text)")),
		common.WithString("cc", common.Description("CC recipients")),
		common.WithString("bcc", common.Description("BCC recipients")),
		common.WithString("from", common.Description(gmailUpdateDraftFromParamDescription)),
		common.WithAccountParam(),
	), common.Guard(HandleGmailUpdateDraft))

	// gmail_delete_draft - Delete draft
	s.AddTool(common.NewTool("gmail_delete_draft",
		common.WithDescription("Delete a draft"),
		common.WithString("draft_id", common.Required(), common.Description("Draft ID to delete")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailDeleteDraft))

	// gmail_send_draft - Send draft
	s.AddTool(common.NewTool("gmail_send_draft",
		common.WithDescription("Send an existing draft. Before sending, the draft's stored From header is re-validated: it must be this account's primary address or a send-as alias whose verification status is accepted. A From that is unknown, pending, unparseable, or cannot be checked blocks the send; it never falls back to the account default and never changes send-as settings. A draft without a stored From sends from the account default. Returns requested_from, effective_from, sender_status, and from_source (existing_draft or default)."+outboundReceiptResultDescription),
		common.WithString("draft_id", common.Required(), common.Description("Draft ID to send")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailSendDraft))

	// gmail_thread_archive - Archive thread
	s.AddTool(common.NewTool("gmail_thread_archive",
		common.WithDescription("Archive entire conversation (remove INBOX label from all messages)"),
		common.WithString("thread_id", common.Required(), common.Description("Thread ID to archive")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailThreadArchive))

	// gmail_thread_trash - Trash thread
	s.AddTool(common.NewTool("gmail_thread_trash",
		common.WithDescription("Move entire conversation to trash"),
		common.WithString("thread_id", common.Required(), common.Description("Thread ID to trash")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailThreadTrash))

	// gmail_thread_untrash - Restore thread from trash
	s.AddTool(common.NewTool("gmail_thread_untrash",
		common.WithDescription("Restore entire conversation from trash"),
		common.WithString("thread_id", common.Required(), common.Description("Thread ID to restore")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailThreadUntrash))

	// gmail_modify_thread - Modify thread labels
	s.AddTool(common.NewTool("gmail_modify_thread",
		common.WithDescription("Modify labels on entire conversation. Refuses remove_labels SPAM combined with add_labels TRASH in one call: use gmail_not_spam first, then trash separately."),
		common.WithString("thread_id", common.Required(), common.Description("Thread ID to modify")),
		common.WithArray("add_labels", common.Description("Label IDs or exact label names to add to all messages. Every label is validated before modifying; an unknown or ambiguous name refuses the call.")),
		common.WithArray("remove_labels", common.Description("Label IDs or exact label names to remove from all messages. Every label is validated before modifying; an unknown or ambiguous name refuses the call.")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailModifyThread))

	// === Send-As Aliases ===

	// gmail_list_send_as - List send-as aliases
	s.AddTool(common.NewTool("gmail_list_send_as",
		common.WithDescription("List all send-as aliases (alternate from addresses) for the account"),
		common.WithAccountParam(),
	), common.Guard(HandleGmailListSendAs))

	// gmail_get_send_as - Get send-as alias
	s.AddTool(common.NewTool("gmail_get_send_as",
		common.WithDescription("Get details of a specific send-as alias"),
		common.WithString("send_as_email", common.Required(), common.Description("The send-as email address")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetSendAs))

	// gmail_create_send_as - Create send-as alias
	s.AddTool(common.NewTool("gmail_create_send_as",
		common.WithDescription("Create a new send-as alias. For external addresses, SMTP configuration is required."),
		common.WithString("send_as_email", common.Required(), common.Description("The email address to send as")),
		common.WithString("display_name", common.Description("Display name for the alias")),
		common.WithString("reply_to_address", common.Description("Reply-to address (defaults to send-as address)")),
		common.WithString("signature", common.Description("HTML signature for this alias")),
		common.WithBoolean("is_default", common.Description("Set as default send-as alias")),
		common.WithString("smtp_host", common.Description("SMTP server hostname (for external addresses)")),
		common.WithNumber("smtp_port", common.Description("SMTP server port (for external addresses)")),
		common.WithString("smtp_username", common.Description("SMTP username (for external addresses)")),
		common.WithString("smtp_password", common.Description("SMTP password (for external addresses)")),
		common.WithString("smtp_security_mode", common.Description("SMTP security: none, ssl, starttls")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailCreateSendAs))

	// gmail_update_send_as - Update send-as alias
	s.AddTool(common.NewTool("gmail_update_send_as",
		common.WithDescription("Update an existing send-as alias (display name, signature, reply-to)"),
		common.WithString("send_as_email", common.Required(), common.Description("The send-as email address to update")),
		common.WithString("display_name", common.Description("New display name")),
		common.WithString("reply_to_address", common.Description("New reply-to address")),
		common.WithString("signature", common.Description("New HTML signature")),
		common.WithBoolean("is_default", common.Description("Set as default send-as alias")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailUpdateSendAs))

	// gmail_delete_send_as - Delete send-as alias
	s.AddTool(common.NewTool("gmail_delete_send_as",
		common.WithDescription("Delete a send-as alias. Cannot delete the primary address."),
		common.WithString("send_as_email", common.Required(), common.Description("The send-as email address to delete")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailDeleteSendAs))

	// gmail_verify_send_as - Verify send-as alias
	s.AddTool(common.NewTool("gmail_verify_send_as",
		common.WithDescription("Send verification email for a send-as alias. Required for external addresses."),
		common.WithString("send_as_email", common.Required(), common.Description("The send-as email address to verify")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailVerifySendAs))

	// === Delegates ===

	// gmail_list_delegates - List delegates
	s.AddTool(common.NewTool("gmail_list_delegates",
		common.WithDescription("List all delegates who have access to this account"),
		common.WithAccountParam(),
	), common.Guard(HandleGmailListDelegates))

	// gmail_create_delegate - Add delegate
	s.AddTool(common.NewTool("gmail_create_delegate",
		common.WithDescription("Add a delegate who can read, send, and delete messages on your behalf. Requires domain-wide delegation or same-domain accounts."),
		common.WithString("delegate_email", common.Required(), common.Description("Email address of the delegate to add")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailCreateDelegate))

	// gmail_delete_delegate - Remove delegate
	s.AddTool(common.NewTool("gmail_delete_delegate",
		common.WithDescription("Remove a delegate's access to this account"),
		common.WithString("delegate_email", common.Required(), common.Description("Email address of the delegate to remove")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailDeleteDelegate))

	// gmail_get_profile - Get account profile
	s.AddTool(common.NewTool("gmail_get_profile",
		common.WithDescription("Get email address, message count, and thread count for account"),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetProfile))

	// gmail_get_vacation - Get vacation settings
	s.AddTool(common.NewTool("gmail_get_vacation",
		common.WithDescription("Get vacation auto-reply settings"),
		common.WithAccountParam(),
	), common.Guard(HandleGmailGetVacation))

	// gmail_resolve_web_id - Resolve Gmail web-UI ID to API IDs
	s.AddTool(common.NewTool("gmail_resolve_web_id",
		common.WithDescription("Resolve a Gmail web-UI message/thread ID (from a browser URL) to Gmail API IDs. "+
			"Accepts a full Gmail URL (https://mail.google.com/mail/u/0/#inbox/FMfcg…) or a bare ID in any form: "+
			"FMfcg… (current), thread-f:<decimal> (legacy), msg-f:<decimal> (legacy), or an already-API hex ID. "+
			"FMfcg candidates are validated against the selected account before returning message_id and thread_id; "+
			"if validation fails, use gmail_search with subject, sender, or date terms."),
		common.WithString("id", common.Required(), common.Description(
			"Gmail web-UI ID or full Gmail URL. Examples: "+
				"\"FMfcgzQgLrxVJjTVKwvFRgbdLPFsxXfj\", "+
				"\"https://mail.google.com/mail/u/0/#inbox/FMfcgzQgLrxVJjTVKwvFRgbdLPFsxXfj\", "+
				"\"thread-f:1821570065795440641\", "+
				"\"msg-f:1821570065795440641\"",
		)),
		common.WithAccountParam(),
	), common.Guard(HandleGmailResolveWebID))

	// gmail_set_vacation - Set vacation settings
	s.AddTool(common.NewTool("gmail_set_vacation",
		common.WithDescription("Set vacation auto-reply settings"),
		common.WithBoolean("enabled", common.Description("Enable or disable auto-reply")),
		common.WithString("subject", common.Description("Auto-reply subject")),
		common.WithString("body", common.Description("Auto-reply body (plain text)")),
		common.WithString("body_html", common.Description("Auto-reply body (HTML)")),
		common.WithBoolean("restrict_to_contacts", common.Description("Only reply to contacts")),
		common.WithBoolean("restrict_to_domain", common.Description("Only reply to same domain")),
		common.WithNumber("start_time", common.Description("Start time (Unix timestamp in ms)")),
		common.WithNumber("end_time", common.Description("End time (Unix timestamp in ms)")),
		common.WithAccountParam(),
	), common.Guard(HandleGmailSetVacation))
}
