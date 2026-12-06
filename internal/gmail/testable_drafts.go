package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"net/mail"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"
)

// TestableGmailListDrafts lists all drafts.
func TestableGmailListDrafts(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	maxResults := common.ParseMaxResults(request.GetArguments(), common.GmailDefaultMaxResults, common.GmailMaxResultsLimit)
	pageToken := common.ParseStringArg(request.GetArguments(), "page_token", "")

	resp, err := svc.ListDrafts(ctx, maxResults, pageToken)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	type draftInfo struct {
		ID        string `json:"id"`
		MessageID string `json:"message_id,omitempty"`
		ThreadID  string `json:"thread_id,omitempty"`
		Snippet   string `json:"snippet,omitempty"`
	}

	drafts := make([]draftInfo, 0, len(resp.Drafts))
	for _, draft := range resp.Drafts {
		info := draftInfo{ID: draft.Id}
		if draft.Message != nil {
			info.MessageID = draft.Message.Id
			info.ThreadID = draft.Message.ThreadId
			info.Snippet = draft.Message.Snippet
		}
		drafts = append(drafts, info)
	}

	result := map[string]any{
		"drafts":          drafts,
		"count":           len(drafts),
		"next_page_token": resp.NextPageToken,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailGetDraft retrieves a draft by ID.
func TestableGmailGetDraft(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	draftID, errResult := common.RequireStringArg(request.GetArguments(), "draft_id")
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

	draft, err := svc.GetDraft(ctx, draftID, format)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id": draft.Id,
	}

	if draft.Message != nil {
		result["message"] = FormatMessageWithOptions(draft.Message, FormatMessageOptions{BodyFormat: bodyFormat, HeaderMode: headerMode})
	}

	return common.MarshalToolResult(result)
}

// TestableGmailUpdateDraft replaces the content of an existing plain-text draft.
// It reads the draft before any write: multipart drafts are refused so
// attachments are never dropped, the thread is preserved, and the stored From is
// re-validated against the send-as list when from is omitted.
func TestableGmailUpdateDraft(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	const tool = "gmail_update_draft"
	draftID, errResult := common.RequireStringArg(request.GetArguments(), "draft_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	existing, errResult := readDraftBeforeWrite(ctx, svc, tool, draftID)
	if errResult != nil {
		return errResult, nil
	}

	multipart, reason, err := draftIsMultipart(existing.Message)
	if err != nil {
		log.Printf("gmail: %s refused draft %s: cannot inspect MIME structure: %v", tool, draftID, err)
		return mcp.NewToolResultError(fmt.Sprintf("%s refused draft %s before update: cannot inspect the draft MIME structure: %v", tool, draftID, err)), nil
	}
	if multipart {
		log.Printf("gmail: %s refused multipart draft %s (%s)", tool, draftID, reason)
		return mcp.NewToolResultError(fmt.Sprintf(
			"%s refuses multipart draft %s (%s): updating it would rebuild the draft as plain text and silently drop its attachments and parts. Edit this draft in Gmail, or create a new draft with gmail_draft (which accepts attachments) and delete this one.",
			tool, draftID, reason,
		)), nil
	}

	var sender OutboundSender
	if _, present := request.GetArguments()["from"]; present {
		sender, errResult = resolveSenderForTool(ctx, request, deps, svc, false, nil)
	} else {
		sender, errResult = existingDraftSender(ctx, request, deps, svc, tool, draftID, existing.Message)
	}
	if errResult != nil {
		return errResult, nil
	}

	threadID := ""
	if existing.Message != nil {
		threadID = existing.Message.ThreadId
	}
	args := request.GetArguments()
	subject := common.ParseStringArg(args, "subject", "")
	replyHeaders, storedSubject, err := draftReplyThreadHeaders(existing.Message)
	if err != nil {
		log.Printf("gmail: %s cannot read reply headers for draft %s: %v", tool, draftID, err)
		return mcp.NewToolResultError(fmt.Sprintf("%s refused draft %s: cannot read the draft's reply headers: %v", tool, draftID, err)), nil
	}
	if len(replyHeaders) > 0 {
		if subject != "" && subject != storedSubject {
			log.Printf("gmail: %s refused a subject change on reply draft %s: requested %q, stored %q", tool, draftID, subject, storedSubject)
			return mcp.NewToolResultError(fmt.Sprintf("%s cannot change the subject of reply draft %s while keeping it in its thread. Omit subject or use the existing subject.", tool, draftID)), nil
		}
		subject = storedSubject
	}
	raw, err := buildEmailMessage(EmailMessage{
		To:           common.ParseStringArg(args, "to", ""),
		Cc:           common.ParseStringArg(args, "cc", ""),
		Bcc:          common.ParseStringArg(args, "bcc", ""),
		From:         sender.FromHeader,
		ReplyTo:      sender.ReplyTo,
		Subject:      subject,
		Body:         common.ParseStringArg(args, "body", ""),
		ExtraHeaders: replyHeaders,
	})
	if err != nil {
		log.Printf("gmail: %s cannot build replacement for draft %s: %v", tool, draftID, err)
		return mcp.NewToolResultError(err.Error()), nil
	}

	updated, err := svc.UpdateDraft(ctx, draftID, &gmail.Draft{Id: draftID, Message: &gmail.Message{Raw: raw, ThreadId: threadID}})
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":         updated.Id,
		"message_id": "",
		"thread_id":  threadID,
	}
	if updated.Message != nil {
		result["message_id"] = updated.Message.Id
		if updated.Message.ThreadId != "" {
			result["thread_id"] = updated.Message.ThreadId
		}
	}
	putSenderReceipt(result, ConfirmDraftSender(ctx, svc, updated.Id, sender))

	return common.MarshalToolResult(result)
}

// Gmail uses the reply headers and matching subject together with ThreadId to
// keep the replacement message in the existing conversation.
func draftReplyThreadHeaders(msg *gmail.Message) (map[string]string, string, error) {
	if msg == nil || msg.ThreadId == "" {
		return nil, "", nil
	}
	var rawHeaders mail.Header
	if msg.Raw != "" {
		var err error
		rawHeaders, err = rawMessageHeaders(msg.Raw)
		if err != nil {
			return nil, "", err
		}
	}
	headerValue := func(name string) string {
		value := messageHeaderValue(msg, name)
		if value == "" {
			value = rawHeaders.Get(name)
		}
		return strings.TrimSpace(unfoldRFC5322(value))
	}
	headers := make(map[string]string, 2)
	for _, name := range []string{"In-Reply-To", "References"} {
		if value := headerValue(name); value != "" {
			headers[name] = value
		}
	}
	return headers, decodeSubject(headerValue("Subject")), nil
}

// TestableGmailDeleteDraft deletes a draft.
func TestableGmailDeleteDraft(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	draftID, errResult := common.RequireStringArg(request.GetArguments(), "draft_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	err := svc.DeleteDraft(ctx, draftID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":      draftID,
		"deleted": true,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailSendDraft sends a draft after re-validating its stored From
// header against the send-as list. A From that is no longer the primary address
// or an accepted alias blocks the send.
func TestableGmailSendDraft(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	const tool = "gmail_send_draft"
	draftID, errResult := common.RequireStringArg(request.GetArguments(), "draft_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	existing, errResult := readDraftBeforeWrite(ctx, svc, tool, draftID)
	if errResult != nil {
		return errResult, nil
	}

	sender, errResult := existingDraftSender(ctx, request, deps, svc, tool, draftID, existing.Message)
	if errResult != nil {
		return errResult, nil
	}

	sent, err := svc.SendDraft(ctx, &gmail.Draft{Id: draftID})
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

// TestableGmailDraft creates a new draft.
func TestableGmailDraft(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	sender, errResult := resolveSenderForTool(ctx, request, deps, svc, false, nil)
	if errResult != nil {
		return errResult, nil
	}

	message, err := buildOutgoingMessage(request.GetArguments(), sender, common.ParseStringArg(request.GetArguments(), "thread_id", ""))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	draft := &gmail.Draft{
		Message: message,
	}

	created, err := svc.CreateDraft(ctx, draft)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":         created.Id,
		"message_id": "",
	}
	if created.Message != nil {
		result["message_id"] = created.Message.Id
	}
	putSenderReceipt(result, ConfirmDraftSender(ctx, svc, created.Id, sender))

	return common.MarshalToolResult(result)
}

// readDraftBeforeWrite fetches the full draft a write tool is about to change.
// A read failure blocks the write.
func readDraftBeforeWrite(ctx context.Context, svc GmailService, tool, draftID string) (*gmail.Draft, *mcp.CallToolResult) {
	draft, err := svc.GetDraft(ctx, draftID, "full")
	if err != nil {
		log.Printf("gmail: %s cannot read draft %s before write: %v", tool, draftID, err)
		return nil, mcp.NewToolResultError(fmt.Sprintf("%s refused draft %s: cannot read the existing draft before writing: Gmail API error: %v", tool, draftID, err))
	}
	if draft == nil {
		log.Printf("gmail: %s cannot read draft %s before write: Gmail returned no draft", tool, draftID)
		return nil, mcp.NewToolResultError(fmt.Sprintf("%s refused draft %s: Gmail returned no draft", tool, draftID))
	}
	return draft, nil
}

// existingDraftSender re-validates the From header stored on a draft. No stored
// From keeps the account default. A stored From that cannot be parsed, is no
// longer the primary address or an accepted alias, or cannot be checked because
// ListSendAs failed is refused; it never falls back to the account default.
func existingDraftSender(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps, svc GmailService, tool, draftID string, msg *gmail.Message) (OutboundSender, *mcp.CallToolResult) {
	account := resolvedAccountLabel(request, deps)
	header, present, err := storedDraftFrom(msg)
	if err != nil {
		log.Printf("gmail: %s cannot read stored From on draft %s for account %s: %v", tool, draftID, accountLabel(account), err)
		return OutboundSender{}, mcp.NewToolResultError(fmt.Sprintf("%s refused draft %s: cannot read its stored From header: %v", tool, draftID, err))
	}
	if !present {
		return OutboundSender{FromSource: FromSourceDefault}, nil
	}
	address, err := mailboxFromHeaderValue(header)
	if err != nil {
		log.Printf("gmail: %s refused draft %s for account %s: stored From %q: %v", tool, draftID, accountLabel(account), header, err)
		return OutboundSender{}, mcp.NewToolResultError(fmt.Sprintf("%s refused draft %s: stored From header %q does not identify a mailbox (%v)%s", tool, draftID, header, err, existingFromHint(tool)))
	}
	sender, err := ResolveOutboundSender(ctx, svc, SenderRequest{
		Account:      account,
		ExplicitFrom: address,
		FromSupplied: true,
	})
	if err != nil {
		log.Printf("gmail: %s refused draft %s for account %s: stored From %s failed send-as re-validation: %v", tool, draftID, accountLabel(account), address, err)
		_, failure := senderCallResult(request, deps, OutboundSender{}, err)
		return OutboundSender{}, mcp.NewToolResultError(fmt.Sprintf("%s refused draft %s: stored From %s failed send-as re-validation: %s%s", tool, draftID, address, toolResultText(failure), existingFromHint(tool)))
	}
	sender.RequestedFrom = ""
	sender.FromSource = FromSourceExistingDraft
	return sender, nil
}

func existingFromHint(tool string) string {
	if tool == "gmail_update_draft" {
		return "; pass from to choose a verified sender"
	}
	return "; set a verified From on the draft (gmail_update_draft with from, or in Gmail for multipart drafts), then send it"
}

// draftIsMultipart reports whether a draft message is multipart, from either its
// parsed payload or its raw RFC 822 form. The reason names the evidence.
func draftIsMultipart(msg *gmail.Message) (bool, string, error) {
	if msg == nil {
		return false, "", nil
	}
	if p := msg.Payload; p != nil {
		if isMultipartType(p.MimeType) {
			return true, fmt.Sprintf("payload MIME type %s", p.MimeType), nil
		}
		if len(p.Parts) > 0 {
			return true, fmt.Sprintf("payload has %d MIME parts", len(p.Parts)), nil
		}
		for _, h := range p.Headers {
			if h != nil && strings.EqualFold(h.Name, "Content-Type") && isMultipartType(h.Value) {
				return true, fmt.Sprintf("Content-Type %s", strings.TrimSpace(h.Value)), nil
			}
		}
	}
	if msg.Raw == "" {
		return false, "", nil
	}
	headers, err := rawMessageHeaders(msg.Raw)
	if err != nil {
		return false, "", err
	}
	if ct := headers.Get("Content-Type"); isMultipartType(ct) {
		return true, fmt.Sprintf("raw Content-Type %s", strings.TrimSpace(ct)), nil
	}
	return false, "", nil
}

func isMultipartType(value string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "multipart/")
}

// storedDraftFrom distinguishes an absent From from a present empty field so
// only an absent field can use Gmail's default sender.
func storedDraftFrom(msg *gmail.Message) (string, bool, error) {
	if msg == nil {
		return "", false, nil
	}
	if msg.Payload != nil {
		for _, header := range msg.Payload.Headers {
			if header != nil && strings.EqualFold(header.Name, "From") {
				return header.Value, true, nil
			}
		}
	}
	if msg.Raw == "" {
		return "", false, nil
	}
	headers, err := rawMessageHeaders(msg.Raw)
	if err != nil {
		return "", false, err
	}
	if values := headers["From"]; len(values) > 0 {
		return values[0], true, nil
	}
	return "", false, nil
}

// rawMessageHeaders decodes a Gmail base64url raw message and parses its headers.
func rawMessageHeaders(raw string) (mail.Header, error) {
	decoded, err := base64.URLEncoding.DecodeString(raw)
	if err != nil {
		var rawErr error
		decoded, rawErr = base64.RawURLEncoding.DecodeString(raw)
		if rawErr != nil {
			return nil, fmt.Errorf("decode raw message: %w", err)
		}
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(decoded))
	if err != nil {
		return nil, fmt.Errorf("parse raw message headers: %w", err)
	}
	return parsed.Header, nil
}
