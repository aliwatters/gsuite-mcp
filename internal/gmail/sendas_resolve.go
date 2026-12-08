package gmail

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const (
	// FromSourceExplicit is an address the caller passed in from.
	FromSourceExplicit = "explicit"
	// FromSourceInboundRecipient is the single matching accepted alias that is not the account default.
	FromSourceInboundRecipient = "inbound_recipient"
	// FromSourceDefault means From is omitted and Gmail uses the account default.
	FromSourceDefault = "default"
	// FromSourceExistingDraft is the From header already stored on a draft,
	// re-validated against the send-as list before the draft is updated or sent.
	FromSourceExistingDraft = "existing_draft"

	// SenderStatusConfirmed means stored Gmail metadata From matches the selected address,
	// or Gmail stored a From when the caller left the sender implicit.
	// A Gmail normalization that still identifies the same mailbox stays confirmed and sets alias_rewritten.
	SenderStatusConfirmed = "confirmed"
	// SenderStatusUnconfirmed means the send was accepted but Gmail metadata did not confirm the sender.
	// This includes a failed or skipped readback and a missing, unparseable, or different From.
	SenderStatusUnconfirmed = "unconfirmed"
	// SenderStatusUnknown means metadata returned no From and the caller did not select one.
	SenderStatusUnknown = "unknown"

	// ReadbackStatusVerified means the Gmail metadata read succeeded.
	// It does not mean the stored sender matched the selected address.
	ReadbackStatusVerified = "verified"
	// ReadbackStatusFailed means the metadata read was attempted and failed.
	// Sender status is never confirmed, and readback status is never verified, in this case.
	ReadbackStatusFailed = "failed"
	// ReadbackStatusSkipped means metadata was not read, so the sender was not verified.
	ReadbackStatusSkipped = "skipped"

	// DeliveryStatusAcceptedByAPI means the Gmail API accepted the write.
	// It does not mean a recipient inbox delivered or displayed the message.
	DeliveryStatusAcceptedByAPI = "accepted_by_api"

	// OperationSend is gmail_send.
	OperationSend = "send"
	// OperationReply is gmail_reply.
	OperationReply = "reply"
	// OperationSendDraft is gmail_send_draft.
	OperationSendDraft = "send_draft"
	// OperationForward is gmail_forward.
	OperationForward = "forward"
	// OperationDraftCreate is gmail_draft.
	OperationDraftCreate = "draft_create"
	// OperationDraftUpdate is gmail_update_draft.
	OperationDraftUpdate = "draft_update"
)

// SenderRequest is the input to ResolveOutboundSender.
// DetectReplyAlias is set for replies that omit from. Compose and draft
// creation leave it false so an omitted from does not call ListSendAs.
// FromSupplied is true when the caller passed from, including a blank or
// invalid value. A supplied value is never treated as an omission.
type SenderRequest struct {
	Account          string
	ExplicitFrom     string
	FromSupplied     bool
	DetectReplyAlias bool
	ReplyRecipients  []string
}

// OutboundSender is a verified sender for one outbound message.
// An empty Address means the message omits From and Gmail uses the account default.
// Callers must not mutate send-as settings to apply it.
type OutboundSender struct {
	RequestedFrom string
	Address       string
	DisplayName   string
	ReplyTo       string
	FromHeader    string
	FromSource    string
}

// SenderReceipt is the sender metadata reported on outbound tool results.
// EffectiveFrom is taken only from Gmail's stored message, never copied from the request.
// DeliveryStatus records API acceptance only. ReadbackStatus is verified only after a successful metadata read.
// The receipt is returned to the caller and is not written to a local store.
type SenderReceipt struct {
	Account          string
	Operation        string
	RequestedFrom    string
	EffectiveFrom    string
	EffectiveSender  string
	EffectiveReplyTo string
	FromSource       string
	SenderStatus     string
	AliasRewritten   bool
	Mismatch         string
	DeliveryStatus   string
	Timestamp        string
	MessageID        string
	DraftID          string
	ThreadID         string
	ReadbackStatus   string
}

// OutboundReceiptMeta identifies the authenticated mailbox and the Gmail objects
// an outbound call just accepted. It travels on the tool result and is not stored.
type OutboundReceiptMeta struct {
	Account   string
	Operation string
	MessageID string
	DraftID   string
	ThreadID  string
}

// SendAsLookupError is a ListSendAs failure while resolving an outbound sender.
// The tool layer rewrites Err through the shared Gmail scope error formatter.
type SendAsLookupError struct {
	Account   string
	Requested string
	Err       error
}

func (e *SendAsLookupError) Error() string {
	return fmt.Sprintf("authenticated account %s cannot send as %s: %s", accountLabel(e.Account), requestedFromLabel(e.Requested), e.Err.Error())
}

func (e *SendAsLookupError) Unwrap() error { return e.Err }

// ResolveOutboundSender validates an explicit from address, or selects the
// single inbound alias for a reply, before any Gmail write. It calls ListSendAs
// only. It never calls UpdateSendAs, CreateSendAs, or VerifySendAs, and it does
// not fall back to the primary address when an explicit from is rejected or when
// ListSendAs fails. An empty alias list on a reply preserves the account default.
func ResolveOutboundSender(ctx context.Context, svc GmailSendAsService, req SenderRequest) (OutboundSender, error) {
	if svc == nil {
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: ListSendAs failed: gmail service is nil", accountLabel(req.Account), requestedFromLabel(req.ExplicitFrom))
	}
	if req.FromSupplied || req.ExplicitFrom != "" {
		return resolveSuppliedFrom(ctx, svc, req)
	}
	if !req.DetectReplyAlias {
		return OutboundSender{FromSource: FromSourceDefault}, nil
	}
	aliases, err := listSortedSendAs(ctx, svc)
	if err != nil {
		return OutboundSender{}, &SendAsLookupError{Account: req.Account, Requested: "", Err: err}
	}
	return resolveInboundSender(req.Account, aliases, req.ReplyRecipients)
}

// resolveSuppliedFrom validates the raw from value before trimming. A blank,
// non-address, or control-bearing value is rejected and never replaced with
// the account default.
func resolveSuppliedFrom(ctx context.Context, svc GmailSendAsService, req SenderRequest) (OutboundSender, error) {
	raw := req.ExplicitFrom
	if err := validateHeaderValue("from", raw); err != nil {
		log.Printf("gmail: rejecting from value for account %s: %v", accountLabel(req.Account), err)
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %q: %w", accountLabel(req.Account), raw, err)
	}
	explicit := strings.TrimSpace(raw)
	if explicit == "" {
		log.Printf("gmail: rejecting blank from value for account %s (value %q)", accountLabel(req.Account), raw)
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %q: from is blank", accountLabel(req.Account), raw)
	}
	address, err := parseRequestedFrom(explicit)
	if err != nil {
		if errors.Is(err, errUnparseableFrom) {
			return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: unknown", accountLabel(req.Account), explicit)
		}
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %w", accountLabel(req.Account), explicit, err)
	}
	aliases, err := listSortedSendAs(ctx, svc)
	if err != nil {
		return OutboundSender{}, &SendAsLookupError{Account: req.Account, Requested: explicit, Err: err}
	}
	return resolveExplicitSender(req.Account, explicit, address, aliases)
}

// ConfirmSentSender reads the From header Gmail stored for a sent message.
// A failed or skipped read never reports the sender as confirmed or the readback as verified.
func ConfirmSentSender(ctx context.Context, reader GmailMessageReader, messageID string, sender OutboundSender, meta OutboundReceiptMeta) SenderReceipt {
	if strings.TrimSpace(meta.MessageID) == "" {
		meta.MessageID = strings.TrimSpace(messageID)
	}
	if meta.Operation == "" {
		meta.Operation = OperationSend
	}
	receipt := newSenderReceipt(sender, meta)
	if reader == nil || strings.TrimSpace(messageID) == "" {
		log.Printf("gmail: %s metadata readback skipped for account %s message %q: missing message id or reader", receipt.Operation, accountLabel(receipt.Account), messageID)
		receipt.ReadbackStatus = ReadbackStatusSkipped
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	msg, err := reader.GetMessage(ctx, messageID, "metadata")
	if err == nil && (msg == nil || strings.TrimSpace(msg.Id) == "") {
		err = errors.New("Gmail metadata response has no message id")
	}
	if err != nil {
		log.Printf("gmail: %s metadata readback failed for account %s message %s: %v", receipt.Operation, accountLabel(receipt.Account), messageID, err)
		receipt.ReadbackStatus = ReadbackStatusFailed
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	receipt.ReadbackStatus = ReadbackStatusVerified
	if receipt.ThreadID == "" && msg.ThreadId != "" {
		receipt.ThreadID = msg.ThreadId
	}
	return applyStoredFromMessage(receipt, "message", messageID, msg, sender)
}

// ConfirmDraftSender reads the From header Gmail stored on a created or updated draft.
// A failed or skipped read never reports the sender as confirmed or the readback as verified.
func ConfirmDraftSender(ctx context.Context, drafts GmailDraftService, draftID string, sender OutboundSender, meta OutboundReceiptMeta) SenderReceipt {
	if strings.TrimSpace(meta.DraftID) == "" {
		meta.DraftID = strings.TrimSpace(draftID)
	}
	if meta.Operation == "" {
		meta.Operation = OperationDraftCreate
	}
	receipt := newSenderReceipt(sender, meta)
	if drafts == nil || strings.TrimSpace(draftID) == "" {
		log.Printf("gmail: %s metadata readback skipped for account %s draft %q: missing draft id or reader", receipt.Operation, accountLabel(receipt.Account), draftID)
		receipt.ReadbackStatus = ReadbackStatusSkipped
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	if strings.TrimSpace(receipt.MessageID) == "" {
		log.Printf("gmail: %s metadata readback skipped for account %s draft %s: missing written draft message id", receipt.Operation, accountLabel(receipt.Account), draftID)
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	draft, err := drafts.GetDraft(ctx, draftID, "metadata")
	if err != nil {
		log.Printf("gmail: %s metadata readback failed for account %s draft %s: %v", receipt.Operation, accountLabel(receipt.Account), draftID, err)
		receipt.ReadbackStatus = ReadbackStatusFailed
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	if draft == nil || draft.Message == nil {
		log.Printf("gmail: %s metadata readback failed for account %s draft %s: draft has no message", receipt.Operation, accountLabel(receipt.Account), draftID)
		receipt.ReadbackStatus = ReadbackStatusFailed
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	if draft.Message.Id != receipt.MessageID {
		log.Printf("gmail: %s metadata readback failed for account %s draft %s: read message %q, expected %q",
			receipt.Operation, accountLabel(receipt.Account), draftID, draft.Message.Id, receipt.MessageID)
		receipt.ReadbackStatus = ReadbackStatusFailed
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	receipt.ReadbackStatus = ReadbackStatusVerified
	if receipt.ThreadID == "" && draft.Message.ThreadId != "" {
		receipt.ThreadID = draft.Message.ThreadId
	}
	return applyStoredFromMessage(receipt, "draft", draftID, draft.Message, sender)
}

func resolveSenderForTool(ctx context.Context, request *mcp.CallToolRequest, svc GmailSendAsService, account string) (OutboundSender, *mcp.CallToolResult) {
	supplied, explicit, argErr := readExplicitFrom(common.Args(request))
	if argErr != nil {
		return rejectSuppliedFrom(account, explicit, argErr)
	}
	sender, err := ResolveOutboundSender(ctx, svc, SenderRequest{
		Account:      account,
		ExplicitFrom: explicit,
		FromSupplied: supplied,
	})
	return senderCallResult(sender, err)
}

// resolveReplySender lists send-as aliases before it parses reply recipient
// headers. An empty alias list, or a list with no accepted custom alias, keeps
// the legacy reply path even when To or Cc is malformed.
func resolveReplySender(ctx context.Context, request *mcp.CallToolRequest, svc GmailSendAsService, account string, origMsg *gmail.Message) (OutboundSender, *mcp.CallToolResult) {
	supplied, explicit, argErr := readExplicitFrom(common.Args(request))
	if argErr != nil {
		return rejectSuppliedFrom(account, explicit, argErr)
	}
	if supplied {
		sender, err := ResolveOutboundSender(ctx, svc, SenderRequest{
			Account:      account,
			ExplicitFrom: explicit,
			FromSupplied: true,
		})
		return senderCallResult(sender, err)
	}
	if svc == nil {
		return OutboundSender{}, common.NewToolResultError(fmt.Sprintf("authenticated account %s cannot send as (from omitted): ListSendAs failed: gmail service is nil", accountLabel(account)))
	}
	aliases, err := listSortedSendAs(ctx, svc)
	if err != nil {
		return senderCallResult(OutboundSender{}, &SendAsLookupError{Account: account, Requested: "", Err: err})
	}
	if !hasInboundAliasCandidate(aliases) {
		return OutboundSender{FromSource: FromSourceDefault}, nil
	}
	recipients, recipErr := replyRecipientAddresses(origMsg)
	if recipErr != nil {
		log.Printf("gmail: reply recipient headers for account %s: %v", accountLabel(account), recipErr)
		return OutboundSender{}, common.NewToolResultError(fmt.Sprintf(
			"authenticated account %s cannot send as (from omitted): %s; pass from",
			accountLabel(account), recipErr.Error(),
		))
	}
	sender, err := resolveInboundSender(account, aliases, recipients)
	return senderCallResult(sender, err)
}

func readExplicitFrom(args map[string]any) (supplied bool, value string, err error) {
	raw, present := args["from"]
	if !present {
		return false, "", nil
	}
	s, ok := raw.(string)
	if !ok {
		got := "nil"
		if raw != nil {
			got = fmt.Sprintf("%T", raw)
		}
		return true, "", fmt.Errorf("from must be a string, got %s", got)
	}
	if err := validateHeaderValue("from", s); err != nil {
		return true, s, err
	}
	if strings.TrimSpace(s) == "" {
		return true, s, fmt.Errorf("from is blank")
	}
	return true, strings.TrimSpace(s), nil
}

func rejectSuppliedFrom(account, raw string, err error) (OutboundSender, *mcp.CallToolResult) {
	label := fmt.Sprintf("%q", raw)
	if strings.Contains(err.Error(), "must be a string") {
		label = "(invalid from)"
	}
	log.Printf("gmail: rejecting from argument for account %s: %v", accountLabel(account), err)
	return OutboundSender{}, common.NewToolResultError(fmt.Sprintf(
		"authenticated account %s cannot send as %s: %s",
		accountLabel(account), label, err.Error(),
	))
}

func senderCallResult(sender OutboundSender, err error) (OutboundSender, *mcp.CallToolResult) {
	if err == nil {
		return sender, nil
	}
	if listErr, ok := errors.AsType[*SendAsLookupError](err); ok {
		base := gmailToolErrorForAccount(listErr.Account, auth.ScopeGmailSettingsBasic, listErr.Err)
		return OutboundSender{}, common.NewToolResultError(fmt.Sprintf(
			"authenticated account %s cannot send as %s: %s",
			accountLabel(listErr.Account), requestedFromLabel(listErr.Requested), toolResultText(base),
		))
	}
	return OutboundSender{}, common.NewToolResultError(err.Error())
}

func putSenderReceipt(result map[string]any, receipt SenderReceipt) {
	result["requested_from"] = receipt.RequestedFrom
	result["effective_from"] = receipt.EffectiveFrom
	result["sender_status"] = receipt.SenderStatus
	result["from_source"] = receipt.FromSource
	result["account"] = receipt.Account
	result["operation"] = receipt.Operation
	result["effective_sender"] = receipt.EffectiveSender
	result["effective_reply_to"] = receipt.EffectiveReplyTo
	result["alias_rewritten"] = receipt.AliasRewritten
	result["mismatch"] = receipt.Mismatch
	result["delivery_status"] = receipt.DeliveryStatus
	result["timestamp"] = receipt.Timestamp
	result["readback_status"] = receipt.ReadbackStatus
	if receipt.MessageID != "" {
		result["message_id"] = receipt.MessageID
	}
	if receipt.DraftID != "" {
		result["draft_id"] = receipt.DraftID
	}
	if receipt.ThreadID != "" {
		result["thread_id"] = receipt.ThreadID
	}
}

// logOutboundAPIError records an outbound Gmail write failure.
// Callers must pass the API error only, not the message body, raw MIME, or tokens.
func logOutboundAPIError(operation, account string, err error) {
	log.Printf("gmail: %s failed for account %s: %v", operation, accountLabel(account), err)
}

// finishSentResult builds the shared send/reply/forward/send-draft success payload
// and confirms the sender from stored metadata.
func finishSentResult(ctx context.Context, reader GmailMessageReader, sent *gmail.Message, sender OutboundSender, account, operation, draftID string) (map[string]any, *mcp.CallToolResult) {
	if sent == nil || strings.TrimSpace(sent.Id) == "" {
		log.Printf("gmail: %s for account %s returned no message id", operation, accountLabel(account))
		return nil, common.NewToolResultError("Gmail accepted the send request but returned no message; check Sent mail before resending")
	}
	result := map[string]any{
		"id":        sent.Id,
		"thread_id": sent.ThreadId,
		"labels":    sent.LabelIds,
	}
	putSenderReceipt(result, ConfirmSentSender(ctx, reader, sent.Id, sender, OutboundReceiptMeta{
		Account:   account,
		Operation: operation,
		MessageID: sent.Id,
		ThreadID:  sent.ThreadId,
		DraftID:   draftID,
	}))
	return result, nil
}

// finishDraftResult builds the shared draft create/update success payload
// and confirms the sender from stored draft metadata.
func finishDraftResult(ctx context.Context, drafts GmailDraftService, draft *gmail.Draft, sender OutboundSender, account, operation, fallbackThreadID string) (map[string]any, *mcp.CallToolResult) {
	if draft == nil || strings.TrimSpace(draft.Id) == "" {
		log.Printf("gmail: %s for account %s returned no draft id", operation, accountLabel(account))
		return nil, common.NewToolResultError("Gmail accepted the draft request but returned no draft")
	}
	threadID := fallbackThreadID
	messageID := ""
	if draft.Message != nil {
		messageID = draft.Message.Id
		if draft.Message.ThreadId != "" {
			threadID = draft.Message.ThreadId
		}
	}
	result := map[string]any{
		"id":         draft.Id,
		"message_id": messageID,
		"thread_id":  threadID,
	}
	putSenderReceipt(result, ConfirmDraftSender(ctx, drafts, draft.Id, sender, OutboundReceiptMeta{
		Account:   account,
		Operation: operation,
		MessageID: messageID,
		DraftID:   draft.Id,
		ThreadID:  threadID,
	}))
	return result, nil
}

func newSenderReceipt(sender OutboundSender, meta OutboundReceiptMeta) SenderReceipt {
	source := sender.FromSource
	if source == "" {
		source = FromSourceDefault
	}
	return SenderReceipt{
		Account:        meta.Account,
		Operation:      meta.Operation,
		RequestedFrom:  sender.RequestedFrom,
		FromSource:     source,
		SenderStatus:   SenderStatusUnknown,
		DeliveryStatus: DeliveryStatusAcceptedByAPI,
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
		MessageID:      meta.MessageID,
		DraftID:        meta.DraftID,
		ThreadID:       meta.ThreadID,
		ReadbackStatus: ReadbackStatusSkipped,
	}
}

func applyStoredFromMessage(receipt SenderReceipt, kind, id string, msg *gmail.Message, sender OutboundSender) SenderReceipt {
	storedSender, senderErr := storedSenderAddress(msg)
	if senderErr != nil {
		log.Printf("gmail: stored Sender metadata for account %s %s %s: %v", accountLabel(receipt.Account), kind, id, senderErr)
	} else {
		receipt.EffectiveSender = storedSender
	}
	replyTo, replyErr := storedReplyTo(msg)
	if replyErr != nil {
		log.Printf("gmail: stored Reply-To metadata for %s %s: %v", kind, id, replyErr)
	} else {
		receipt.EffectiveReplyTo = replyTo
	}
	stored, err := messageFromAddress(msg)
	if err != nil {
		log.Printf("gmail: stored From metadata for %s %s: %v", kind, id, err)
		receipt.SenderStatus = unparsedSenderStatus(sender)
		return receipt
	}
	receipt = applyStoredFrom(receipt, stored, sender)
	noteSenderDivergence(receipt)
	return receipt
}

func unparsedSenderStatus(sender OutboundSender) string {
	if strings.TrimSpace(sender.Address) == "" {
		return SenderStatusUnknown
	}
	return SenderStatusUnconfirmed
}

func applyStoredFrom(receipt SenderReceipt, stored string, sender OutboundSender) SenderReceipt {
	receipt.EffectiveFrom = stored
	selected := strings.TrimSpace(sender.Address)
	switch {
	case stored == "":
		if selected != "" {
			receipt.SenderStatus = SenderStatusUnconfirmed
		} else {
			receipt.SenderStatus = SenderStatusUnknown
		}
	case selected == "" || mailboxesMatch(stored, selected):
		receipt.SenderStatus = SenderStatusConfirmed
		if selected != "" {
			receipt.AliasRewritten, receipt.Mismatch = normalizationNote(stored, selected)
		}
	default:
		receipt.SenderStatus = SenderStatusUnconfirmed
		receipt.AliasRewritten = true
		receipt.Mismatch = fmt.Sprintf("Gmail stored From %s, which differs from the selected sender %s", stored, selected)
	}
	return receipt
}

// mailboxesMatch reports whether two mailbox addresses are the same sender.
// Gmail.com addresses match across case, dots in the local part, and the googlemail.com domain.
// Plus tags are preserved, so user+tag@gmail.com is not the same identity as user@gmail.com.
func mailboxesMatch(stored, selected string) bool {
	stored = strings.TrimSpace(stored)
	selected = strings.TrimSpace(selected)
	if strings.EqualFold(stored, selected) {
		return true
	}
	return canonicalMailbox(stored) == canonicalMailbox(selected)
}

func normalizationNote(stored, selected string) (bool, string) {
	if stored == selected {
		return false, ""
	}
	return true, fmt.Sprintf("Gmail normalized the sender address from %s to %s", selected, stored)
}

func canonicalMailbox(addr string) string {
	addr = strings.ToLower(strings.TrimSpace(addr))
	local, domain, ok := strings.Cut(addr, "@")
	if !ok || local == "" || domain == "" || strings.Contains(domain, "@") {
		return addr
	}
	if domain == "googlemail.com" {
		domain = "gmail.com"
	}
	if domain == "gmail.com" {
		head, tail, plus := strings.Cut(local, "+")
		if plus {
			local = strings.ReplaceAll(head, ".", "") + "+" + tail
		} else {
			local = strings.ReplaceAll(local, ".", "")
		}
	}
	return local + "@" + domain
}

func noteSenderDivergence(receipt SenderReceipt) {
	if !receipt.AliasRewritten {
		return
	}
	log.Printf("gmail: %s sender readback for account %s message %s draft %s: sender_status=%s alias_rewritten=%t mismatch=%s",
		receipt.Operation, accountLabel(receipt.Account), receipt.MessageID, receipt.DraftID, receipt.SenderStatus, receipt.AliasRewritten, receipt.Mismatch)
}

var errUnparseableFrom = errors.New("unparseable from")

func parseRequestedFrom(raw string) (string, error) {
	if err := validateHeaderValue("from", raw); err != nil {
		return "", err
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil || addr == nil || strings.TrimSpace(addr.Address) == "" {
		return "", errUnparseableFrom
	}
	if err := validateHeaderValue("from", addr.Address); err != nil {
		return "", err
	}
	return addr.Address, nil
}

func listSortedSendAs(ctx context.Context, svc GmailSendAsService) ([]*gmail.SendAs, error) {
	aliases, err := svc.ListSendAs(ctx)
	if err != nil {
		return nil, err
	}
	return sortedSendAs(aliases), nil
}

func sortedSendAs(in []*gmail.SendAs) []*gmail.SendAs {
	out := make([]*gmail.SendAs, 0, len(in))
	for _, sa := range in {
		if sa != nil && strings.TrimSpace(sa.SendAsEmail) != "" {
			out = append(out, sa)
		}
	}
	slices.SortFunc(out, func(a, b *gmail.SendAs) int {
		return cmp.Compare(strings.ToLower(a.SendAsEmail), strings.ToLower(b.SendAsEmail))
	})
	return out
}

func resolveExplicitSender(account, requested, address string, aliases []*gmail.SendAs) (OutboundSender, error) {
	match := findSendAs(aliases, address)
	if match == nil {
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %s", accountLabel(account), requested, unmatchedReason(address))
	}
	if !isAcceptedSendAs(match) {
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %s", accountLabel(account), requested, unverifiedReason(match.VerificationStatus))
	}
	return senderFromAlias(account, requested, match, FromSourceExplicit)
}

func resolveInboundSender(account string, aliases []*gmail.SendAs, recipients []string) (OutboundSender, error) {
	if len(aliases) == 0 {
		return OutboundSender{FromSource: FromSourceDefault}, nil
	}
	recipientSet := make(map[string]struct{}, len(recipients))
	for _, recipient := range recipients {
		key := strings.ToLower(strings.TrimSpace(recipient))
		if key != "" {
			recipientSet[key] = struct{}{}
		}
	}
	var matched []string
	var chosen *gmail.SendAs
	seen := make(map[string]struct{})
	for _, sa := range aliases {
		if !isInboundAliasCandidate(sa) {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(sa.SendAsEmail))
		if _, ok := recipientSet[key]; !ok {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		matched = append(matched, sa.SendAsEmail)
		chosen = sa
	}
	switch len(matched) {
	case 0:
		return OutboundSender{FromSource: FromSourceDefault}, nil
	case 1:
		if chosen.IsDefault {
			return OutboundSender{FromSource: FromSourceDefault}, nil
		}
		return senderFromAlias(account, "", chosen, FromSourceInboundRecipient)
	default:
		return OutboundSender{}, fmt.Errorf("authenticated account %s matched multiple accepted send-as aliases (%s); pass from to select the sender", accountLabel(account), strings.Join(matched, ", "))
	}
}

func senderFromAlias(account, requested string, sa *gmail.SendAs, source string) (OutboundSender, error) {
	header, err := formatFromHeader(sa.DisplayName, sa.SendAsEmail)
	if err != nil {
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %w", accountLabel(account), sa.SendAsEmail, err)
	}
	if err := validateHeaderValue("reply-to", sa.ReplyToAddress); err != nil {
		log.Printf("gmail: send-as reply-to for %s rejected: %v", sa.SendAsEmail, err)
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %w", accountLabel(account), sa.SendAsEmail, err)
	}
	replyTo := strings.TrimSpace(sa.ReplyToAddress)
	return OutboundSender{
		RequestedFrom: requested,
		Address:       sa.SendAsEmail,
		DisplayName:   sa.DisplayName,
		ReplyTo:       replyTo,
		FromHeader:    header,
		FromSource:    source,
	}, nil
}

func findSendAs(aliases []*gmail.SendAs, email string) *gmail.SendAs {
	want := strings.ToLower(strings.TrimSpace(email))
	for _, sa := range aliases {
		if strings.ToLower(strings.TrimSpace(sa.SendAsEmail)) == want {
			return sa
		}
	}
	return nil
}

func isAcceptedSendAs(sa *gmail.SendAs) bool {
	if sa == nil || strings.TrimSpace(sa.SendAsEmail) == "" {
		return false
	}
	if sa.IsPrimary {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(sa.VerificationStatus), "accepted")
}

func isInboundAliasCandidate(sa *gmail.SendAs) bool {
	if sa == nil || sa.IsPrimary || strings.TrimSpace(sa.SendAsEmail) == "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(sa.VerificationStatus), "accepted")
}

func hasInboundAliasCandidate(aliases []*gmail.SendAs) bool {
	for _, sa := range aliases {
		if isInboundAliasCandidate(sa) {
			return true
		}
	}
	return false
}

func unverifiedReason(status string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return "pending verification"
	}
	return fmt.Sprintf("pending verification (status %q)", status)
}

func unmatchedReason(address string) string {
	return fmt.Sprintf("unknown; %s is not a configured send-as address on this account (check send-as alias configuration and which account is selected)", address)
}

func formatFromHeader(displayName, email string) (string, error) {
	if err := validateHeaderValue("from", email); err != nil {
		log.Printf("gmail: send-as address %q rejected: %v", email, err)
		return "", err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return "", fmt.Errorf("invalid from: address is empty")
	}
	if _, err := mail.ParseAddress(email); err != nil {
		log.Printf("gmail: send-as address %q rejected: %v", email, err)
		return "", fmt.Errorf("invalid from: %q is not an email address", email)
	}
	if err := validateHeaderValue("from display name", displayName); err != nil {
		log.Printf("gmail: send-as display name for %q rejected: %v", email, err)
		return "", err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return email, nil
	}
	var formatted string
	if headerHasNonASCII(displayName) {
		formatted = qEncodeAddressPhrase(displayName) + " <" + email + ">"
	} else {
		formatted = (&mail.Address{Name: displayName, Address: email}).String()
	}
	if err := validateHeaderValue("from", formatted); err != nil {
		return "", err
	}
	return formatted, nil
}

// qEncodeAddressPhrase encodes a display name as RFC 2047 Q encoded-words.
// Literals are limited to the RFC 2047 section 5 phrase alphabet so commas,
// quotes, and other specials cannot split the address phrase.
func qEncodeAddressPhrase(displayName string) string {
	const (
		encodedWordMax = 75
		prefix         = "=?utf-8?q?"
		suffix         = "?="
	)
	budget := encodedWordMax - len(prefix) - len(suffix)
	var words []string
	var text strings.Builder
	flush := func() {
		if text.Len() == 0 {
			return
		}
		words = append(words, prefix+text.String()+suffix)
		text.Reset()
	}
	for _, r := range displayName {
		piece := qEncodePhraseRune(r)
		if text.Len() > 0 && text.Len()+len(piece) > budget {
			flush()
		}
		text.WriteString(piece)
	}
	flush()
	return strings.Join(words, " ")
}

func qEncodePhraseRune(r rune) string {
	if r == ' ' {
		return "_"
	}
	if phraseQLiteral(r) {
		return string(r)
	}
	var buf [utf8.UTFMax]byte
	n := utf8.EncodeRune(buf[:], r)
	var b strings.Builder
	for _, c := range buf[:n] {
		b.WriteByte('=')
		b.WriteByte(hexUpper[c>>4])
		b.WriteByte(hexUpper[c&0x0F])
	}
	return b.String()
}

func phraseQLiteral(r rune) bool {
	switch {
	case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		return true
	}
	switch r {
	case '!', '*', '+', '-', '/':
		return true
	default:
		return false
	}
}

const hexUpper = "0123456789ABCDEF"

func headerHasNonASCII(s string) bool {
	for _, r := range s {
		if r > unicodeASCIIMax {
			return true
		}
	}
	return false
}

const unicodeASCIIMax = 127

// foldEncodedHeader inserts a CRLF fold only at spaces outside an encoded-word,
// which are the gaps between complete encoded-words and the address.
func foldEncodedHeader(value string) string {
	if !strings.Contains(value, "=?") {
		return value
	}
	var b strings.Builder
	b.Grow(len(value) + 8)
	inWord := false
	for i := 0; i < len(value); i++ {
		if !inWord && strings.HasPrefix(value[i:], "=?") {
			inWord = true
		}
		if inWord && strings.HasPrefix(value[i:], "?=") {
			b.WriteString("?=")
			i++
			inWord = false
			continue
		}
		if value[i] == ' ' && !inWord {
			b.WriteString("\r\n ")
			continue
		}
		b.WriteByte(value[i])
	}
	return b.String()
}

func replyRecipientAddresses(msg *gmail.Message) ([]string, error) {
	if msg == nil || msg.Payload == nil {
		return []string{}, nil
	}
	var out []string
	for _, h := range msg.Payload.Headers {
		if h == nil {
			continue
		}
		switch strings.ToLower(h.Name) {
		case "delivered-to", "to", "cc":
		default:
			continue
		}
		if strings.TrimSpace(h.Value) == "" {
			continue
		}
		addrs, err := mailboxesFromHeaderList(h.Value)
		if err != nil {
			return nil, fmt.Errorf("cannot parse %s header %q: %w", h.Name, h.Value, err)
		}
		out = append(out, addrs...)
	}
	if out == nil {
		return []string{}, nil
	}
	return out, nil
}

// mailboxesFromHeaderList returns the mailbox addresses in an address-list
// header. net/mail parses RFC 5322 group syntax and comments first; the custom
// parser below runs only when net/mail rejects the header. That fallback rejects
// an unterminated group (a display-name and ':' without ';') instead of treating
// an angle address inside it as a mailbox. An empty group such as
// "undisclosed-recipients:;" yields no mailboxes and no error.
func mailboxesFromHeaderList(value string) ([]string, error) {
	unfolded := unfoldRFC5322(value)
	parser := mail.AddressParser{WordDecoder: passthroughWordDecoder()}
	if list, err := parser.ParseList(unfolded); err == nil {
		out := make([]string, 0, len(list))
		for _, addr := range list {
			if addr == nil || strings.TrimSpace(addr.Address) == "" {
				continue
			}
			out = append(out, strings.TrimSpace(addr.Address))
		}
		return out, nil
	}
	return mailboxesFromHeaderListFallback(unfolded)
}

// passthroughWordDecoder decodes RFC 2047 words. Charsets the standard decoder
// does not know (for example windows-1252) pass through as raw bytes so the
// display name never blocks address extraction.
func passthroughWordDecoder() *mime.WordDecoder {
	return &mime.WordDecoder{
		CharsetReader: func(_ string, input io.Reader) (io.Reader, error) {
			return input, nil
		},
	}
}

func mailboxesFromHeaderListFallback(unfolded string) ([]string, error) {
	var out []string
	var malformed []string
	var firstErr error
	for _, part := range splitAddressList(unfolded) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		addr, err := mailboxInAddressPart(part)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			malformed = append(malformed, part)
			continue
		}
		out = append(out, addr)
	}
	if len(malformed) > 0 {
		return nil, fmt.Errorf("unparsed address %q: %w", strings.Join(malformed, ", "), firstErr)
	}
	if len(out) == 0 && strings.TrimSpace(unfolded) != "" {
		return nil, errors.New("no mailbox in header")
	}
	return out, nil
}

// unfoldRFC5322 removes a CRLF or LF that is followed by space or tab.
func unfoldRFC5322(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for i := 0; i < len(value); {
		if value[i] == '\r' && i+2 < len(value) && value[i+1] == '\n' && isHeaderWSP(value[i+2]) {
			i += 2
			continue
		}
		if value[i] == '\n' && i+1 < len(value) && isHeaderWSP(value[i+1]) {
			i++
			continue
		}
		b.WriteByte(value[i])
		i++
	}
	return b.String()
}

func isHeaderWSP(c byte) bool {
	return c == ' ' || c == '\t'
}

func splitAddressList(value string) []string {
	var parts []string
	var b strings.Builder
	inQuote := false
	escape := false
	depth := 0
	for i := 0; i < len(value); i++ {
		c := value[i]
		if escape {
			b.WriteByte(c)
			escape = false
			continue
		}
		if c == '\\' && inQuote {
			escape = true
			b.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			if depth == 0 {
				inQuote = !inQuote
			}
		case '<':
			if !inQuote {
				depth++
			}
		case '>':
			if !inQuote && depth > 0 {
				depth--
			}
		case ',':
			if !inQuote && depth == 0 {
				parts = append(parts, b.String())
				b.Reset()
				continue
			}
		}
		b.WriteByte(c)
	}
	parts = append(parts, b.String())
	return parts
}

var errUnterminatedGroup = errors.New("malformed group address missing ';' terminator")

func mailboxInAddressPart(part string) (string, error) {
	if unterminatedAddressGroup(part) {
		return "", errUnterminatedGroup
	}
	if strings.Contains(part, "<") {
		start := strings.LastIndex(part, "<")
		rest := part[start+1:]
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			return "", errors.New("unclosed angle address")
		}
		addr := strings.TrimSpace(rest[:end])
		if !isMailbox(addr) {
			return "", fmt.Errorf("invalid mailbox %q", addr)
		}
		return addr, nil
	}
	addr := strings.TrimSpace(part)
	if !isMailbox(addr) {
		return "", fmt.Errorf("invalid mailbox %q", addr)
	}
	return addr, nil
}

// unterminatedAddressGroup reports whether part opens an RFC 5322 group
// (a colon outside quotes, comments, and angle addresses) and never reaches
// the terminating semicolon. Angle-address extraction must not recover a
// mailbox from that input.
func unterminatedAddressGroup(part string) bool {
	inQuote := false
	escape := false
	angle := 0
	comment := 0
	group := false
	for i := 0; i < len(part); i++ {
		c := part[i]
		if escape {
			escape = false
			continue
		}
		if c == '\\' && (inQuote || comment > 0) {
			escape = true
			continue
		}
		if inQuote {
			if c == '"' {
				inQuote = false
			}
			continue
		}
		if comment > 0 {
			switch c {
			case '(':
				comment++
			case ')':
				comment--
			}
			continue
		}
		switch c {
		case '"':
			if angle == 0 {
				inQuote = true
			}
		case '(':
			if angle == 0 {
				comment++
			}
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case ':':
			if angle == 0 {
				group = true
			}
		case ';':
			if angle == 0 && group {
				return false
			}
		}
	}
	return group
}

func isMailbox(addr string) bool {
	if addr == "" || strings.ContainsAny(addr, " \t\r\n<>()\"\\,;:") {
		return false
	}
	local, domain, ok := strings.Cut(addr, "@")
	return ok && local != "" && domain != "" && !strings.Contains(domain, "@")
}

func messageFromAddress(msg *gmail.Message) (string, error) {
	raw := strings.TrimSpace(messageHeaderValue(msg, "From"))
	if raw == "" {
		return "", nil
	}
	addr, err := mailboxFromHeaderValue(raw)
	if err != nil {
		return "", fmt.Errorf("stored From header does not identify a mailbox: %w", err)
	}
	return addr, nil
}

// storedReplyTo returns the mailbox addresses in the stored Reply-To header.
// An absent header is empty and not an error. A present header that is not an
// address list returns an error so the caller can log it instead of inventing a value.
func storedReplyTo(msg *gmail.Message) (string, error) {
	raw := strings.TrimSpace(messageHeaderValue(msg, "Reply-To"))
	if raw == "" {
		return "", nil
	}
	addrs, err := mailboxesFromHeaderList(raw)
	if err != nil {
		return "", errors.New("stored Reply-To header is not a valid address list")
	}
	return strings.Join(addrs, ", "), nil
}

func messageHeaderValue(msg *gmail.Message, name string) string {
	if msg == nil || msg.Payload == nil {
		return ""
	}
	for _, h := range msg.Payload.Headers {
		if h != nil && strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func mailboxFromHeaderValue(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("empty From header")
	}
	parser := mail.AddressParser{WordDecoder: passthroughWordDecoder()}
	if addr, err := parser.Parse(value); err == nil && addr != nil {
		if mailbox := strings.TrimSpace(addr.Address); mailbox != "" {
			return mailbox, nil
		}
	}
	if addr, err := mail.ParseAddress(value); err == nil && addr != nil {
		if mailbox := strings.TrimSpace(addr.Address); mailbox != "" {
			return mailbox, nil
		}
	}
	return "", errors.New("header is not a mailbox address")
}

func storedSenderAddress(msg *gmail.Message) (string, error) {
	raw := strings.TrimSpace(messageHeaderValue(msg, "Sender"))
	if raw == "" {
		return "", nil
	}
	return mailboxFromHeaderValue(raw)
}

func accountLabel(account string) string {
	account = strings.TrimSpace(account)
	if account == "" {
		return "(unresolved)"
	}
	return account
}

func requestedFromLabel(explicit string) string {
	explicit = strings.TrimSpace(explicit)
	if explicit == "" {
		return "(from omitted)"
	}
	return explicit
}

func toolResultText(result *mcp.CallToolResult) string {
	if result == nil || len(result.Content) == 0 {
		return ""
	}
	if text, ok := result.Content[0].(*mcp.TextContent); ok {
		return text.Text
	}
	return fmt.Sprint(result.Content[0])
}
