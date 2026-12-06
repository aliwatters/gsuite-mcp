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

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"
)

const (
	// FromSourceExplicit is an address the caller passed in from.
	FromSourceExplicit = "explicit"
	// FromSourceInboundRecipient is the single accepted non-default alias a reply was addressed to.
	FromSourceInboundRecipient = "inbound_recipient"
	// FromSourceDefault means From is omitted and Gmail uses the account default.
	FromSourceDefault = "default"

	// SenderStatusConfirmed means stored Gmail metadata From matches the selected address,
	// or Gmail stored a From when the caller left the sender implicit.
	SenderStatusConfirmed = "confirmed"
	// SenderStatusUnconfirmed means the send was accepted but Gmail metadata did not confirm the sender.
	SenderStatusUnconfirmed = "unconfirmed"
	// SenderStatusUnknown means metadata returned no From and the caller did not select one.
	SenderStatusUnknown = "unknown"
)

// SenderRequest is the input to ResolveOutboundSender.
// ReplyRecipients loads inbound recipients for a reply. It is called only
// when the sender was omitted and ListSendAs returned aliases.
type SenderRequest struct {
	Account         string
	ExplicitFrom    string
	ReplyRecipients func() ([]string, error)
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
// EffectiveFrom is taken only from Gmail's stored message, never from the request.
type SenderReceipt struct {
	RequestedFrom string
	EffectiveFrom string
	SenderStatus  string
	FromSource    string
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
	if req.ExplicitFrom != "" {
		address, err := parseRequestedFrom(req.ExplicitFrom)
		if err != nil {
			if errors.Is(err, errUnparseableFrom) {
				return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %q: unknown", accountLabel(req.Account), req.ExplicitFrom)
			}
			return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %q: %w", accountLabel(req.Account), req.ExplicitFrom, err)
		}
		explicit := strings.TrimSpace(req.ExplicitFrom)
		aliases, err := listSortedSendAs(ctx, svc)
		if err != nil {
			return OutboundSender{}, &SendAsLookupError{Account: req.Account, Requested: explicit, Err: err}
		}
		return resolveExplicitSender(req.Account, explicit, address, aliases)
	}
	if req.ReplyRecipients == nil {
		return OutboundSender{FromSource: FromSourceDefault}, nil
	}
	aliases, err := listSortedSendAs(ctx, svc)
	if err != nil {
		return OutboundSender{}, &SendAsLookupError{Account: req.Account, Requested: "", Err: err}
	}
	if len(aliases) == 0 {
		return OutboundSender{FromSource: FromSourceDefault}, nil
	}
	recipients, err := req.ReplyRecipients()
	if err != nil {
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as (from omitted): %w; pass from", accountLabel(req.Account), err)
	}
	return resolveInboundSender(req.Account, aliases, recipients)
}

// ConfirmSentSender reads the From header Gmail stored for a sent message.
func ConfirmSentSender(ctx context.Context, reader GmailMessageReader, messageID string, sender OutboundSender) SenderReceipt {
	receipt := newSenderReceipt(sender)
	if reader == nil || strings.TrimSpace(messageID) == "" {
		log.Printf("gmail: stored From metadata for message %q unavailable: missing message id", messageID)
		receipt.SenderStatus = SenderStatusUnconfirmed
		return receipt
	}
	msg, err := reader.GetMessage(ctx, messageID, "metadata")
	if err != nil {
		log.Printf("gmail: stored From metadata for message %s: %v", messageID, err)
		receipt.SenderStatus = SenderStatusUnconfirmed
		return receipt
	}
	return applyStoredFrom(receipt, messageFromAddress(msg), sender)
}

// ConfirmDraftSender reads the From header Gmail stored on a created draft.
func ConfirmDraftSender(ctx context.Context, drafts GmailDraftService, draftID string, sender OutboundSender) SenderReceipt {
	receipt := newSenderReceipt(sender)
	if drafts == nil || strings.TrimSpace(draftID) == "" {
		log.Printf("gmail: stored From metadata for draft %q unavailable: missing draft id", draftID)
		receipt.SenderStatus = SenderStatusUnconfirmed
		return receipt
	}
	draft, err := drafts.GetDraft(ctx, draftID, "metadata")
	if err != nil {
		log.Printf("gmail: stored From metadata for draft %s: %v", draftID, err)
		receipt.SenderStatus = SenderStatusUnconfirmed
		return receipt
	}
	if draft == nil || draft.Message == nil {
		log.Printf("gmail: stored From metadata for draft %s: draft has no message", draftID)
		receipt.SenderStatus = SenderStatusUnconfirmed
		return receipt
	}
	return applyStoredFrom(receipt, messageFromAddress(draft.Message), sender)
}

func resolveSenderForTool(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps, svc GmailSendAsService, recipients func() ([]string, error)) (OutboundSender, *mcp.CallToolResult) {
	explicit := strings.TrimSpace(common.ParseStringArg(request.GetArguments(), "from", ""))
	account := resolvedAccountLabel(request, deps)
	if value, present := request.GetArguments()["from"]; present {
		address, ok := value.(string)
		if !ok || explicit == "" {
			text := fmt.Sprintf("authenticated account %s cannot send as %q: from must be a non-empty email address", accountLabel(account), fmt.Sprint(value))
			log.Printf("gmail: %s", text)
			return OutboundSender{}, mcp.NewToolResultError(text)
		}
		explicit = address
	}
	sender, err := ResolveOutboundSender(ctx, svc, SenderRequest{
		Account:         account,
		ExplicitFrom:    explicit,
		ReplyRecipients: recipients,
	})
	if err != nil {
		log.Printf("gmail: resolving outbound sender: %v", err)
		if listErr, ok := errors.AsType[*SendAsLookupError](err); ok {
			base := gmailToolError(request, deps, auth.ScopeGmailSettingsBasic, listErr.Err)
			return OutboundSender{}, mcp.NewToolResultError(fmt.Sprintf(
				"authenticated account %s cannot send as %s: %s",
				accountLabel(listErr.Account), requestedFromLabel(listErr.Requested), toolResultText(base),
			))
		}
		return OutboundSender{}, mcp.NewToolResultError(err.Error())
	}
	return sender, nil
}

func putSenderReceipt(result map[string]any, receipt SenderReceipt) {
	result["requested_from"] = receipt.RequestedFrom
	result["effective_from"] = receipt.EffectiveFrom
	result["sender_status"] = receipt.SenderStatus
	result["from_source"] = receipt.FromSource
}

func newSenderReceipt(sender OutboundSender) SenderReceipt {
	source := sender.FromSource
	if source == "" {
		source = FromSourceDefault
	}
	return SenderReceipt{
		RequestedFrom: sender.RequestedFrom,
		FromSource:    source,
		SenderStatus:  SenderStatusUnknown,
	}
}

func applyStoredFrom(receipt SenderReceipt, stored string, sender OutboundSender) SenderReceipt {
	receipt.EffectiveFrom = stored
	switch {
	case stored == "":
		if sender.Address != "" {
			receipt.SenderStatus = SenderStatusUnconfirmed
		} else {
			receipt.SenderStatus = SenderStatusUnknown
		}
	case sender.Address == "" || strings.EqualFold(stored, sender.Address):
		receipt.SenderStatus = SenderStatusConfirmed
	default:
		receipt.SenderStatus = SenderStatusUnconfirmed
	}
	return receipt
}

var errUnparseableFrom = errors.New("unparseable from")

func parseRequestedFrom(raw string) (string, error) {
	if err := validateHeaderValue("from", raw); err != nil {
		return "", err
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(raw))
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
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %s", accountLabel(account), requested, unmatchedReason(account, aliases, address))
	}
	if !isAcceptedSendAs(match) {
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %s", accountLabel(account), requested, unverifiedReason(match.VerificationStatus))
	}
	return senderFromAlias(account, requested, match, FromSourceExplicit)
}

func resolveInboundSender(account string, aliases []*gmail.SendAs, recipients []string) (OutboundSender, error) {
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
		return OutboundSender{}, fmt.Errorf("authenticated account %s cannot send as %s: %w", accountLabel(account), sa.SendAsEmail, err)
	}
	return OutboundSender{
		RequestedFrom: requested,
		Address:       sa.SendAsEmail,
		DisplayName:   sa.DisplayName,
		ReplyTo:       strings.TrimSpace(sa.ReplyToAddress),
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
	if sa == nil || sa.IsPrimary {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(sa.VerificationStatus), "accepted")
}

func unverifiedReason(status string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return "pending verification"
	}
	return fmt.Sprintf("pending verification (status %q)", status)
}

func unmatchedReason(account string, aliases []*gmail.SendAs, address string) string {
	domain := emailDomain(address)
	if domain == "" {
		return "unknown"
	}
	if emailDomain(account) == domain {
		return "unknown"
	}
	for _, sa := range aliases {
		if emailDomain(sa.SendAsEmail) == domain {
			return "unknown"
		}
	}
	return "wrong account"
}

func emailDomain(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return ""
	}
	return strings.ToLower(email[at+1:])
}

func formatFromHeader(displayName, email string) (string, error) {
	if err := validateHeaderValue("from", email); err != nil {
		return "", err
	}
	email = strings.TrimSpace(email)
	if email == "" {
		return "", fmt.Errorf("invalid from: address is empty")
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return "", fmt.Errorf("invalid from: %q is not an email address", email)
	}
	if err := validateHeaderValue("from display name", displayName); err != nil {
		return "", err
	}
	if strings.TrimSpace(displayName) == "" {
		return email, nil
	}
	if headerHasNonASCII(displayName) {
		encoded := encodeFromDisplayName(displayName)
		formatted := encoded + " <" + email + ">"
		if err := validateHeaderValue("from", formatted); err != nil {
			return "", err
		}
		return formatted, nil
	}
	formatted := (&mail.Address{Name: displayName, Address: email}).String()
	if err := validateHeaderValue("from", formatted); err != nil {
		return "", err
	}
	return formatted, nil
}

func headerHasNonASCII(s string) bool {
	for _, r := range s {
		if r > unicodeASCIIMax {
			return true
		}
	}
	return false
}

const unicodeASCIIMax = 127

const (
	fromWordPrefix = "=?utf-8?q?"
	fromWordSuffix = "?="
)

// encodeFromDisplayName uses the RFC 2047 Q alphabet for address phrases.
// Each word stays within 75 bytes and ends on a UTF-8 character boundary.
func encodeFromDisplayName(name string) string {
	const hex = "0123456789ABCDEF"
	var words strings.Builder
	words.WriteString(fromWordPrefix)
	wordLen := len(fromWordPrefix) + len(fromWordSuffix)
	for _, char := range name {
		var buffer [12]byte // One four-byte UTF-8 character encoded as =XX per byte.
		encoded := buffer[:0]
		charBytes := string(char)
		for i := range len(charBytes) {
			b := charBytes[i]
			switch {
			case b == ' ':
				encoded = append(encoded, '_')
			case b >= 'A' && b <= 'Z', b >= 'a' && b <= 'z', b >= '0' && b <= '9', strings.IndexByte("!*+-/", b) >= 0:
				encoded = append(encoded, b)
			default:
				encoded = append(encoded, '=', hex[b>>4], hex[b&15])
			}
		}
		if wordLen+len(encoded) > 75 {
			words.WriteString(fromWordSuffix + " " + fromWordPrefix)
			wordLen = len(fromWordPrefix) + len(fromWordSuffix)
		}
		words.Write(encoded)
		wordLen += len(encoded)
	}
	words.WriteString(fromWordSuffix)
	return words.String()
}

func foldEncodedHeader(value string) string {
	display, address, ok := strings.Cut(value, " <")
	if !ok || !strings.HasPrefix(display, fromWordPrefix) || !strings.HasSuffix(display, fromWordSuffix) {
		return value
	}
	return strings.ReplaceAll(display, " ", "\r\n ") + "\r\n <" + address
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
		value := strings.TrimSpace(h.Value)
		if value == "" {
			continue
		}
		addrs, err := parseAddressList(value)
		if err != nil {
			return nil, fmt.Errorf("cannot parse %s header %q: %w", h.Name, value, err)
		}
		out = append(out, addrs...)
	}
	if out == nil {
		return []string{}, nil
	}
	return out, nil
}

func parseAddressList(value string) ([]string, error) {
	// Folded whitespace is legal in address lists. Only the mailboxes
	// matter here, so display-name bytes in other charsets can pass through.
	value = strings.NewReplacer("\r\n ", " ", "\r\n\t", "\t").Replace(value)
	parser := mail.AddressParser{WordDecoder: &mime.WordDecoder{
		CharsetReader: func(_ string, input io.Reader) (io.Reader, error) {
			return input, nil
		},
	}}
	list, err := parser.ParseList(value)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, addr := range list {
		if addr != nil && strings.TrimSpace(addr.Address) != "" {
			out = append(out, addr.Address)
		}
	}
	return out, nil
}

func messageFromAddress(msg *gmail.Message) string {
	return mailboxFromHeaderValue(messageHeaderValue(msg, "From"))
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

func mailboxFromHeaderValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parser := mail.AddressParser{WordDecoder: new(mime.WordDecoder)}
	if addr, err := parser.Parse(value); err == nil && strings.TrimSpace(addr.Address) != "" {
		return addr.Address
	}
	if addr, err := mail.ParseAddress(value); err == nil && strings.TrimSpace(addr.Address) != "" {
		return addr.Address
	}
	return value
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
	if text, ok := result.Content[0].(mcp.TextContent); ok {
		return text.Text
	}
	return fmt.Sprint(result.Content[0])
}
