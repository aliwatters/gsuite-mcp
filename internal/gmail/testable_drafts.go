package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableGmailListDrafts lists all drafts.
func TestableGmailListDrafts(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	maxResults := common.ParseMaxResults(common.Args(request), common.GmailDefaultMaxResults, common.GmailMaxResultsLimit)
	pageToken := common.ParseStringArg(common.Args(request), "page_token", "")

	resp, err := svc.ListDrafts(ctx, maxResults, pageToken)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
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
func TestableGmailGetDraft(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	draftID, errResult := common.RequireStringArg(common.Args(request), "draft_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	format := common.ParseStringArg(common.Args(request), "format", "full")

	headerMode, errResult := parseHeaderMode(common.Args(request))
	if errResult != nil {
		return errResult, nil
	}
	bodyFormat, errResult := parseBodyFormat(common.Args(request))
	if errResult != nil {
		return errResult, nil
	}

	draft, err := svc.GetDraft(ctx, draftID, format)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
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
func TestableGmailUpdateDraft(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	const tool = "gmail_update_draft"
	draftID, errResult := common.RequireStringArg(common.Args(request), "draft_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, account, errResult := resolveGmailServiceForAccount(ctx, request, deps)
	if errResult != nil {
		return errResult, nil
	}

	existing, errResult := readDraftBeforeWrite(ctx, svc, tool, draftID)
	if errResult != nil {
		return errResult, nil
	}

	multipart, reason, err := draftIsMultipart(existing.Message)
	if err != nil {
		log.Printf("gmail: %s refused draft %s: cannot inspect MIME structure: %v", tool, draftID, err)
		return common.NewToolResultError(fmt.Sprintf("%s refused draft %s before update: cannot inspect the draft MIME structure: %v", tool, draftID, err)), nil
	}
	if multipart {
		log.Printf("gmail: %s refused multipart or attachment draft %s (%s)", tool, draftID, reason)
		return common.NewToolResultError(fmt.Sprintf(
			"%s refuses multipart or attachment draft %s (%s): updating it would rebuild the draft as plain text and silently drop its attachments and parts. Edit this draft in Gmail, or create a new draft with gmail_draft (which accepts attachments) and delete this one.",
			tool, draftID, reason,
		)), nil
	}

	if rejected := rejectMultipleFromHeaders(tool, draftID, account, existing.Message); rejected != nil {
		return rejected, nil
	}

	var sender OutboundSender
	if _, present := common.Args(request)["from"]; present {
		sender, errResult = resolveSenderForTool(ctx, request, svc, account)
		if errResult != nil {
			log.Printf("gmail: %s refused explicit from for draft %s on account %s: %s", tool, draftID, accountLabel(account), toolResultText(errResult))
		}
	} else {
		sender, errResult = existingDraftSender(ctx, svc, account, tool, draftID, existing.Message)
	}
	if errResult != nil {
		return errResult, nil
	}

	linkage, errResult := draftReplyLinkage(tool, draftID, existing.Message, common.Args(request))
	if errResult != nil {
		return errResult, nil
	}
	threadID := linkage.threadID
	args := common.Args(request)
	to, cc, bcc, errResult := draftUpdateRecipients(tool, draftID, existing.Message, args)
	if errResult != nil {
		return errResult, nil
	}
	raw, err := buildEmailMessage(EmailMessage{
		To:           to,
		Cc:           cc,
		Bcc:          bcc,
		From:         sender.FromHeader,
		ReplyTo:      sender.ReplyTo,
		Subject:      linkage.subject,
		Body:         common.ParseStringArg(args, "body", ""),
		ExtraHeaders: linkage.headers,
	})
	if err != nil {
		log.Printf("gmail: %s refused draft %s: cannot build updated message: %v", tool, draftID, err)
		return common.NewToolResultError(err.Error()), nil
	}

	updated, err := svc.UpdateDraft(ctx, draftID, &gmail.Draft{Id: draftID, Message: &gmail.Message{Raw: raw, ThreadId: threadID}})
	if err != nil {
		logOutboundAPIError(OperationDraftUpdate, account, err)
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result, errResult := finishDraftResult(ctx, svc, updated, sender, account, OperationDraftUpdate, threadID)
	if errResult != nil {
		return errResult, nil
	}
	verifyUpdatedRecipients(ctx, svc, draftID, result, to, cc, bcc)

	return common.MarshalToolResult(result)
}

func draftUpdateRecipients(tool, draftID string, msg *gmail.Message, args map[string]any) (string, string, string, *mcp.CallToolResult) {
	var out [3]string
	for i, f := range [3][2]string{{"to", "To"}, {"cc", "Cc"}, {"bcc", "Bcc"}} {
		v, err := updateRecipient(args, f[0], msg, f[1])
		if err != nil {
			log.Printf("gmail: %s refused draft %s: %v", tool, draftID, err)
			return "", "", "", common.NewToolResultError(fmt.Sprintf("%s refused draft %s: %v", tool, draftID, err))
		}
		out[i] = v
	}
	return out[0], out[1], out[2], nil
}

func updateRecipient(args map[string]any, key string, msg *gmail.Message, header string) (string, error) {
	if raw, ok := args[key]; ok && raw != nil {
		s, isStr := raw.(string)
		if !isStr {
			return "", fmt.Errorf("%s must be a string, got %T", key, raw)
		}
		return strings.TrimSpace(s), nil
	}
	v, _, err := draftHeaderValue(msg, header)
	if err != nil {
		return "", fmt.Errorf("cannot read stored %s: %w", header, err)
	}
	return strings.TrimSpace(unfoldRFC5322(v)), nil
}

// verifyUpdatedRecipients marks readback failed when To or Cc differs from the
// headers written by this update. Bcc is checked only if readback returns it.
func verifyUpdatedRecipients(ctx context.Context, svc GmailService, draftID string, result map[string]any, to, cc, bcc string) {
	if result["readback_status"] == ReadbackStatusFailed {
		return
	}
	draft, err := svc.GetDraft(ctx, draftID, "full")
	problems := recipientReadbackProblems(draft, err, to, cc, bcc)
	if len(problems) == 0 {
		return
	}
	detail := strings.Join(problems, "; ")
	log.Printf("gmail_update_draft readback mismatch for draft %s: %s", draftID, detail)
	result["readback_status"] = ReadbackStatusFailed
	if prev, _ := result["mismatch"].(string); prev != "" {
		detail = prev + "; " + detail
	}
	result["mismatch"] = detail
}

func recipientReadbackProblems(draft *gmail.Draft, err error, to, cc, bcc string) []string {
	if err != nil || draft == nil || draft.Message == nil {
		if err == nil {
			err = fmt.Errorf("updated draft has no message")
		}
		return []string{err.Error()}
	}
	var problems []string
	for _, c := range []struct {
		n, w string
		req  bool
	}{{"To", to, true}, {"Cc", cc, true}, {"Bcc", bcc, false}} {
		actual, present, herr := draftHeaderValue(draft.Message, c.n)
		want, got := strings.TrimSpace(c.w), strings.TrimSpace(actual)
		switch {
		case herr != nil:
			problems = append(problems, fmt.Sprintf("cannot read %s: %v", c.n, herr))
		case !present && c.req && want != "":
			problems = append(problems, fmt.Sprintf("%s lost (expected %q)", c.n, want))
		case present && !recipientsMatch(want, got):
			problems = append(problems, fmt.Sprintf("%s mismatch: expected %q, got %q", c.n, want, got))
		}
	}
	return problems
}

func recipientsMatch(expected, actual string) bool {
	if strings.EqualFold(expected, actual) {
		return true
	}
	want, e1 := mailboxesFromHeaderList(expected)
	got, e2 := mailboxesFromHeaderList(actual)
	return e1 == nil && e2 == nil && len(want) > 0 && slices.EqualFunc(want, got, strings.EqualFold)
}

// TestableGmailDeleteDraft deletes a draft.
func TestableGmailDeleteDraft(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	draftID, errResult := common.RequireStringArg(common.Args(request), "draft_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	err := svc.DeleteDraft(ctx, draftID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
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
func TestableGmailSendDraft(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	const tool = "gmail_send_draft"
	draftID, errResult := common.RequireStringArg(common.Args(request), "draft_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, account, errResult := resolveGmailServiceForAccount(ctx, request, deps)
	if errResult != nil {
		return errResult, nil
	}

	existing, errResult := readDraftBeforeWrite(ctx, svc, tool, draftID)
	if errResult != nil {
		return errResult, nil
	}

	if rejected := rejectMultipleFromHeaders(tool, draftID, account, existing.Message); rejected != nil {
		return rejected, nil
	}

	sender, errResult := existingDraftSender(ctx, svc, account, tool, draftID, existing.Message)
	if errResult != nil {
		return errResult, nil
	}

	sent, err := svc.SendDraft(ctx, &gmail.Draft{Id: draftID})
	if err != nil {
		logOutboundAPIError(OperationSendDraft, account, err)
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result, errResult := finishSentResult(ctx, svc, sent, sender, account, OperationSendDraft, draftID)
	if errResult != nil {
		return errResult, nil
	}

	return common.MarshalToolResult(result)
}

// TestableGmailDraft creates a new draft.
func TestableGmailDraft(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, account, errResult := resolveGmailServiceForAccount(ctx, request, deps)
	if errResult != nil {
		return errResult, nil
	}

	sender, errResult := resolveSenderForTool(ctx, request, svc, account)
	if errResult != nil {
		return errResult, nil
	}

	message, err := buildOutgoingMessage(common.Args(request), sender, common.ParseStringArg(common.Args(request), "thread_id", ""))
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}

	draft := &gmail.Draft{
		Message: message,
	}

	created, err := svc.CreateDraft(ctx, draft)
	if err != nil {
		logOutboundAPIError(OperationDraftCreate, account, err)
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result, errResult := finishDraftResult(ctx, svc, created, sender, account, OperationDraftCreate, common.ParseStringArg(common.Args(request), "thread_id", ""))
	if errResult != nil {
		return errResult, nil
	}

	return common.MarshalToolResult(result)
}

// readDraftBeforeWrite fetches the full draft a write tool is about to change.
// A read failure blocks the write.
func readDraftBeforeWrite(ctx context.Context, svc GmailService, tool, draftID string) (*gmail.Draft, *mcp.CallToolResult) {
	draft, err := svc.GetDraft(ctx, draftID, "full")
	if err != nil {
		log.Printf("gmail: %s cannot read draft %s before write: %v", tool, draftID, err)
		return nil, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: cannot read the existing draft before writing: Gmail API error: %v", tool, draftID, err))
	}
	if draft == nil {
		log.Printf("gmail: %s cannot read draft %s before write: Gmail returned no draft", tool, draftID)
		return nil, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: Gmail returned no draft", tool, draftID))
	}
	return draft, nil
}

// existingDraftSender re-validates the From header stored on a draft. No stored
// From keeps the account default. A stored From that cannot be parsed, is no
// longer the primary address or an accepted alias, or cannot be checked because
// ListSendAs failed is refused; it never falls back to the account default.
func existingDraftSender(ctx context.Context, svc GmailService, account, tool, draftID string, msg *gmail.Message) (OutboundSender, *mcp.CallToolResult) {
	header, present, err := draftHeaderValue(msg, "From")
	if err != nil {
		log.Printf("gmail: %s cannot read stored From on draft %s for account %s: %v", tool, draftID, accountLabel(account), err)
		return OutboundSender{}, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: cannot read its stored From header: %v", tool, draftID, err))
	}
	if !present {
		return OutboundSender{FromSource: FromSourceDefault}, nil
	}
	header = strings.TrimSpace(header)
	if header == "" {
		log.Printf("gmail: %s refused draft %s for account %s: stored From header is present but blank", tool, draftID, accountLabel(account))
		return OutboundSender{}, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: stored From header is present but blank, so the sender cannot be verified%s", tool, draftID, existingFromHint(tool)))
	}
	address, err := mailboxFromHeaderValue(header)
	if err != nil {
		log.Printf("gmail: %s refused draft %s for account %s: stored From %q: %v", tool, draftID, accountLabel(account), header, err)
		return OutboundSender{}, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: stored From header %q does not identify a mailbox (%v)%s", tool, draftID, header, err, existingFromHint(tool)))
	}
	sender, err := ResolveOutboundSender(ctx, svc, SenderRequest{
		Account:      account,
		ExplicitFrom: address,
		FromSupplied: true,
	})
	if err != nil {
		log.Printf("gmail: %s refused draft %s for account %s: stored From %s failed send-as re-validation: %v", tool, draftID, accountLabel(account), address, err)
		_, failure := senderCallResult(OutboundSender{}, err)
		return OutboundSender{}, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: stored From %s failed send-as re-validation: %s%s", tool, draftID, address, toolResultText(failure), existingFromHint(tool)))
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

// draftIsMultipart reports whether a draft message is multipart or a single-part
// attachment, from either its parsed payload or its raw RFC 822 form. Rebuilding
// either as plain text would drop content. The reason names the evidence.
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
		if strings.TrimSpace(p.Filename) != "" {
			return true, fmt.Sprintf("single-part attachment %q", p.Filename), nil
		}
		for _, h := range p.Headers {
			if h == nil {
				continue
			}
			if strings.EqualFold(h.Name, "Content-Type") && isMultipartType(h.Value) {
				return true, fmt.Sprintf("Content-Type %s", strings.TrimSpace(h.Value)), nil
			}
			if strings.EqualFold(h.Name, "Content-Disposition") && isAttachmentDisposition(h.Value) {
				return true, fmt.Sprintf("Content-Disposition %s", strings.TrimSpace(h.Value)), nil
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
	if cd := headers.Get("Content-Disposition"); isAttachmentDisposition(cd) {
		return true, fmt.Sprintf("raw Content-Disposition %s", strings.TrimSpace(cd)), nil
	}
	return false, "", nil
}

// isAttachmentDisposition reports whether a Content-Disposition value declares
// an attachment, ignoring case and parameters such as filename.
func isAttachmentDisposition(value string) bool {
	disposition, _, _ := strings.Cut(value, ";")
	return strings.EqualFold(strings.TrimSpace(disposition), "attachment")
}

func isMultipartType(value string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "multipart/")
}

// draftHeaderValue returns a header from the draft and whether it is present.
// A header present in the payload is authoritative, even when blank; the
// decoded raw message is consulted only when the payload does not carry it.
func draftHeaderValue(msg *gmail.Message, name string) (value string, present bool, err error) {
	if msg == nil {
		return "", false, nil
	}
	if msg.Payload != nil {
		for _, h := range msg.Payload.Headers {
			if h != nil && strings.EqualFold(h.Name, name) {
				return h.Value, true, nil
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
	values, ok := headers[textproto.CanonicalMIMEHeaderKey(name)]
	if !ok || len(values) == 0 {
		return "", false, nil
	}
	return values[0], true, nil
}

// rejectMultipleFromHeaders refuses a draft that carries more than one From
// header in its payload or in its decoded raw message. Checking either source
// happens before sender lookup so the first From is not treated as authoritative.
func rejectMultipleFromHeaders(tool, draftID, account string, msg *gmail.Message) *mcp.CallToolResult {
	if msg == nil {
		return nil
	}
	var problems []string
	if n := countPayloadHeaders(msg, "From"); n > 1 {
		problems = append(problems, fmt.Sprintf("%d in payload headers", n))
	}
	rawCount, err := countRawHeaders(msg.Raw, "From")
	if err != nil {
		if len(problems) == 0 {
			log.Printf("gmail: %s cannot read stored From headers on draft %s for account %s: %v", tool, draftID, accountLabel(account), err)
			return common.NewToolResultError(fmt.Sprintf("%s refused draft %s: cannot read its stored From headers: %v", tool, draftID, err))
		}
		log.Printf("gmail: %s cannot read raw From headers on draft %s for account %s: %v", tool, draftID, accountLabel(account), err)
	} else if rawCount > 1 {
		problems = append(problems, fmt.Sprintf("%d in the raw message", rawCount))
	}
	if len(problems) == 0 {
		return nil
	}
	detail := strings.Join(problems, " and ")
	log.Printf("gmail: %s refused draft %s for account %s: multiple separate From headers (%s)", tool, draftID, accountLabel(account), detail)
	return common.NewToolResultError(fmt.Sprintf(
		"%s refused draft %s: found multiple separate From headers (%s). A draft must have one From header so the sender can be verified",
		tool, draftID, detail,
	))
}

func countPayloadHeaders(msg *gmail.Message, name string) int {
	if msg == nil || msg.Payload == nil {
		return 0
	}
	n := 0
	for _, h := range msg.Payload.Headers {
		if h != nil && strings.EqualFold(h.Name, name) {
			n++
		}
	}
	return n
}

func countRawHeaders(raw, name string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	headers, err := rawMessageHeaders(raw)
	if err != nil {
		return 0, err
	}
	return len(headers[textproto.CanonicalMIMEHeaderKey(name)]), nil
}

// replyLinkage is the thread state carried from an existing draft into its update.
type replyLinkage struct {
	threadID string
	subject  string
	headers  map[string]string
}

// draftReplyLinkage keeps a reply draft in its conversation. Gmail threads a
// message by In-Reply-To/References plus a matching Subject, so those headers
// are carried forward, an omitted or blank subject keeps the stored one, and a
// changed subject on a draft carrying In-Reply-To or References is refused
// before any write. ThreadId alone does not lock the subject: Gmail assigns a
// ThreadId to every draft, including ones that are not replies.
func draftReplyLinkage(tool, draftID string, msg *gmail.Message, args map[string]any) (replyLinkage, *mcp.CallToolResult) {
	link := replyLinkage{}
	if msg != nil {
		link.threadID = msg.ThreadId
	}
	readHeader := func(name string) (string, bool, *mcp.CallToolResult) {
		value, present, err := draftHeaderValue(msg, name)
		if err != nil {
			log.Printf("gmail: %s refused draft %s: cannot read stored %s: %v", tool, draftID, name, err)
			return "", false, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: cannot read its stored %s header: %v", tool, draftID, name, err))
		}
		return value, present, nil
	}
	for _, name := range []string{"In-Reply-To", "References"} {
		value, _, errResult := readHeader(name)
		if errResult != nil {
			return replyLinkage{}, errResult
		}
		// Unfold before the CR/LF check so a legitimate RFC 5322 fold
		// (CRLF or LF followed by space or tab) is accepted and a bare
		// line break is still rejected.
		value = strings.TrimSpace(unfoldRFC5322(value))
		if value == "" {
			continue
		}
		if err := validateHeaderValue(name, value); err != nil {
			log.Printf("gmail: %s refused draft %s: stored %s %q: %v", tool, draftID, name, value, err)
			return replyLinkage{}, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: stored %s header is invalid: %v", tool, draftID, name, err))
		}
		if link.headers == nil {
			link.headers = map[string]string{}
		}
		link.headers[name] = value
	}
	storedRaw, _, errResult := readHeader("Subject")
	if errResult != nil {
		return replyLinkage{}, errResult
	}
	stored := strings.TrimSpace(decodeSubject(storedRaw))
	rawRequested := common.ParseStringArg(args, "subject", "")
	if err := validateHeaderValue("subject", rawRequested); err != nil {
		log.Printf("gmail: %s refused draft %s: supplied subject %q: %v", tool, draftID, rawRequested, err)
		return replyLinkage{}, common.NewToolResultError(fmt.Sprintf("%s refused draft %s: %v", tool, draftID, err))
	}
	requested := strings.TrimSpace(rawRequested)
	linked := link.threadID != "" || link.headers != nil
	switch {
	case requested == "":
		if linked {
			link.subject = stored
		}
	case link.headers != nil && requested != stored:
		log.Printf("gmail: %s refused reply draft %s: subject change %q -> %q would break thread linkage", tool, draftID, stored, requested)
		return replyLinkage{}, common.NewToolResultError(fmt.Sprintf(
			"%s refused reply draft %s: changing the subject from %q to %q breaks Gmail thread linkage (Gmail threads replies by In-Reply-To/References and a matching Subject). Omit subject to keep it, or create a new draft with gmail_draft for a new conversation.",
			tool, draftID, stored, requested,
		))
	default:
		link.subject = requested
	}
	return link, nil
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
