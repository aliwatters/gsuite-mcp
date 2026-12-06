package gmail

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"
)

// TestableGmailSearch performs a Gmail search using the provided service.
func TestableGmailSearch(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	query, errResult := common.RequireStringArg(request.GetArguments(), "query")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	maxResults := common.ParseMaxResults(request.GetArguments(), common.GmailDefaultMaxResults, common.GmailMaxResultsLimit)
	pageToken := common.ParseStringArg(request.GetArguments(), "page_token", "")

	resp, err := svc.ListMessages(ctx, query, maxResults, pageToken)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	type messageInfo struct {
		ID       string `json:"id"`
		ThreadID string `json:"thread_id"`
	}

	messages := make([]messageInfo, 0, len(resp.Messages))
	for _, msg := range resp.Messages {
		messages = append(messages, messageInfo{
			ID:       msg.Id,
			ThreadID: msg.ThreadId,
		})
	}

	result := map[string]any{
		"messages":        messages,
		"result_size":     resp.ResultSizeEstimate,
		"next_page_token": resp.NextPageToken,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailGetMessage retrieves a single message using the provided service.
func TestableGmailGetMessage(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	messageID, errResult := common.RequireStringArg(request.GetArguments(), "message_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	format := common.ParseStringArg(request.GetArguments(), "format", "full")

	headerMode, errResult := parseHeaderMode(request.GetArguments())
	if errResult != nil {
		return errResult, nil
	}
	bodyFormat, errResult := parseBodyFormat(request.GetArguments())
	if errResult != nil {
		return errResult, nil
	}

	msg, err := svc.GetMessage(ctx, messageID, format)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := FormatMessageWithOptions(msg, FormatMessageOptions{BodyFormat: bodyFormat, HeaderMode: headerMode})
	return common.MarshalToolResult(result)
}

// TestableGmailGetMessages retrieves multiple messages using the provided service.
func TestableGmailGetMessages(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	messageIDsRaw, ok := request.GetArguments()["message_ids"].([]any)
	if !ok || len(messageIDsRaw) == 0 {
		return mcp.NewToolResultError("message_ids parameter is required (array of message IDs)"), nil
	}

	if len(messageIDsRaw) > common.GmailMaxBatchMessages {
		return mcp.NewToolResultError(fmt.Sprintf("maximum %d messages per request", common.GmailMaxBatchMessages)), nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	format := common.ParseStringArg(request.GetArguments(), "format", "full")

	headerMode, errResult := parseHeaderMode(request.GetArguments())
	if errResult != nil {
		return errResult, nil
	}
	bodyFormat, errResult := parseBodyFormat(request.GetArguments())
	if errResult != nil {
		return errResult, nil
	}

	messages := make([]map[string]any, 0, len(messageIDsRaw))
	var errors []string

	opts := FormatMessageOptions{BodyFormat: bodyFormat, HeaderMode: headerMode}
	for _, idRaw := range messageIDsRaw {
		messageID, ok := idRaw.(string)
		if !ok {
			continue
		}

		msg, err := svc.GetMessage(ctx, messageID, format)
		if err != nil {
			errors = append(errors, fmt.Sprintf("%s: %v", messageID, err))
			continue
		}

		messages = append(messages, FormatMessageWithOptions(msg, opts))
	}

	result := map[string]any{
		"messages": messages,
		"count":    len(messages),
	}
	if len(errors) > 0 {
		result["errors"] = errors
	}

	return common.MarshalToolResult(result)
}

// TestableGmailSend sends a new email using the provided service.
func TestableGmailSend(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	if _, errResult := common.RequireStringArg(request.GetArguments(), "to"); errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	sender, errResult := resolveSenderForTool(ctx, request, deps, svc, false, nil)
	if errResult != nil {
		return errResult, nil
	}

	message, err := buildOutgoingMessage(request.GetArguments(), sender, "")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	sent, err := svc.SendMessage(ctx, message)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":        sent.Id,
		"thread_id": sent.ThreadId,
		"labels":    sent.LabelIds,
	}
	putSenderReceipt(result, ConfirmSentSender(ctx, svc, sent.Id, sender))

	return common.MarshalToolResult(result)
}

// TestableGmailReply replies to an email using the provided service.
func TestableGmailReply(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	messageID := common.ParseStringArg(request.GetArguments(), "message_id", "")
	if messageID == "" {
		return mcp.NewToolResultError("message_id parameter is required (the message you're replying to)"), nil
	}

	body, bodyErr := common.RequireStringArg(request.GetArguments(), "body")
	if bodyErr != nil {
		return bodyErr, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	// Get the original message to extract headers
	origMsg, err := svc.GetMessage(ctx, messageID, "metadata")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to get original message: %v", err)), nil
	}

	var origFrom, origTo, origCc, origSubject, origMessageID, origReferences string
	if origMsg.Payload != nil {
		for _, h := range origMsg.Payload.Headers {
			if h == nil {
				continue
			}
			switch strings.ToLower(h.Name) {
			case "from":
				origFrom = h.Value
			case "to":
				origTo = h.Value
			case "cc":
				origCc = h.Value
			case "subject":
				origSubject = h.Value
			case "message-id":
				origMessageID = h.Value
			case "references":
				origReferences = h.Value
			}
		}
	}

	explicitFrom := strings.TrimSpace(common.ParseStringArg(request.GetArguments(), "from", ""))
	var recipients []string
	if explicitFrom == "" {
		var recipErr error
		recipients, recipErr = replyRecipientAddresses(origMsg)
		if recipErr != nil {
			return mcp.NewToolResultError(fmt.Sprintf("authenticated account %s cannot send as (from omitted): %s; pass from", accountLabel(resolvedAccountLabel(request, deps)), recipErr.Error())), nil
		}
	}
	sender, errResult := resolveSenderForTool(ctx, request, deps, svc, explicitFrom == "", recipients)
	if errResult != nil {
		return errResult, nil
	}

	replyTo := origFrom
	if to := common.ParseStringArg(request.GetArguments(), "to", ""); to != "" {
		replyTo = to
	}

	replyAll := common.ParseBoolArg(request.GetArguments(), "reply_all", false)

	var cc string
	if replyAll {
		var ccList []string
		if origTo != "" {
			ccList = append(ccList, origTo)
		}
		if origCc != "" {
			ccList = append(ccList, origCc)
		}
		cc = strings.Join(ccList, ", ")
	}
	if ccOverride := common.ParseStringArg(request.GetArguments(), "cc", ""); ccOverride != "" {
		cc = ccOverride
	}

	subject := decodeSubject(origSubject)
	if !strings.HasPrefix(strings.ToLower(subject), "re:") {
		subject = "Re: " + subject
	}

	references := origMessageID
	if origReferences != "" {
		references = origReferences + " " + origMessageID
	}

	emailMsg := EmailMessage{
		To:      replyTo,
		Cc:      cc,
		From:    sender.FromHeader,
		ReplyTo: sender.ReplyTo,
		Subject: subject,
		Body:    body,
		ExtraHeaders: map[string]string{
			"References":  references,
			"In-Reply-To": origMessageID,
		},
	}

	attachments, err := loadEmailAttachments(request.GetArguments()["attachments"])
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	raw, err := buildEmailMessageWithAttachments(emailMsg, attachments)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	message := &gmail.Message{
		Raw:      raw,
		ThreadId: origMsg.ThreadId,
	}

	sent, err := svc.SendMessage(ctx, message)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":        sent.Id,
		"thread_id": sent.ThreadId,
		"labels":    sent.LabelIds,
	}
	putSenderReceipt(result, ConfirmSentSender(ctx, svc, sent.Id, sender))

	return common.MarshalToolResult(result)
}

// TestableGmailSpam marks messages or threads as spam (add SPAM, remove INBOX).
func TestableGmailSpam(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	return modifySpamLabels(ctx, request, deps, []string{"SPAM"}, []string{"INBOX"})
}

// TestableGmailNotSpam restores messages or threads from spam (remove SPAM, add INBOX).
func TestableGmailNotSpam(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	return modifySpamLabels(ctx, request, deps, []string{"INBOX"}, []string{"SPAM"})
}

// TestableGmailTrash moves a message to trash.
func TestableGmailTrash(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	messageID, errResult := common.RequireStringArg(request.GetArguments(), "message_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	msg, err := svc.TrashMessage(ctx, messageID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":       msg.Id,
		"labelIds": msg.LabelIds,
		"success":  true,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailUntrash removes a message from trash.
func TestableGmailUntrash(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	messageID, errResult := common.RequireStringArg(request.GetArguments(), "message_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	msg, err := svc.UntrashMessage(ctx, messageID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":       msg.Id,
		"labelIds": msg.LabelIds,
		"success":  true,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailGetAttachment downloads an attachment.
func TestableGmailGetAttachment(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	messageID, errResult := common.RequireStringArg(request.GetArguments(), "message_id")
	if errResult != nil {
		return errResult, nil
	}

	attachmentID, errResult := common.RequireStringArg(request.GetArguments(), "attachment_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	attach, err := svc.GetAttachment(ctx, messageID, attachmentID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"attachment_id": attachmentID,
		"message_id":    messageID,
		"size":          attach.Size,
		"data":          attach.Data,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailListAttachments lists downloadable attachments on a message.
func TestableGmailListAttachments(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	messageID, errResult := common.RequireStringArg(request.GetArguments(), "message_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	msg, err := svc.GetMessage(ctx, messageID, "full")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	attachments := ExtractAttachments(msg.Payload)
	if attachments == nil {
		attachments = []map[string]any{}
	}
	result := map[string]any{
		"message_id":   messageID,
		"count":        len(attachments),
		"attachments":  attachments,
		"has_multiple": len(attachments) > 1,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailDownloadAttachment decodes a Gmail attachment and writes it to disk.
func TestableGmailDownloadAttachment(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	messageID, errResult := common.RequireStringArg(args, "message_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	msg, err := svc.GetMessage(ctx, messageID, "full")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	attachments := ExtractAttachments(msg.Payload)
	selection, selectErr := selectAttachment(attachments, common.ParseStringArg(args, "attachment_id", ""), common.ParseStringArg(args, "part_id", ""))
	if selectErr != nil {
		return mcp.NewToolResultError(selectErr.Error()), nil
	}

	attachmentID := selection.attachmentID
	attach, err := svc.GetAttachment(ctx, messageID, attachmentID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	// A passed-through token carries no metadata of its own, so the fetched
	// body's size is the only identifying signal available. Every branch that
	// labels such a token has to consult it: a part_id or a sole attachment
	// says which part the *caller* meant, not which part Gmail just served.
	switch {
	case selection.metadataSource == metadataSourcePending:
		if entry := resolveAttachmentBySize(attachments, attach.Size); entry != nil {
			selection.entry, selection.metadataSource = entry, metadataSourceSizeMatch
		} else {
			selection.metadataSource = metadataSourceNone
		}
	case selection.rematched && selection.entry != nil:
		// The caller named a part and supplied a token the listing does not
		// know. If the bytes are the wrong length for that part, the two
		// identifiers point at different attachments and writing the fetched
		// bytes under the named part's filename would mislabel real data.
		if listed := attachmentInt64(selection.entry, "size"); listed != attach.Size {
			return mcp.NewToolResultError(fmt.Sprintf(
				"attachment_id %q returned %d bytes, but %s is %d bytes; the two identifiers refer to different attachments",
				attachmentID, attach.Size, describeAttachment(selection.entry), listed)), nil
		}
	}
	selected := selection.entry

	data, err := decodeGmailAttachmentData(attach.Data)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	filename := sanitizeAttachmentFilename(attachmentString(selected, "filename"), "attachment-"+attachmentID)
	outputPath, err := resolveAttachmentOutputPath(args, filename)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	if err := writeAttachmentFile(outputPath, data, common.ParseBoolArg(args, "overwrite", false)); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	sum := sha256.Sum256(data)
	result := map[string]any{
		"message_id":     messageID,
		"attachment_id":  attachmentID,
		"filename":       filename,
		"mime_type":      attachmentString(selected, "mime_type"),
		"path":           outputPath,
		"size":           attach.Size,
		"bytes_written":  len(data),
		"sha256":         fmt.Sprintf("%x", sum),
		"overwrote_file": common.ParseBoolArg(args, "overwrite", false),
		// Never let the pass-through be silent: the caller has to be able to
		// tell a verified hit from a token Gmail no longer lists.
		"attachment_id_rematched": selection.rematched,
		"metadata_source":         selection.metadataSource,
	}
	if partID := attachmentString(selected, "part_id"); partID != "" {
		result["part_id"] = partID
	}

	return common.MarshalToolResult(result)
}

// Metadata provenance for a download, reported back to the caller as
// "metadata_source" so a recovered filename is never mistaken for a verified one.
const (
	// metadataSourceExact means the supplied attachment_id appeared in the
	// message's current attachment listing.
	metadataSourceExact = "exact"
	// metadataSourcePartID means metadata came from the caller's part_id.
	metadataSourcePartID = "part_id"
	// metadataSourceSole means the message has exactly one attachment, so the
	// selection was unambiguous.
	metadataSourceSole = "sole_attachment"
	// metadataSourceSizeMatch means metadata was recovered by matching the
	// fetched body's size against the listing.
	metadataSourceSizeMatch = "size_match"
	// metadataSourceNone means nothing identified the part; the filename falls
	// back to "attachment-<id>" and part_id is omitted.
	metadataSourceNone = "none"
	// metadataSourcePending is internal: the selection is resolvable only after
	// the body is fetched. It never reaches a response.
	metadataSourcePending = "pending_size_match"
)

// attachmentSelection is the outcome of resolving the caller's attachment_id /
// part_id arguments against the listing extracted from a fresh messages.get.
type attachmentSelection struct {
	// attachmentID is the token handed to the Gmail API.
	attachmentID string
	// entry is the listing row supplying filename/mime_type/part_id. It is nil
	// while metadataSource is metadataSourcePending, and stays nil when nothing
	// identifies the part.
	entry map[string]any
	// rematched reports that the caller's attachment_id was absent from the
	// current listing and was passed through to the API unchanged.
	rematched bool
	// metadataSource is one of the metadataSource* constants above.
	metadataSource string
}

// selectAttachment decides which attachment a download refers to.
//
// part_id is the durable handle: Gmail re-mints body.attachmentId on every
// users.messages.get, so an attachment_id from an earlier read never matches a
// freshly extracted listing. It does, however, remain valid at the API — a
// token superseded by two later reads still returned HTTP 200 and the correct
// bytes. Rejecting an unmatched token therefore failed every caller who
// followed the documented list-then-download flow (#204); such a token is now
// passed through for the Gmail API to arbitrate.
func selectAttachment(attachments []map[string]any, attachmentID string, partID string) (attachmentSelection, error) {
	if len(attachments) == 0 {
		return attachmentSelection{}, fmt.Errorf("message has no downloadable attachments")
	}

	// Resolve part_id first: it is authoritative, and it can supply metadata for
	// an attachment_id the current listing no longer knows about.
	var partEntry map[string]any
	if partID != "" {
		for _, attachment := range attachments {
			if attachmentString(attachment, "part_id") == partID {
				partEntry = attachment
				break
			}
		}
		if partEntry == nil {
			return attachmentSelection{}, fmt.Errorf("part_id %q was not found on message", partID)
		}
	}

	if attachmentID != "" {
		for _, attachment := range attachments {
			if attachmentString(attachment, "attachment_id") != attachmentID {
				continue
			}
			if partID != "" && attachmentString(attachment, "part_id") != partID {
				return attachmentSelection{}, fmt.Errorf("attachment_id %q is not on part_id %q", attachmentID, partID)
			}
			return attachmentSelection{
				attachmentID:   attachmentID,
				entry:          attachment,
				metadataSource: metadataSourceExact,
			}, nil
		}

		selection := attachmentSelection{attachmentID: attachmentID, rematched: true}
		switch {
		case partEntry != nil:
			selection.entry, selection.metadataSource = partEntry, metadataSourcePartID
		case len(attachments) == 1:
			selection.entry, selection.metadataSource = attachments[0], metadataSourceSole
		default:
			selection.metadataSource = metadataSourcePending
		}
		return selection, nil
	}

	if partEntry != nil {
		return attachmentSelection{
			attachmentID:   attachmentString(partEntry, "attachment_id"),
			entry:          partEntry,
			metadataSource: metadataSourcePartID,
		}, nil
	}

	if len(attachments) > 1 {
		return attachmentSelection{}, fmt.Errorf("message has %d attachments; provide part_id from gmail_list_attachments (part_id is stable, attachment_id is regenerated on every read)", len(attachments))
	}

	return attachmentSelection{
		attachmentID:   attachmentString(attachments[0], "attachment_id"),
		entry:          attachments[0],
		metadataSource: metadataSourceSole,
	}, nil
}

// resolveAttachmentBySize recovers the listing row for a passed-through
// attachment_id by matching the fetched body's size. It returns nil unless
// exactly one attachment has that size: two equally sized parts are genuinely
// ambiguous, and guessing would attach the wrong filename to real bytes.
func resolveAttachmentBySize(attachments []map[string]any, size int64) map[string]any {
	var match map[string]any
	for _, attachment := range attachments {
		if attachmentInt64(attachment, "size") != size {
			continue
		}
		if match != nil {
			return nil
		}
		match = attachment
	}
	return match
}

// describeAttachment names an attachment for an error message, preferring the
// durable handle and falling back to the filename when a part carries no part_id.
func describeAttachment(attachment map[string]any) string {
	if partID := attachmentString(attachment, "part_id"); partID != "" {
		return fmt.Sprintf("part_id %q", partID)
	}
	if filename := attachmentString(attachment, "filename"); filename != "" {
		return fmt.Sprintf("attachment %q", filename)
	}
	return "the message's only attachment"
}

func attachmentInt64(attachment map[string]any, key string) int64 {
	value, _ := attachment[key].(int64)
	return value
}

func attachmentString(attachment map[string]any, key string) string {
	value, _ := attachment[key].(string)
	return value
}

func decodeGmailAttachmentData(data string) ([]byte, error) {
	data = strings.TrimSpace(data)
	if data == "" {
		return []byte{}, nil
	}

	encodings := []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	}
	var lastErr error
	for _, encoding := range encodings {
		decoded, err := encoding.DecodeString(data)
		if err == nil {
			return decoded, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("failed to decode attachment data: %w", lastErr)
}

func resolveAttachmentOutputPath(args map[string]any, filename string) (string, error) {
	outputPath := common.ParseStringArg(args, "output_path", "")
	outputDir := common.ParseStringArg(args, "output_dir", "")
	if outputPath != "" && outputDir != "" {
		return "", fmt.Errorf("use output_path or output_dir, not both")
	}

	var path string
	switch {
	case outputPath != "":
		path = outputPath
	case outputDir != "":
		path = filepath.Join(outputDir, filename)
	default:
		path = filepath.Join(os.TempDir(), "gsuite-mcp-attachments", filename)
	}

	expanded, err := expandUserPath(path)
	if err != nil {
		return "", err
	}
	if strings.ContainsRune(expanded, 0) {
		return "", fmt.Errorf("output path contains an invalid NUL byte")
	}
	if expanded == "" {
		return "", fmt.Errorf("output path is required")
	}
	if !filepath.IsAbs(expanded) {
		expanded, err = filepath.Abs(expanded)
		if err != nil {
			return "", fmt.Errorf("resolve output path: %w", err)
		}
	}
	return filepath.Clean(expanded), nil
}

func expandUserPath(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
	}
	return path, nil
}

func sanitizeAttachmentFilename(filename string, fallback string) string {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = fallback
	}
	filename = strings.ReplaceAll(filename, "\\", "/")
	filename = filepath.Base(filename)
	filename = strings.Trim(filename, ". ")

	var b strings.Builder
	for _, r := range filename {
		switch r {
		case 0, '/', '\\':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}

	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" || cleaned == "." {
		return fallback
	}
	return cleaned
}

func writeAttachmentFile(path string, data []byte, overwrite bool) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Errorf("output path %q is a directory", path)
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("check output path %q: %w", path, err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	flags := os.O_WRONLY | os.O_CREATE
	if overwrite {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}

	file, err := os.OpenFile(path, flags, 0o600)
	if os.IsExist(err) {
		return fmt.Errorf("output file %q already exists; pass overwrite=true to replace it", path)
	}
	if err != nil {
		return fmt.Errorf("open output file %q: %w", path, err)
	}

	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write output file %q: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close output file %q: %w", path, err)
	}
	return nil
}

// TestableGmailArchive archives a message.
func TestableGmailArchive(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	return modifyMessageLabels(ctx, svc, request, nil, []string{"INBOX"})
}

// TestableGmailMarkRead marks a message as read.
func TestableGmailMarkRead(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	return modifyMessageLabels(ctx, svc, request, nil, []string{"UNREAD"})
}

// TestableGmailMarkUnread marks a message as unread.
func TestableGmailMarkUnread(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	return modifyMessageLabels(ctx, svc, request, []string{"UNREAD"}, nil)
}

// TestableGmailStar stars a message.
func TestableGmailStar(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	return modifyMessageLabels(ctx, svc, request, []string{"STARRED"}, nil)
}

// TestableGmailUnstar unstars a message.
func TestableGmailUnstar(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	return modifyMessageLabels(ctx, svc, request, nil, []string{"STARRED"})
}
