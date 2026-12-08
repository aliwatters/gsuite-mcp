package gmail

import (
	"context"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const defaultGmailHeaderDescription = "The curated headers map (returned whenever Gmail returns a message payload; format=minimal returns none) includes lowercase date/from/to/cc/bcc/subject/message-id/reply-to/sender/delivered-to/x-original-to/return-path/in-reply-to/references/list-unsubscribe/list-unsubscribe-post/list-id/auto-submitted/precedence/content-type/authentication-results/received-spf, plus dkim-signature=present when available. Gmail's full ordered raw header list (payload_headers), which preserves repeated headers like multiple Received lines, is only included when headers=\"raw\" — pass that for SPF/DKIM/ARC debugging."

const gmailHeaderModeDescription = "Header detail: summary (default) returns only the curated headers map above; raw additionally includes payload_headers, Gmail's full ordered raw MIME header list (every Received/ARC-Seal/DKIM-Signature/X-Gm-* header), preserving repeated headers. Use raw only when debugging SPF/DKIM/ARC — it can be very large on messages with long delivery chains (#199)."

const gmailAccountParamDescription = "Authenticated account label or email. Selects credentials and that mailbox's send-as settings. This is not the visible From address. Uses the default account when omitted."

const gmailFromParamDescription = "Optional From address. Must be this account's primary address or a send-as alias whose verification status is accepted. Display name and Reply-To are taken from that alias (Gmail Settings > Accounts > Send mail as) and cannot be set here. Omit to use the account default. Does not change the account default. A catch-all recipient is not authorized for outbound mail unless it is a verified send-as alias."

const gmailReplyFromParamDescription = "Optional From address. Must be this account's primary address or a send-as alias whose verification status is accepted. When from is omitted and inbound recipients (Delivered-To, To, and Cc) match exactly one accepted non-default alias, the reply uses that alias. When more than one accepted alias matches, including the default alias together with another alias, the reply is refused until from is set. Display name and Reply-To are taken from that alias and cannot be set here. Does not change the account default."

const gmailUpdateDraftFromParamDescription = "Optional From address. Must be this account's primary address or a send-as alias whose verification status is accepted. Display name and Reply-To are taken from that alias and cannot be set here. When omitted, the From already stored on the draft is preserved after it is re-validated against the send-as list (refused if no longer accepted); a draft with no stored From keeps the account default. Multipart drafts are refused before any write. Does not change the account default."

const outboundReceiptResultDescription = " Also returns account, operation, effective_sender (the stored Sender mailbox when present), effective_reply_to, alias_rewritten, and mismatch when Gmail rewrites or replaces the sender, delivery_status (accepted_by_api means the Gmail API accepted the write, not that a recipient inbox delivered the message), timestamp (RFC3339 UTC), readback_status (verified, failed, or skipped; a failed readback is logged and is never reported as verified), plus message_id, thread_id, and draft_id when that object exists. gmail_send_draft includes draft_id so the sent message can be correlated with the draft."

// simpleMessageTool defines a tool that takes only message_id + account parameters.
type simpleMessageTool struct {
	name    string
	desc    string
	handler func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
}

// registerSimpleMessageTools registers tools that only require message_id + account.
func registerSimpleMessageTools(s *server.MCPServer, tools []simpleMessageTool) {
	for _, t := range tools {
		s.AddTool(mcp.NewTool(t.name,
			mcp.WithDescription(t.desc),
			mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID")),
			common.WithAccountParam(),
		), t.handler)
	}
}

// newSpamTool creates the gmail_spam / gmail_not_spam tool definition.
func newSpamTool(name, desc string) mcp.Tool {
	return mcp.NewTool(name,
		mcp.WithDescription(desc),
		mcp.WithString("message_id", mcp.Description("Single Gmail message ID (mutually exclusive with message_ids and thread_ids)")),
		mcp.WithArray("message_ids", mcp.Description("Gmail message IDs, applied with one batch call (max 1000; mutually exclusive with message_id and thread_ids)"), mcp.WithStringItems()),
		mcp.WithArray("thread_ids", mcp.Description("Gmail thread IDs, each modified in turn with per-thread results (max 100; mutually exclusive with message_id and message_ids)"), mcp.WithStringItems()),
		common.WithAccountParam(),
	)
}

// newGetMessageTool creates the gmail_get / gmail_get_message tool definition.
func newGetMessageTool(name, desc string) mcp.Tool {
	return mcp.NewTool(name,
		mcp.WithDescription(desc),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID")),
		mcp.WithString("format", mcp.Description("Response format: full (default, includes body), metadata, minimal, raw (includes Gmail raw RFC822 base64url payload)")),
		mcp.WithString("body_format", mcp.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		mcp.WithString("headers", mcp.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	)
}

// RegisterTools registers all Gmail tools with the MCP server.
func RegisterTools(s *server.MCPServer) {
	registerCoreTools(s)
	registerManagementTools(s)
	registerExtendedTools(s)
}

// registerCoreTools registers Phase 1: Gmail Core tools (search, read, send, reply, draft, labels).
func registerCoreTools(s *server.MCPServer) {
	// gmail_search - Search messages with query
	s.AddTool(mcp.NewTool("gmail_search",
		mcp.WithDescription("Search Gmail messages with query. Returns message IDs for use with gmail_get/gmail_get_messages."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Gmail search query (e.g., 'is:unread', 'from:amazon newer_than:7d')")),
		mcp.WithNumber("max_results", mcp.Description("Maximum results to return (1-100, default 20)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), HandleGmailSearch)

	// gmail_get / gmail_get_message - Read single message
	s.AddTool(newGetMessageTool("gmail_get",
		"Get a single Gmail message by ID. Returns message metadata, body/raw content when requested by format, and a curated convenience headers map. "+defaultGmailHeaderDescription,
	), HandleGmailGetMessage)

	s.AddTool(newGetMessageTool("gmail_get_message",
		"Alias for gmail_get. Get a single Gmail message by ID.",
	), HandleGmailGetMessage)

	// gmail_get_messages - Read batch of messages
	s.AddTool(mcp.NewTool("gmail_get_messages",
		mcp.WithDescription("Get multiple Gmail messages by ID (max 25). Each message includes a curated convenience headers map. "+defaultGmailHeaderDescription),
		mcp.WithArray("message_ids", mcp.Required(), mcp.Description("Array of Gmail message IDs (max 25)")),
		mcp.WithString("format", mcp.Description("Response format: full (default, includes body), metadata, minimal")),
		mcp.WithString("body_format", mcp.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		mcp.WithString("headers", mcp.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	), HandleGmailGetMessages)

	// gmail_get_thread - Read full conversation
	s.AddTool(mcp.NewTool("gmail_get_thread",
		mcp.WithDescription("Get all messages in a Gmail thread/conversation. Each message includes a curated convenience headers map. "+defaultGmailHeaderDescription),
		mcp.WithString("thread_id", mcp.Required(), mcp.Description("Gmail thread ID")),
		mcp.WithString("format", mcp.Description("Response format: full (default, includes body), metadata, minimal")),
		mcp.WithString("body_format", mcp.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		mcp.WithString("headers", mcp.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	), HandleGmailGetThread)

	// gmail_get_threads - Read a batch of conversations
	s.AddTool(mcp.NewTool("gmail_get_threads",
		mcp.WithDescription("Get multiple Gmail threads by ID (max 25). Each result has the same shape as gmail_get_thread (thread_id, messages, count). Threads are fetched concurrently and returned in request order. A failure includes the thread_id and does not discard threads that succeeded. Each message includes a curated convenience headers map. "+defaultGmailHeaderDescription),
		mcp.WithArray("thread_ids", mcp.Required(), mcp.Description("Array of Gmail thread IDs (max 25). Duplicates are ignored; order is the first occurrence of each ID."), mcp.WithStringItems()),
		mcp.WithString("format", mcp.Description("Response format: full (default, includes body), metadata, minimal")),
		mcp.WithString("body_format", mcp.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		mcp.WithString("headers", mcp.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	), HandleGmailGetThreads)

	// gmail_send - Send new email
	s.AddTool(mcp.NewTool("gmail_send",
		mcp.WithDescription("Send a new email message. For replies, use gmail_reply instead. Optional from selects a verified send-as alias; account selects the authenticated mailbox. Display name and Reply-To come from that alias and are not separate arguments."+outboundReceiptResultDescription),
		mcp.WithString("to", mcp.Required(), mcp.Description("Recipient email address(es), comma-separated")),
		mcp.WithString("subject", mcp.Required(), mcp.Description("Email subject")),
		mcp.WithString("body", mcp.Required(), mcp.Description("Email body (plain text)")),
		mcp.WithString("cc", mcp.Description("CC recipients, comma-separated")),
		mcp.WithString("bcc", mcp.Description("BCC recipients, comma-separated")),
		mcp.WithString("from", mcp.Description(gmailFromParamDescription)),
		mcp.WithArray("attachments", mcp.Description("Optional local file paths to attach, for example [\"/abs/path/to/resume.pdf\"]. Total outgoing message must stay under about 25 MiB.")),
		mcp.WithString("account", mcp.Description(gmailAccountParamDescription)),
	), HandleGmailSend)

	// gmail_reply - Reply to an email
	s.AddTool(mcp.NewTool("gmail_reply",
		mcp.WithDescription("Reply to an existing email. Keeps the conversation in the same thread with proper headers. Optional from selects a verified send-as alias. When from is omitted and inbound recipients match exactly one accepted non-default alias, the reply uses that alias. When more than one accepted alias matches, including the default alias together with another alias, the reply is refused until from is set. account selects the authenticated mailbox, not the From address. Display name and Reply-To come from the alias settings."+outboundReceiptResultDescription),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("ID of the message to reply to")),
		mcp.WithString("body", mcp.Required(), mcp.Description("Reply body (plain text)")),
		mcp.WithBoolean("reply_all", mcp.Description("Reply to all recipients (default: false)")),
		mcp.WithString("to", mcp.Description("Override recipient (default: reply to sender)")),
		mcp.WithString("cc", mcp.Description("Additional CC recipients")),
		mcp.WithString("from", mcp.Description(gmailReplyFromParamDescription)),
		mcp.WithArray("attachments", mcp.Description("Optional local file paths to attach, for example [\"/abs/path/to/resume.pdf\"]. Total outgoing message must stay under about 25 MiB.")),
		mcp.WithString("account", mcp.Description(gmailAccountParamDescription)),
	), HandleGmailReply)

	// gmail_forward - Forward an existing email
	s.AddTool(mcp.NewTool("gmail_forward",
		mcp.WithDescription("Forward an existing email as a new message in a new thread. Inline mode (default) prepends a forwarded-message header (and optional note) to the original text and HTML bodies and keeps inline images and attachments. as_attachment: true attaches the original verbatim as message/rfc822 instead. Malformed, oversized (25 MiB), deeply nested or unsupported-charset messages are refused before sending; retry those with as_attachment: true. Optional from selects a verified send-as alias; account selects the authenticated mailbox. Display name and Reply-To come from the alias settings. add_labels and archive_original update the original message only after the forward is sent; if that update fails, the result is still a success with a warning, and the forward must not be resent."+outboundReceiptResultDescription),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("ID of the message to forward")),
		mcp.WithString("to", mcp.Required(), mcp.Description("Recipient email address(es), comma-separated")),
		mcp.WithString("cc", mcp.Description("CC recipients, comma-separated")),
		mcp.WithString("bcc", mcp.Description("BCC recipients, comma-separated")),
		mcp.WithString("note", mcp.Description("Optional note placed above the forwarded message (inline mode) or used as the message body (as_attachment mode)")),
		mcp.WithBoolean("as_attachment", mcp.Description("Attach the original message verbatim as message/rfc822 (forwarded-message.eml) instead of forwarding inline (default: false)")),
		mcp.WithString("from", mcp.Description(gmailFromParamDescription)),
		mcp.WithArray("add_labels", mcp.Description("Label IDs or exact label names to add to the original message after the forward is sent. Every label is validated before sending; an unknown or ambiguous name refuses the forward."), mcp.WithStringItems()),
		mcp.WithBoolean("archive_original", mcp.Description("Remove INBOX from the original message after the forward is sent (default: false)")),
		mcp.WithString("account", mcp.Description(gmailAccountParamDescription)),
	), HandleGmailForward)

	s.AddTool(mcp.NewTool("gmail_list_sent_audit",
		mcp.WithDescription("List outbound messages from one authenticated account's Gmail Sent mail using metadata only. Nothing is stored locally: each call reconstructs records from Gmail (source gmail_sent_metadata) and returns them without message bodies, attachments, raw MIME, or tokens. This is not a delivery report; Sent means Gmail stored the message there after API acceptance (delivery_status accepted_by_api on send). Filters: optional from or alias (one sender mailbox), optional message_id lookup, optional after and before calendar dates (YYYY-MM-DD, passed to Gmail list search as after:/before:YYYY/MM/DD), max_results (default 20, maximum 50), and page_token. account selects a single mailbox and uses the default account when omitted. To audit every configured account, call this tool once per account; it does not fan out. message_id cannot be combined with page_token. A message_id lookup applies after/before as UTC calendar bounds (after inclusive, before exclusive) because it reads one message instead of running a search. The result includes count, next_page_token, complete (true when Gmail returns no further list page), and source. Metadata reads that fail are logged and listed in errors; they are not dropped silently. Records contain account, message_id, thread_id, effective_from, effective_sender (the stored Sender mailbox when present), sender_header, reply_to, subject, timestamp, and to_count."),
		mcp.WithString("from", mcp.Description("Optional From mailbox filter (primary address or send-as alias). Not the authenticated account.")),
		mcp.WithString("alias", mcp.Description("Optional alias of the from filter. If both from and alias are set, they must be the same address.")),
		mcp.WithString("message_id", mcp.Description("Optional Gmail API message id. Returns that message's Sent metadata when it is in Sent and matches from, after, and before. Cannot be combined with page_token.")),
		mcp.WithString("after", mcp.Description("Optional start date YYYY-MM-DD. List calls pass it to Gmail as after:YYYY/MM/DD and do not apply a second date filter. message_id lookup treats it as an inclusive UTC calendar day.")),
		mcp.WithString("before", mcp.Description("Optional end date YYYY-MM-DD. List calls pass it to Gmail as before:YYYY/MM/DD and do not apply a second date filter. message_id lookup treats it as an exclusive UTC calendar day.")),
		mcp.WithNumber("max_results", mcp.Description("Maximum Sent messages to return (1-50, default 20). Ignored for message_id lookup.")),
		mcp.WithString("page_token", mcp.Description("Page token from a previous gmail_list_sent_audit response. Cannot be combined with message_id.")),
		mcp.WithString("account", mcp.Description(gmailAccountParamDescription+" One account per call; repeat the call for each configured mailbox.")),
	), HandleGmailListSentAudit)

	// gmail_draft - Create draft
	s.AddTool(mcp.NewTool("gmail_draft",
		mcp.WithDescription("Create a draft email. Optional from selects a verified send-as alias for the draft From header. account selects the authenticated mailbox. Display name and Reply-To come from the alias settings. Does not change the account default."+outboundReceiptResultDescription),
		mcp.WithString("to", mcp.Description("Recipient email address(es)")),
		mcp.WithString("subject", mcp.Description("Email subject")),
		mcp.WithString("body", mcp.Description("Email body (plain text)")),
		mcp.WithString("cc", mcp.Description("CC recipients")),
		mcp.WithString("bcc", mcp.Description("BCC recipients")),
		mcp.WithString("from", mcp.Description(gmailFromParamDescription)),
		mcp.WithString("thread_id", mcp.Description("Thread ID for reply drafts")),
		mcp.WithArray("attachments", mcp.Description("Optional local file paths to attach, for example [\"/abs/path/to/resume.pdf\"]. Total outgoing message must stay under about 25 MiB.")),
		mcp.WithString("account", mcp.Description(gmailAccountParamDescription)),
	), HandleGmailDraft)

	// gmail_list_labels - List all labels
	s.AddTool(mcp.NewTool("gmail_list_labels",
		mcp.WithDescription("List all Gmail labels for an account with message/thread counts."),
		common.WithAccountParam(),
	), HandleGmailListLabels)
}

// registerManagementTools registers Phase 2: Gmail Management tools (modify, trash, archive, star, etc.).
func registerManagementTools(s *server.MCPServer) {
	// gmail_modify_message - Add/remove labels from a message
	s.AddTool(mcp.NewTool("gmail_modify_message",
		mcp.WithDescription("Modify Gmail message labels (archive, mark read/unread, star, trash). Refuses remove_labels SPAM combined with add_labels TRASH in one call: use gmail_not_spam first, then trash separately."),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID")),
		common.WithAccountParam(),
		mcp.WithArray("add_labels", mcp.Description("Labels to add (e.g., STARRED, TRASH)")),
		mcp.WithArray("remove_labels", mcp.Description("Labels to remove (e.g., UNREAD, INBOX)")),
	), HandleGmailModifyMessage)

	// gmail_batch_modify - Batch modify multiple messages
	s.AddTool(mcp.NewTool("gmail_batch_modify",
		mcp.WithDescription("Batch modify labels on multiple Gmail messages. Refuses remove_labels SPAM combined with add_labels TRASH in one call: use gmail_not_spam first, then trash separately."),
		common.WithAccountParam(),
		mcp.WithArray("message_ids", mcp.Required(), mcp.Description("List of Gmail message IDs")),
		mcp.WithArray("add_labels", mcp.Description("Labels to add to all messages")),
		mcp.WithArray("remove_labels", mcp.Description("Labels to remove from all messages")),
	), HandleGmailBatchModify)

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
		HandleGmailSpam)
	s.AddTool(newSpamTool("gmail_not_spam",
		"Remove the SPAM label and add INBOX (remove SPAM / add INBOX) on a message, a batch of messages or a batch of threads. Provide exactly one of message_id, message_ids or thread_ids. To trash spam, call this first and trash in a separate call."),
		HandleGmailNotSpam)

	// gmail_batch_archive - Archive multiple messages
	s.AddTool(mcp.NewTool("gmail_batch_archive",
		mcp.WithDescription("Archive multiple Gmail messages"),
		common.WithAccountParam(),
		mcp.WithArray("message_ids", mcp.Required(), mcp.Description("List of Gmail message IDs")),
	), HandleGmailBatchArchive)

	// gmail_batch_trash - Trash multiple messages
	s.AddTool(mcp.NewTool("gmail_batch_trash",
		mcp.WithDescription("Move multiple Gmail messages to trash"),
		common.WithAccountParam(),
		mcp.WithArray("message_ids", mcp.Required(), mcp.Description("List of Gmail message IDs")),
	), HandleGmailBatchTrash)
}

// registerExtendedTools registers Phase 3: Gmail Extended tools (attachments, filters, labels, drafts, threads, settings).
func registerExtendedTools(s *server.MCPServer) {
	// gmail_get_attachment - Download attachment
	s.AddTool(mcp.NewTool("gmail_get_attachment",
		mcp.WithDescription("Download attachment content by ID. Returns base64-encoded data."),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID containing the attachment")),
		mcp.WithString("attachment_id", mcp.Required(), mcp.Description("Attachment ID from gmail_list_attachments or a message payload. Gmail mints a new token on every read, but previously issued tokens stay valid.")),
		common.WithAccountParam(),
	), HandleGmailGetAttachment)

	// gmail_list_attachments - List attachment metadata
	s.AddTool(mcp.NewTool("gmail_list_attachments",
		mcp.WithDescription("List downloadable attachments on a Gmail message, including part_id, attachment_id, filename, MIME type, and size. part_id is the stable handle; attachment_id is regenerated on every read (older tokens keep working)."),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID containing the attachment")),
		common.WithAccountParam(),
	), HandleGmailListAttachments)

	// gmail_download_attachment - Save attachment to a local file
	s.AddTool(mcp.NewTool("gmail_download_attachment",
		mcp.WithDescription("Download a Gmail attachment and write it to a local file. Prefer part_id to select among multiple attachments. If the message has exactly one attachment, both selectors can be omitted."),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("Gmail message ID containing the attachment")),
		mcp.WithString("attachment_id", mcp.Description("Attachment ID from gmail_list_attachments or a message payload. Regenerated on every read, so it is passed through to the Gmail API rather than matched locally; prefer part_id.")),
		mcp.WithString("part_id", mcp.Description("Part ID from gmail_list_attachments. The stable handle, and the preferred way to select among multiple attachments.")),
		mcp.WithString("output_path", mcp.Description("Optional local file path to write. Parent directories are created. If omitted, writes to a temporary gsuite-mcp-attachments directory.")),
		mcp.WithString("output_dir", mcp.Description("Optional local directory to write the sanitized attachment filename into. Mutually exclusive with output_path.")),
		mcp.WithBoolean("overwrite", mcp.Description("Replace an existing output file (default: false)")),
		common.WithAccountParam(),
	), HandleGmailDownloadAttachment)

	// gmail_export - Archive messages as raw .eml files with a SHA-256 manifest
	s.AddTool(mcp.NewTool("gmail_export",
		mcp.WithDescription("Export Gmail messages as raw RFC 822 .eml files into a NEW private (0700) local directory: messages/<UTC YYYY>/<id>.eml (0600), a deterministic index.jsonl, and MANIFEST.json (SHA-256 and size of every file), published last and only when the export is complete. Returns a summary only (counts, bytes, date range, per-item errors); an incomplete export is reported as an error and leaves no MANIFEST.json. Provide at least one of query, message_ids or thread_ids; selectors are unioned and de-duplicated."),
		mcp.WithString("output_dir", mcp.Required(), mcp.Description("Absolute (or ~/) path of a directory to create. It must not already exist; its parent must exist.")),
		mcp.WithString("query", mcp.Description("Gmail search query; all result pages are exported (at most 50000 messages per export)")),
		mcp.WithArray("message_ids", mcp.Description("Gmail message IDs to export (max 10000). Always exported, even when in Spam or Trash."), mcp.WithStringItems()),
		mcp.WithArray("thread_ids", mcp.Description("Gmail thread IDs whose messages are exported (max 1000)"), mcp.WithStringItems()),
		mcp.WithBoolean("expand_threads", mcp.Description("Also export every message in the threads of query hits and message_ids (default: true)")),
		mcp.WithBoolean("include_spam_trash", mcp.Description("Include Spam and Trash messages found by query or thread expansion (default: false)")),
		common.WithAccountParam(),
	), HandleGmailExport)

	// gmail_list_filters - List all filters
	s.AddTool(mcp.NewTool("gmail_list_filters",
		mcp.WithDescription("List all Gmail filters for an account"),
		common.WithAccountParam(),
	), HandleGmailListFilters)

	// gmail_create_filter - Create new filter
	s.AddTool(mcp.NewTool("gmail_create_filter",
		mcp.WithDescription("Create a new Gmail filter with criteria and actions"),
		mcp.WithString("from", mcp.Description("Match messages from this sender")),
		mcp.WithString("to", mcp.Description("Match messages to this recipient")),
		mcp.WithString("subject", mcp.Description("Match messages with this subject")),
		mcp.WithString("query", mcp.Description("Gmail search query to match")),
		mcp.WithBoolean("has_attachment", mcp.Description("Match messages with attachments")),
		mcp.WithArray("add_label_ids", mcp.Description("Labels to add to matching messages")),
		mcp.WithArray("remove_label_ids", mcp.Description("Labels to remove from matching messages")),
		mcp.WithString("forward", mcp.Description("Email address to forward matching messages to")),
		common.WithAccountParam(),
	), HandleGmailCreateFilter)

	// gmail_delete_filter - Delete filter
	s.AddTool(mcp.NewTool("gmail_delete_filter",
		mcp.WithDescription("Delete a Gmail filter by ID"),
		mcp.WithString("filter_id", mcp.Required(), mcp.Description("Filter ID to delete")),
		common.WithAccountParam(),
	), HandleGmailDeleteFilter)

	// gmail_create_label - Create new label
	s.AddTool(mcp.NewTool("gmail_create_label",
		mcp.WithDescription("Create a new Gmail label"),
		mcp.WithString("name", mcp.Required(), mcp.Description("Label name")),
		mcp.WithString("label_list_visibility", mcp.Description("Visibility: labelShow, labelShowIfUnread, labelHide")),
		mcp.WithString("message_list_visibility", mcp.Description("Visibility: show, hide")),
		common.WithAccountParam(),
	), HandleGmailCreateLabel)

	// gmail_delete_label - Delete label
	s.AddTool(mcp.NewTool("gmail_delete_label",
		mcp.WithDescription("Delete a Gmail label by ID"),
		mcp.WithString("label_id", mcp.Required(), mcp.Description("Label ID to delete")),
		common.WithAccountParam(),
	), HandleGmailDeleteLabel)

	// gmail_update_label - Update label
	s.AddTool(mcp.NewTool("gmail_update_label",
		mcp.WithDescription("Update a Gmail label (rename or change visibility)"),
		mcp.WithString("label_id", mcp.Required(), mcp.Description("Label ID to update")),
		mcp.WithString("name", mcp.Description("New label name")),
		mcp.WithString("label_list_visibility", mcp.Description("Visibility: labelShow, labelShowIfUnread, labelHide")),
		mcp.WithString("message_list_visibility", mcp.Description("Visibility: show, hide")),
		common.WithAccountParam(),
	), HandleGmailUpdateLabel)

	// gmail_list_drafts - List all drafts
	s.AddTool(mcp.NewTool("gmail_list_drafts",
		mcp.WithDescription("List all draft messages"),
		mcp.WithNumber("max_results", mcp.Description("Maximum results to return (1-100, default 20)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), HandleGmailListDrafts)

	// gmail_get_draft - Get draft content
	s.AddTool(mcp.NewTool("gmail_get_draft",
		mcp.WithDescription("Get draft content by ID. Returns the draft's message with body content shaped by body_format, and a curated convenience headers map. "+defaultGmailHeaderDescription),
		mcp.WithString("draft_id", mcp.Required(), mcp.Description("Draft ID")),
		mcp.WithString("format", mcp.Description("Response format: full (default), metadata, minimal")),
		mcp.WithString("body_format", mcp.Description("Body content format: text (default, plain-text body only, no MIME multipart scaffolding), html (full HTML), full (both text and html)")),
		mcp.WithString("headers", mcp.Description(gmailHeaderModeDescription)),
		common.WithAccountParam(),
	), HandleGmailGetDraft)

	// gmail_update_draft - Update draft
	s.AddTool(mcp.NewTool("gmail_update_draft",
		mcp.WithDescription("Replace the content of an existing plain-text draft. The draft is read first: multipart drafts and single-part attachment drafts are refused before any write so attachments and From headers are never silently dropped. The draft's thread is preserved: threadId, In-Reply-To, and References are carried forward, an omitted subject keeps the stored subject, and changing the subject of a reply draft is refused. Optional from selects a verified send-as alias; when from is omitted, the draft's stored From is re-validated against the primary address and accepted send-as aliases and kept, and the update is refused if that alias is no longer accepted. account selects the authenticated mailbox. Display name and Reply-To come from the alias settings. Returns requested_from, effective_from, sender_status, and from_source (explicit, existing_draft, or default)."+outboundReceiptResultDescription),
		mcp.WithString("draft_id", mcp.Required(), mcp.Description("Draft ID to update")),
		mcp.WithString("to", mcp.Description("Recipient email address(es)")),
		mcp.WithString("subject", mcp.Description("Email subject")),
		mcp.WithString("body", mcp.Description("Email body (plain text)")),
		mcp.WithString("cc", mcp.Description("CC recipients")),
		mcp.WithString("bcc", mcp.Description("BCC recipients")),
		mcp.WithString("from", mcp.Description(gmailUpdateDraftFromParamDescription)),
		common.WithAccountParam(),
	), HandleGmailUpdateDraft)

	// gmail_delete_draft - Delete draft
	s.AddTool(mcp.NewTool("gmail_delete_draft",
		mcp.WithDescription("Delete a draft"),
		mcp.WithString("draft_id", mcp.Required(), mcp.Description("Draft ID to delete")),
		common.WithAccountParam(),
	), HandleGmailDeleteDraft)

	// gmail_send_draft - Send draft
	s.AddTool(mcp.NewTool("gmail_send_draft",
		mcp.WithDescription("Send an existing draft. Before sending, the draft's stored From header is re-validated: it must be this account's primary address or a send-as alias whose verification status is accepted. A From that is unknown, pending, unparseable, or cannot be checked blocks the send; it never falls back to the account default and never changes send-as settings. A draft without a stored From sends from the account default. Returns requested_from, effective_from, sender_status, and from_source (existing_draft or default)."+outboundReceiptResultDescription),
		mcp.WithString("draft_id", mcp.Required(), mcp.Description("Draft ID to send")),
		common.WithAccountParam(),
	), HandleGmailSendDraft)

	// gmail_thread_archive - Archive thread
	s.AddTool(mcp.NewTool("gmail_thread_archive",
		mcp.WithDescription("Archive entire conversation (remove INBOX label from all messages)"),
		mcp.WithString("thread_id", mcp.Required(), mcp.Description("Thread ID to archive")),
		common.WithAccountParam(),
	), HandleGmailThreadArchive)

	// gmail_thread_trash - Trash thread
	s.AddTool(mcp.NewTool("gmail_thread_trash",
		mcp.WithDescription("Move entire conversation to trash"),
		mcp.WithString("thread_id", mcp.Required(), mcp.Description("Thread ID to trash")),
		common.WithAccountParam(),
	), HandleGmailThreadTrash)

	// gmail_thread_untrash - Restore thread from trash
	s.AddTool(mcp.NewTool("gmail_thread_untrash",
		mcp.WithDescription("Restore entire conversation from trash"),
		mcp.WithString("thread_id", mcp.Required(), mcp.Description("Thread ID to restore")),
		common.WithAccountParam(),
	), HandleGmailThreadUntrash)

	// gmail_modify_thread - Modify thread labels
	s.AddTool(mcp.NewTool("gmail_modify_thread",
		mcp.WithDescription("Modify labels on entire conversation. Refuses remove_labels SPAM combined with add_labels TRASH in one call: use gmail_not_spam first, then trash separately."),
		mcp.WithString("thread_id", mcp.Required(), mcp.Description("Thread ID to modify")),
		mcp.WithArray("add_labels", mcp.Description("Labels to add to all messages")),
		mcp.WithArray("remove_labels", mcp.Description("Labels to remove from all messages")),
		common.WithAccountParam(),
	), HandleGmailModifyThread)

	// === Send-As Aliases ===

	// gmail_list_send_as - List send-as aliases
	s.AddTool(mcp.NewTool("gmail_list_send_as",
		mcp.WithDescription("List all send-as aliases (alternate from addresses) for the account"),
		common.WithAccountParam(),
	), HandleGmailListSendAs)

	// gmail_get_send_as - Get send-as alias
	s.AddTool(mcp.NewTool("gmail_get_send_as",
		mcp.WithDescription("Get details of a specific send-as alias"),
		mcp.WithString("send_as_email", mcp.Required(), mcp.Description("The send-as email address")),
		common.WithAccountParam(),
	), HandleGmailGetSendAs)

	// gmail_create_send_as - Create send-as alias
	s.AddTool(mcp.NewTool("gmail_create_send_as",
		mcp.WithDescription("Create a new send-as alias. For external addresses, SMTP configuration is required."),
		mcp.WithString("send_as_email", mcp.Required(), mcp.Description("The email address to send as")),
		mcp.WithString("display_name", mcp.Description("Display name for the alias")),
		mcp.WithString("reply_to_address", mcp.Description("Reply-to address (defaults to send-as address)")),
		mcp.WithString("signature", mcp.Description("HTML signature for this alias")),
		mcp.WithBoolean("is_default", mcp.Description("Set as default send-as alias")),
		mcp.WithString("smtp_host", mcp.Description("SMTP server hostname (for external addresses)")),
		mcp.WithNumber("smtp_port", mcp.Description("SMTP server port (for external addresses)")),
		mcp.WithString("smtp_username", mcp.Description("SMTP username (for external addresses)")),
		mcp.WithString("smtp_password", mcp.Description("SMTP password (for external addresses)")),
		mcp.WithString("smtp_security_mode", mcp.Description("SMTP security: none, ssl, starttls")),
		common.WithAccountParam(),
	), HandleGmailCreateSendAs)

	// gmail_update_send_as - Update send-as alias
	s.AddTool(mcp.NewTool("gmail_update_send_as",
		mcp.WithDescription("Update an existing send-as alias (display name, signature, reply-to)"),
		mcp.WithString("send_as_email", mcp.Required(), mcp.Description("The send-as email address to update")),
		mcp.WithString("display_name", mcp.Description("New display name")),
		mcp.WithString("reply_to_address", mcp.Description("New reply-to address")),
		mcp.WithString("signature", mcp.Description("New HTML signature")),
		mcp.WithBoolean("is_default", mcp.Description("Set as default send-as alias")),
		common.WithAccountParam(),
	), HandleGmailUpdateSendAs)

	// gmail_delete_send_as - Delete send-as alias
	s.AddTool(mcp.NewTool("gmail_delete_send_as",
		mcp.WithDescription("Delete a send-as alias. Cannot delete the primary address."),
		mcp.WithString("send_as_email", mcp.Required(), mcp.Description("The send-as email address to delete")),
		common.WithAccountParam(),
	), HandleGmailDeleteSendAs)

	// gmail_verify_send_as - Verify send-as alias
	s.AddTool(mcp.NewTool("gmail_verify_send_as",
		mcp.WithDescription("Send verification email for a send-as alias. Required for external addresses."),
		mcp.WithString("send_as_email", mcp.Required(), mcp.Description("The send-as email address to verify")),
		common.WithAccountParam(),
	), HandleGmailVerifySendAs)

	// === Delegates ===

	// gmail_list_delegates - List delegates
	s.AddTool(mcp.NewTool("gmail_list_delegates",
		mcp.WithDescription("List all delegates who have access to this account"),
		common.WithAccountParam(),
	), HandleGmailListDelegates)

	// gmail_create_delegate - Add delegate
	s.AddTool(mcp.NewTool("gmail_create_delegate",
		mcp.WithDescription("Add a delegate who can read, send, and delete messages on your behalf. Requires domain-wide delegation or same-domain accounts."),
		mcp.WithString("delegate_email", mcp.Required(), mcp.Description("Email address of the delegate to add")),
		common.WithAccountParam(),
	), HandleGmailCreateDelegate)

	// gmail_delete_delegate - Remove delegate
	s.AddTool(mcp.NewTool("gmail_delete_delegate",
		mcp.WithDescription("Remove a delegate's access to this account"),
		mcp.WithString("delegate_email", mcp.Required(), mcp.Description("Email address of the delegate to remove")),
		common.WithAccountParam(),
	), HandleGmailDeleteDelegate)

	// gmail_get_profile - Get account profile
	s.AddTool(mcp.NewTool("gmail_get_profile",
		mcp.WithDescription("Get email address, message count, and thread count for account"),
		common.WithAccountParam(),
	), HandleGmailGetProfile)

	// gmail_get_vacation - Get vacation settings
	s.AddTool(mcp.NewTool("gmail_get_vacation",
		mcp.WithDescription("Get vacation auto-reply settings"),
		common.WithAccountParam(),
	), HandleGmailGetVacation)

	// gmail_resolve_web_id - Resolve Gmail web-UI ID to API IDs
	s.AddTool(mcp.NewTool("gmail_resolve_web_id",
		mcp.WithDescription("Resolve a Gmail web-UI message/thread ID (from a browser URL) to Gmail API IDs. "+
			"Accepts a full Gmail URL (https://mail.google.com/mail/u/0/#inbox/FMfcg…) or a bare ID in any form: "+
			"FMfcg… (current), thread-f:<decimal> (legacy), msg-f:<decimal> (legacy), or an already-API hex ID. "+
			"FMfcg candidates are validated against the selected account before returning message_id and thread_id; "+
			"if validation fails, use gmail_search with subject, sender, or date terms."),
		mcp.WithString("id", mcp.Required(), mcp.Description(
			"Gmail web-UI ID or full Gmail URL. Examples: "+
				"\"FMfcgzQgLrxVJjTVKwvFRgbdLPFsxXfj\", "+
				"\"https://mail.google.com/mail/u/0/#inbox/FMfcgzQgLrxVJjTVKwvFRgbdLPFsxXfj\", "+
				"\"thread-f:1821570065795440641\", "+
				"\"msg-f:1821570065795440641\"",
		)),
		common.WithAccountParam(),
	), HandleGmailResolveWebID)

	// gmail_set_vacation - Set vacation settings
	s.AddTool(mcp.NewTool("gmail_set_vacation",
		mcp.WithDescription("Set vacation auto-reply settings"),
		mcp.WithBoolean("enabled", mcp.Description("Enable or disable auto-reply")),
		mcp.WithString("subject", mcp.Description("Auto-reply subject")),
		mcp.WithString("body", mcp.Description("Auto-reply body (plain text)")),
		mcp.WithString("body_html", mcp.Description("Auto-reply body (HTML)")),
		mcp.WithBoolean("restrict_to_contacts", mcp.Description("Only reply to contacts")),
		mcp.WithBoolean("restrict_to_domain", mcp.Description("Only reply to same domain")),
		mcp.WithNumber("start_time", mcp.Description("Start time (Unix timestamp in ms)")),
		mcp.WithNumber("end_time", mcp.Description("End time (Unix timestamp in ms)")),
		common.WithAccountParam(),
	), HandleGmailSetVacation)
}
