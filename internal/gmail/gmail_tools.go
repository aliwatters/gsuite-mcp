package gmail

import (
	"encoding/base64"
	"strings"

	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// === Handle functions - generated via WrapHandler ===

var (
	HandleGmailSearch        = common.WrapHandler[GmailService](TestableGmailSearch)
	HandleGmailListSentAudit = common.WrapHandler[GmailService](TestableGmailListSentAudit)
	HandleGmailGetMessage    = common.WrapHandler[GmailService](TestableGmailGetMessage)
	HandleGmailGetMessages   = common.WrapHandler[GmailService](TestableGmailGetMessages)
	HandleGmailGetThread     = common.WrapHandler[GmailService](TestableGmailGetThread)
	HandleGmailSend          = common.WrapHandler[GmailService](TestableGmailSend)
	HandleGmailReply         = common.WrapHandler[GmailService](TestableGmailReply)
	HandleGmailForward       = common.WrapHandler[GmailService](TestableGmailForward)
	HandleGmailDraft         = common.WrapHandler[GmailService](TestableGmailDraft)
	HandleGmailListLabels    = common.WrapHandler[GmailService](TestableGmailListLabels)
)

// === Message formatting utilities (used by Testable functions) ===

// BodyFormat specifies the preferred format for email body extraction.
type BodyFormat string

const (
	// BodyFormatText prefers text/plain content (default, reduces token usage)
	BodyFormatText BodyFormat = "text"
	// BodyFormatHTML prefers text/html content
	BodyFormatHTML BodyFormat = "html"
	// BodyFormatFull returns both text and html if available
	BodyFormatFull BodyFormat = "full"
)

// HeaderMode controls whether the full ordered Gmail payload_headers list is
// included alongside the curated headers map.
type HeaderMode string

const (
	// HeaderModeSummary returns only the curated lowercase headers map
	// (date/from/to/subject/etc., plus dkim-signature=present when
	// present). This is the default: a batch of 8 messages including the
	// full ordered raw MIME header list (every Received/ARC-Seal/
	// DKIM-Signature/X-Gm-* header) measured 65,517 chars on one line,
	// blowing the harness output cap (#199). Callers almost always want
	// only the curated map.
	HeaderModeSummary HeaderMode = "summary"
	// HeaderModeRaw additionally includes payload_headers: Gmail's full
	// ordered raw MIME header list, preserving repeated headers. Opt in
	// for debugging SPF/DKIM/ARC chains.
	HeaderModeRaw HeaderMode = "raw"
)

// FormatMessageOptions configures how messages are formatted.
type FormatMessageOptions struct {
	BodyFormat BodyFormat
	// HeaderMode controls inclusion of payload_headers. The zero value
	// ("") behaves as HeaderModeSummary, so existing struct-literal
	// callers get the new default with no edit.
	HeaderMode HeaderMode
}

var defaultHeaderNames = map[string]struct{}{
	"date":                   {},
	"from":                   {},
	"to":                     {},
	"cc":                     {},
	"bcc":                    {},
	"subject":                {},
	"message-id":             {},
	"reply-to":               {},
	"sender":                 {},
	"delivered-to":           {},
	"x-original-to":          {},
	"return-path":            {},
	"in-reply-to":            {},
	"references":             {},
	"list-unsubscribe":       {},
	"list-unsubscribe-post":  {},
	"list-id":                {},
	"auto-submitted":         {},
	"precedence":             {},
	"content-type":           {},
	"authentication-results": {},
	"received-spf":           {},
}

// FormatMessage extracts useful fields from a Gmail message, formatting with
// summary headers (the curated headers map, no payload_headers) and a
// text-only body. Callers that need to honor caller-supplied body_format or
// headers options should use FormatMessageWithOptions instead.
func FormatMessage(msg *gmail.Message) map[string]any {
	return FormatMessageWithOptions(msg, FormatMessageOptions{BodyFormat: BodyFormatText})
}

// FormatMessageWithOptions extracts useful fields from a Gmail message with configurable options.
func FormatMessageWithOptions(msg *gmail.Message, opts FormatMessageOptions) map[string]any {
	result := map[string]any{
		"id":        msg.Id,
		"thread_id": msg.ThreadId,
		"label_ids": msg.LabelIds,
		"snippet":   msg.Snippet,
	}

	if msg.Raw != "" {
		result["raw"] = msg.Raw
	}

	if msg.Payload != nil {
		headers := make(map[string]string)
		var payloadHeaders []map[string]string
		if opts.HeaderMode == HeaderModeRaw {
			payloadHeaders = make([]map[string]string, 0, len(msg.Payload.Headers))
		}
		for _, h := range msg.Payload.Headers {
			if h == nil {
				continue
			}
			headerName := strings.ToLower(h.Name)
			if _, ok := defaultHeaderNames[headerName]; ok {
				headers[headerName] = h.Value
				if headerName == "subject" {
					headers[headerName] = decodeSubject(h.Value)
				}
			} else if headerName == "dkim-signature" {
				headers[headerName] = "present"
			}
			if opts.HeaderMode == HeaderModeRaw {
				payloadHeaders = append(payloadHeaders, map[string]string{
					"name":  h.Name,
					"value": h.Value,
				})
			}
		}
		if len(payloadHeaders) > 0 {
			result["payload_headers"] = payloadHeaders
		}
		result["headers"] = headers

		// Extract body based on format preference
		switch opts.BodyFormat {
		case BodyFormatFull:
			text, html := ExtractBodyParts(msg.Payload)
			if text != "" {
				result["body_text"] = text
			}
			if html != "" {
				result["body_html"] = html
			}
			// Also include "body" for backward compatibility (prefer text)
			if text != "" {
				result["body"] = text
			} else if html != "" {
				result["body"] = html
			}
		case BodyFormatHTML:
			body := ExtractBodyPreferHTML(msg.Payload)
			if body != "" {
				result["body"] = body
			}
		default: // BodyFormatText
			body := ExtractBody(msg.Payload)
			if body != "" {
				result["body"] = body
			}
		}
	}

	if msg.InternalDate > 0 {
		result["internal_date"] = msg.InternalDate
	}

	// Surface attachment metadata so callers can pair gmail_get* with
	// gmail_get_attachment. The Gmail API exposes attachment_id only via
	// payload.parts[].body — historically dropped by this wrapper, which left
	// gmail_get_attachment unreachable in practice (#156). Note the id is
	// re-minted on every read; part_id is the handle that survives (#204).
	if attachments := ExtractAttachments(msg.Payload); len(attachments) > 0 {
		result["attachments"] = attachments
	}

	return result
}

// ExtractBody gets the message body from parts, preferring text/plain.
func ExtractBody(payload *gmail.MessagePart) string {
	text, html := ExtractBodyParts(payload)
	if text != "" {
		return text
	}
	return html
}

// ExtractBodyPreferHTML gets the message body from parts, preferring text/html.
func ExtractBodyPreferHTML(payload *gmail.MessagePart) string {
	text, html := ExtractBodyParts(payload)
	if html != "" {
		return html
	}
	return text
}

// ExtractAttachments walks the payload tree and returns one entry per part
// that carries a Body.AttachmentId, with the four fields a caller needs to
// invoke gmail_get_attachment: attachment_id, filename, mime_type, size.
// part_id is included as the durable selector (Gmail uses dotted paths like
// "0.1").
//
// attachment_id is only as stable as the read that produced it: Gmail mints a
// fresh token on every users.messages.get, so two listings of one message
// disagree on every attachment_id while agreeing on every part_id. Superseded
// tokens still resolve at the API, so they remain usable — they just cannot be
// compared against a later listing (#204).
//
// Returns an empty slice if there are no attachments — callers should treat
// nil and empty identically.
func ExtractAttachments(payload *gmail.MessagePart) []map[string]any {
	if payload == nil {
		return nil
	}
	var out []map[string]any
	walkParts(payload, &out)
	return out
}

// walkParts is the recursion helper for ExtractAttachments. It appends one
// entry per attachment-bearing part encountered anywhere in the part tree.
func walkParts(part *gmail.MessagePart, out *[]map[string]any) {
	if part == nil {
		return
	}
	if part.Body != nil && part.Body.AttachmentId != "" {
		entry := map[string]any{
			"attachment_id": part.Body.AttachmentId,
			"filename":      part.Filename,
			"mime_type":     part.MimeType,
			"size":          part.Body.Size,
		}
		if part.PartId != "" {
			entry["part_id"] = part.PartId
		}
		*out = append(*out, entry)
	}
	for _, p := range part.Parts {
		walkParts(p, out)
	}
}

// ExtractBodyParts extracts both text/plain and text/html bodies from a message.
// Returns (textBody, htmlBody). Either may be empty if not present.
func ExtractBodyParts(payload *gmail.MessagePart) (textBody, htmlBody string) {
	if payload == nil {
		return "", ""
	}

	// Check if body is directly in payload (single-part message)
	if payload.Body != nil && payload.Body.Data != "" {
		data, err := base64.URLEncoding.DecodeString(payload.Body.Data)
		if err == nil {
			decoded := string(data)
			// Determine type based on MIME type
			if strings.HasPrefix(payload.MimeType, "text/html") {
				return "", decoded
			}
			// Default to text for text/plain or unknown
			return decoded, ""
		}
	}

	// Check parts for text/plain and text/html
	for _, part := range payload.Parts {
		if part.MimeType == "text/plain" && part.Body != nil && part.Body.Data != "" {
			data, err := base64.URLEncoding.DecodeString(part.Body.Data)
			if err == nil && textBody == "" {
				textBody = string(data)
			}
		} else if part.MimeType == "text/html" && part.Body != nil && part.Body.Data != "" {
			data, err := base64.URLEncoding.DecodeString(part.Body.Data)
			if err == nil && htmlBody == "" {
				htmlBody = string(data)
			}
		} else if len(part.Parts) > 0 {
			// Recursively check nested parts
			nestedText, nestedHTML := ExtractBodyParts(part)
			if textBody == "" && nestedText != "" {
				textBody = nestedText
			}
			if htmlBody == "" && nestedHTML != "" {
				htmlBody = nestedHTML
			}
		}
	}

	return textBody, htmlBody
}
