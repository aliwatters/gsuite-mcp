package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"
)

// emailContentType is the default Content-Type header for plain text emails.
const emailContentType = "Content-Type: text/plain; charset=\"UTF-8\""

const (
	gmailDefaultAttachmentMIMEType = "application/octet-stream"
	gmailMaxOutgoingRawBytes       = 25 * 1024 * 1024
)

// parseBodyFormat parses the "body_format" argument from a request and returns
// the corresponding BodyFormat. Missing or empty defaults to BodyFormatText.
func parseBodyFormat(args map[string]any) (BodyFormat, *mcp.CallToolResult) {
	raw, present := args["body_format"]
	if !present || raw == nil {
		return BodyFormatText, nil
	}

	bf, ok := raw.(string)
	if !ok {
		return "", mcp.NewToolResultError(fmt.Sprintf("body_format: expected a string (%q, %q, or %q), got %T", BodyFormatText, BodyFormatHTML, BodyFormatFull, raw))
	}

	switch bf {
	case "", string(BodyFormatText):
		return BodyFormatText, nil
	case string(BodyFormatHTML):
		return BodyFormatHTML, nil
	case string(BodyFormatFull):
		return BodyFormatFull, nil
	default:
		return "", mcp.NewToolResultError(fmt.Sprintf("body_format: unsupported value %q (expected %q, %q, or %q)", bf, BodyFormatText, BodyFormatHTML, BodyFormatFull))
	}
}

// parseHeaderMode parses the "headers" argument from a request and returns the
// corresponding HeaderMode. Missing or empty defaults to HeaderModeSummary.
// An unrecognized non-empty value is a hard error rather than a silent
// fallback: a typo here (e.g. "rawish") would otherwise silently withhold
// payload_headers from a caller who asked for it, which is exactly the kind of
// silent failure the repo's engineering standard forbids.
func parseHeaderMode(args map[string]any) (HeaderMode, *mcp.CallToolResult) {
	raw, present := args["headers"]
	if !present || raw == nil {
		return HeaderModeSummary, nil
	}
	// Inspect the argument directly rather than via common.ParseStringArg,
	// which collapses a type mismatch into the default. The server is
	// constructed without input-schema validation, so a caller really can
	// send headers: 123; routing that through ParseStringArg would hand back
	// "" and silently serve summary to a caller who may have meant raw.
	hm, ok := raw.(string)
	if !ok {
		return "", mcp.NewToolResultError(fmt.Sprintf("headers: expected a string (%q or %q), got %T", HeaderModeSummary, HeaderModeRaw, raw))
	}
	switch hm {
	case "", string(HeaderModeSummary):
		return HeaderModeSummary, nil
	case string(HeaderModeRaw):
		return HeaderModeRaw, nil
	default:
		return "", mcp.NewToolResultError(fmt.Sprintf("headers: unsupported value %q (expected %q or %q)", hm, HeaderModeSummary, HeaderModeRaw))
	}
}

// extractAddRemoveLabels extracts "add_labels" and "remove_labels" string arrays
// from request arguments using extractStringArray.
func extractAddRemoveLabels(args map[string]any) (addLabels, removeLabels []string) {
	addLabels = extractStringArray(args["add_labels"])
	removeLabels = extractStringArray(args["remove_labels"])
	return
}

// buildOutgoingMessage builds a send or draft message, including a resolved From
// header when the sender selected one. threadID is set on reply drafts.
func buildOutgoingMessage(args map[string]any, sender OutboundSender, threadID string) (*gmail.Message, error) {
	attachments, err := loadEmailAttachments(args["attachments"])
	if err != nil {
		return nil, err
	}
	raw, err := buildEmailMessageWithAttachments(EmailMessage{
		To:      common.ParseStringArg(args, "to", ""),
		Cc:      common.ParseStringArg(args, "cc", ""),
		Bcc:     common.ParseStringArg(args, "bcc", ""),
		From:    sender.FromHeader,
		ReplyTo: sender.ReplyTo,
		Subject: common.ParseStringArg(args, "subject", ""),
		Body:    common.ParseStringArg(args, "body", ""),
	}, attachments)
	if err != nil {
		return nil, err
	}
	return &gmail.Message{Raw: raw, ThreadId: threadID}, nil
}

// EmailMessage holds the components for building an RFC 2822 email message.
type EmailMessage struct {
	To           string
	Cc           string
	Bcc          string
	From         string // Formatted From header value. Empty omits From.
	ReplyTo      string // Reply-To header value taken from send-as settings. Empty omits Reply-To.
	Subject      string
	Body         string
	ExtraHeaders map[string]string // Additional headers (e.g., In-Reply-To, References)
}

type emailAttachment struct {
	Path     string
	Filename string
	MIMEType string
	Data     []byte
}

// buildEmailMessage constructs an RFC 2822 email message and returns it
// as a base64 URL-encoded string suitable for the Gmail API Raw field.
// Fields that are empty strings are omitted from the headers.
func buildEmailMessage(msg EmailMessage) (string, error) {
	if err := validateEmailHeaders(msg); err != nil {
		return "", err
	}
	var b strings.Builder

	writeEmailHeaders(&b, msg)
	b.WriteString(emailContentType + "\r\n")
	b.WriteString("\r\n")
	b.WriteString(msg.Body)

	return base64.URLEncoding.EncodeToString([]byte(b.String())), nil
}

func validateEmailHeaders(msg EmailMessage) error {
	values := []struct{ name, value string }{
		{"to", msg.To},
		{"cc", msg.Cc},
		{"bcc", msg.Bcc},
		{"subject", msg.Subject},
		{"from", msg.From},
		{"reply-to", msg.ReplyTo},
	}
	for _, h := range values {
		if err := validateHeaderValue(h.name, h.value); err != nil {
			return err
		}
	}
	for name, value := range msg.ExtraHeaders {
		for _, r := range name {
			if r < 33 || r > 126 || r == ':' {
				return fmt.Errorf("invalid header name %q", name)
			}
		}
		if name == "" {
			return fmt.Errorf("invalid header name %q", name)
		}
		checked := value
		if isThreadingHeader(name) {
			// Unfold before the CR/LF check so a stored RFC 5322 fold is
			// accepted. A bare CR or LF is left in place and rejected.
			checked = strings.TrimSpace(unfoldRFC5322(value))
		}
		if err := validateHeaderValue(name, checked); err != nil {
			return err
		}
	}
	return nil
}

func isThreadingHeader(name string) bool {
	return strings.EqualFold(name, "In-Reply-To") || strings.EqualFold(name, "References")
}

// rfc5322MaxLineLen is the maximum number of octets on a header line,
// excluding the CRLF, from RFC 5322 section 2.1.1.
const rfc5322MaxLineLen = 998

// foldHeaderAtWhitespace folds value so each physical line of "name: value"
// stays within rfc5322MaxLineLen. Folds are inserted before existing spaces
// or tabs, which keeps message-ids intact and unfolds back to the same value.
func foldHeaderAtWhitespace(name, value string) string {
	value = strings.TrimSpace(unfoldRFC5322(value))
	prefix := len(name) + len(": ")
	if prefix >= rfc5322MaxLineLen || prefix+len(value) <= rfc5322MaxLineLen {
		return value
	}
	var b strings.Builder
	b.Grow(len(value) + 8)
	rest := value
	budget := rfc5322MaxLineLen - prefix
	for {
		if len(rest) <= budget {
			b.WriteString(rest)
			return b.String()
		}
		cut := lastWhitespaceFold(rest, budget)
		if cut <= 0 {
			// A single token longer than the line cannot be folded without
			// splitting it. Break at the next whitespace after it.
			cut = nextWhitespaceFold(rest)
			if cut <= 0 {
				b.WriteString(rest)
				return b.String()
			}
		}
		b.WriteString(rest[:cut])
		b.WriteString("\r\n")
		rest = rest[cut:]
		budget = rfc5322MaxLineLen
	}
}

// lastWhitespaceFold returns the last space or tab in s[:budget] that can
// start a continuation line. Index 0 is not a fold point: leading whitespace
// already belongs to this line.
func lastWhitespaceFold(s string, budget int) int {
	if budget > len(s) {
		budget = len(s)
	}
	for i := budget - 1; i >= 1; i-- {
		if s[i] == ' ' || s[i] == '\t' {
			return i
		}
	}
	return -1
}

func nextWhitespaceFold(s string) int {
	for i := 1; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			return i
		}
	}
	return -1
}

func validateHeaderValue(field, value string) error {
	for _, r := range value {
		if r < 32 && r != '\t' || r == 127 {
			return fmt.Errorf("invalid %s: header values must not contain line breaks or control characters", field)
		}
	}
	return nil
}

func buildEmailMessageWithAttachments(msg EmailMessage, attachments []emailAttachment) (string, error) {
	if len(attachments) == 0 {
		return buildEmailMessage(msg)
	}

	raw, err := buildMultipartEmailBytes(msg, attachments)
	if err != nil {
		return "", err
	}
	if len(raw) > gmailMaxOutgoingRawBytes {
		return "", fmt.Errorf("email with attachments is %d bytes, exceeding the 25 MiB Gmail send limit", len(raw))
	}

	return base64.URLEncoding.EncodeToString(raw), nil
}

func buildMultipartEmailBytes(msg EmailMessage, attachments []emailAttachment) ([]byte, error) {
	if err := validateEmailHeaders(msg); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	writeEmailHeaders(&b, msg)
	b.WriteString("MIME-Version: 1.0\r\n")

	writer := multipart.NewWriter(&b)
	contentType := mime.FormatMediaType("multipart/mixed", map[string]string{"boundary": writer.Boundary()})
	fmt.Fprintf(&b, "Content-Type: %s\r\n", contentType)
	b.WriteString("\r\n")

	bodyHeader := textproto.MIMEHeader{}
	bodyHeader.Set("Content-Type", "text/plain; charset=\"UTF-8\"")
	bodyHeader.Set("Content-Transfer-Encoding", "8bit")
	bodyPart, err := writer.CreatePart(bodyHeader)
	if err != nil {
		return nil, fmt.Errorf("create email body part: %w", err)
	}
	if _, err := io.WriteString(bodyPart, msg.Body); err != nil {
		return nil, fmt.Errorf("write email body part: %w", err)
	}

	for _, attachment := range attachments {
		attachmentHeader := textproto.MIMEHeader{}
		attachmentHeader.Set("Content-Type", formatAttachmentContentType(attachment.MIMEType, attachment.Filename))
		attachmentHeader.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": attachment.Filename}))
		attachmentHeader.Set("Content-Transfer-Encoding", "base64")

		attachmentPart, err := writer.CreatePart(attachmentHeader)
		if err != nil {
			return nil, fmt.Errorf("create attachment part for %q: %w", attachment.Path, err)
		}
		if err := writeWrappedBase64(attachmentPart, attachment.Data); err != nil {
			return nil, fmt.Errorf("write attachment %q: %w", attachment.Path, err)
		}
	}

	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close email multipart body: %w", err)
	}

	return b.Bytes(), nil
}

func writeEmailHeaders(w io.Writer, msg EmailMessage) {
	if msg.From != "" {
		fmt.Fprintf(w, "From: %s\r\n", foldEncodedHeader(msg.From))
	}
	if msg.To != "" {
		fmt.Fprintf(w, "To: %s\r\n", msg.To)
	}
	if msg.Cc != "" {
		fmt.Fprintf(w, "Cc: %s\r\n", msg.Cc)
	}
	if msg.Bcc != "" {
		fmt.Fprintf(w, "Bcc: %s\r\n", msg.Bcc)
	}
	if msg.Subject != "" {
		subject := mime.QEncoding.Encode("utf-8", msg.Subject)
		if subject != msg.Subject {
			// Fold between encoded words so long Unicode subjects stay within MIME line limits.
			subject = strings.ReplaceAll(subject, " ", "\r\n ")
		}
		fmt.Fprintf(w, "Subject: %s\r\n", subject)
	}
	if msg.ReplyTo != "" {
		fmt.Fprintf(w, "Reply-To: %s\r\n", msg.ReplyTo)
	}
	for key, value := range msg.ExtraHeaders {
		if isThreadingHeader(key) {
			value = strings.TrimSpace(unfoldRFC5322(value))
		}
		if strings.EqualFold(key, "References") {
			value = foldHeaderAtWhitespace(key, value)
		}
		fmt.Fprintf(w, "%s: %s\r\n", key, value)
	}
}

func loadEmailAttachments(value any) ([]emailAttachment, error) {
	paths, err := parseAttachmentPaths(value)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, nil
	}

	attachments := make([]emailAttachment, 0, len(paths))
	var totalSize int64
	for index, path := range paths {
		if path == "" {
			return nil, fmt.Errorf("attachments[%d] must be a non-empty file path", index)
		}

		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("cannot access attachment %q: %w", path, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("attachment %q is a directory, not a file", path)
		}

		totalSize += info.Size()
		if totalSize > gmailMaxOutgoingRawBytes {
			return nil, fmt.Errorf("attachments exceed the 25 MiB Gmail send limit after adding %q", path)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("cannot read attachment %q: %w", path, err)
		}

		attachments = append(attachments, emailAttachment{
			Path:     path,
			Filename: filepath.Base(path),
			MIMEType: detectAttachmentMIMEType(path),
			Data:     data,
		})
	}

	return attachments, nil
}

func parseAttachmentPaths(value any) ([]string, error) {
	if value == nil {
		return nil, nil
	}

	switch typed := value.(type) {
	case []any:
		paths := make([]string, 0, len(typed))
		for index, item := range typed {
			path, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("attachments[%d] must be a file path string", index)
			}
			paths = append(paths, path)
		}
		return paths, nil
	case []string:
		return typed, nil
	default:
		return nil, fmt.Errorf("attachments must be an array of file path strings")
	}
}

func detectAttachmentMIMEType(path string) string {
	mimeType := mime.TypeByExtension(filepath.Ext(path))
	if mimeType == "" {
		return gmailDefaultAttachmentMIMEType
	}
	return mimeType
}

func formatAttachmentContentType(mimeType, filename string) string {
	mediaType, params, err := mime.ParseMediaType(mimeType)
	if err != nil {
		mediaType = gmailDefaultAttachmentMIMEType
		params = map[string]string{}
	}
	if params == nil {
		params = map[string]string{}
	}
	params["name"] = filename

	contentType := mime.FormatMediaType(mediaType, params)
	if contentType == "" {
		return mime.FormatMediaType(gmailDefaultAttachmentMIMEType, map[string]string{"name": filename})
	}
	return contentType
}

func writeWrappedBase64(w io.Writer, data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > 76 {
		if _, err := io.WriteString(w, encoded[:76]+"\r\n"); err != nil {
			return err
		}
		encoded = encoded[76:]
	}
	_, err := io.WriteString(w, encoded+"\r\n")
	return err
}

// modifyMessageLabels is a generic helper for single-message label modification
// operations (archive, star, mark read, spam, etc.). It extracts message_id from
// the request, applies the specified label changes, and returns a standard result.
func modifyMessageLabels(ctx context.Context, svc GmailService, request mcp.CallToolRequest, addLabels, removeLabels []string) (*mcp.CallToolResult, error) {
	messageID, errResult := common.RequireStringArg(request.GetArguments(), "message_id")
	if errResult != nil {
		return errResult, nil
	}

	modifyRequest := &gmail.ModifyMessageRequest{
		AddLabelIds:    addLabels,
		RemoveLabelIds: removeLabels,
	}

	msg, err := svc.ModifyMessage(ctx, messageID, modifyRequest)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	return messageResult(msg)
}

// batchModifyLabels is a generic helper for multi-message label modification
// operations (batch archive, batch trash). It extracts message_ids from the
// request, applies the specified label changes, and returns a standard result.
func batchModifyLabels(ctx context.Context, svc GmailService, request mcp.CallToolRequest, addLabels, removeLabels []string, countKey string) (*mcp.CallToolResult, error) {
	messageIDs := extractStringArray(request.GetArguments()["message_ids"])
	if len(messageIDs) == 0 {
		return mcp.NewToolResultError("message_ids parameter is required"), nil
	}

	batchRequest := &gmail.BatchModifyMessagesRequest{
		Ids:            messageIDs,
		AddLabelIds:    addLabels,
		RemoveLabelIds: removeLabels,
	}

	err := svc.BatchModifyMessages(ctx, batchRequest)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"success":     true,
		countKey:      len(messageIDs),
		"message_ids": messageIDs,
	}

	return common.MarshalToolResult(result)
}

// decodeSubject decodes one RFC 2047 layer from a received header.
// Keep malformed or unsupported encodings intact rather than losing the subject.
func decodeSubject(subject string) string {
	decoded, err := new(mime.WordDecoder).DecodeHeader(subject)
	if err != nil {
		return subject
	}
	return decoded
}
