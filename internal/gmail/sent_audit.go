package gmail

import (
	"context"
	"fmt"
	"log"
	"net/mail"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const (
	sentAuditDefaultMaxResults int64 = 20
	sentAuditMaxResultsLimit   int64 = 50
	sentAuditSource                  = "gmail_sent_metadata"
)

// sentAuditRecord is one reconstructed Sent message. It intentionally has no
// body, snippet, raw MIME, attachment, or token fields.
type sentAuditRecord struct {
	Account         string `json:"account"`
	MessageID       string `json:"message_id"`
	ThreadID        string `json:"thread_id"`
	EffectiveFrom   string `json:"effective_from"`
	EffectiveSender string `json:"effective_sender"`
	SenderHeader    string `json:"sender_header"`
	ReplyTo         string `json:"reply_to"`
	Subject         string `json:"subject"`
	Timestamp       string `json:"timestamp"`
	ToCount         int    `json:"to_count"`
}

type sentAuditResult struct {
	Account       string            `json:"account"`
	Messages      []sentAuditRecord `json:"messages"`
	Count         int               `json:"count"`
	NextPageToken string            `json:"next_page_token"`
	Complete      bool              `json:"complete"`
	Source        string            `json:"source"`
	Errors        []string          `json:"errors,omitempty"`
}

type sentAuditFilters struct {
	messageID  string
	from       string
	after      time.Time
	before     time.Time
	maxResults int64
	pageToken  string
}

func (f sentAuditFilters) query() string {
	parts := []string{"in:sent"}
	if f.from != "" {
		parts = append(parts, `from:"`+f.from+`"`)
	}
	if !f.after.IsZero() {
		parts = append(parts, "after:"+f.after.UTC().Format("2006/01/02"))
	}
	if !f.before.IsZero() {
		parts = append(parts, "before:"+f.before.UTC().Format("2006/01/02"))
	}
	return strings.Join(parts, " ")
}

// TestableGmailListSentAudit reconstructs outbound records from Gmail Sent metadata.
// It does not write a local store and does not return message bodies or attachments.
func TestableGmailListSentAudit(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, account, errResult := resolveGmailServiceForAccount(ctx, request, deps)
	if errResult != nil {
		return errResult, nil
	}
	filters, errResult := parseSentAuditFilters(common.Args(request))
	if errResult != nil {
		log.Printf("gmail: gmail_list_sent_audit rejected arguments for account %s: %s", accountLabel(account), toolResultText(errResult))
		return errResult, nil
	}
	if filters.messageID != "" {
		return auditSentMessage(ctx, svc, account, filters)
	}

	query := filters.query()
	resp, err := svc.ListMessages(ctx, query, filters.maxResults, filters.pageToken)
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit list failed for account %s: %v", accountLabel(account), err)
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}
	if resp == nil {
		log.Printf("gmail: gmail_list_sent_audit list for account %s returned no response", accountLabel(account))
		return common.NewToolResultError("Gmail API error: empty list response"), nil
	}

	records := make([]sentAuditRecord, 0, len(resp.Messages))
	var problems []string
	for _, stub := range resp.Messages {
		if stub == nil || strings.TrimSpace(stub.Id) == "" {
			log.Printf("gmail: gmail_list_sent_audit skipped an empty list entry for account %s", accountLabel(account))
			problems = append(problems, "list entry missing message id")
			continue
		}
		msg, err := svc.GetMessage(ctx, stub.Id, "metadata")
		if err != nil {
			log.Printf("gmail: gmail_list_sent_audit metadata read failed for account %s message %s: %v", accountLabel(account), stub.Id, err)
			problems = append(problems, fmt.Sprintf("%s: metadata read failed: %v", stub.Id, err))
			continue
		}
		if msg == nil || strings.TrimSpace(msg.Id) == "" {
			log.Printf("gmail: gmail_list_sent_audit metadata read for account %s message %s returned no message id", accountLabel(account), stub.Id)
			problems = append(problems, fmt.Sprintf("%s: metadata read returned no message id", stub.Id))
			continue
		}
		record, recProblems := buildSentAuditRecord(account, msg)
		records = append(records, record)
		problems = append(problems, recProblems...)
	}

	return common.MarshalToolResult(sentAuditResult{
		Account:       account,
		Messages:      records,
		Count:         len(records),
		NextPageToken: resp.NextPageToken,
		Complete:      resp.NextPageToken == "",
		Source:        sentAuditSource,
		Errors:        problems,
	})
}

func auditSentMessage(ctx context.Context, svc GmailService, account string, filters sentAuditFilters) (*mcp.CallToolResult, error) {
	msg, err := svc.GetMessage(ctx, filters.messageID, "metadata")
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit message lookup failed for account %s message %s: %v", accountLabel(account), filters.messageID, err)
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}
	if msg == nil || strings.TrimSpace(msg.Id) == "" {
		log.Printf("gmail: gmail_list_sent_audit message lookup for account %s message %s returned no message id", accountLabel(account), filters.messageID)
		return common.NewToolResultError("Gmail API error: metadata lookup returned no message id"), nil
	}
	empty := sentAuditResult{
		Account:  account,
		Messages: make([]sentAuditRecord, 0),
		Complete: true,
		Source:   sentAuditSource,
	}
	if !isVisibleSentMessage(msg.LabelIds) {
		log.Printf("gmail: gmail_list_sent_audit message %s for account %s is not in Sent", filters.messageID, accountLabel(account))
		return common.MarshalToolResult(empty)
	}
	matched, err := sentAuditMessageMatches(msg, filters.from, filters.after, filters.before)
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit message %s for account %s could not be matched to filters: %v", filters.messageID, accountLabel(account), err)
		return common.NewToolResultError(fmt.Sprintf("gmail_list_sent_audit could not apply filters to message %s: %v", filters.messageID, err)), nil
	}
	if !matched {
		log.Printf("gmail: gmail_list_sent_audit message %s for account %s does not match filters", filters.messageID, accountLabel(account))
		return common.MarshalToolResult(empty)
	}
	record, problems := buildSentAuditRecord(account, msg)
	empty.Messages = []sentAuditRecord{record}
	empty.Count = 1
	empty.Errors = problems
	return common.MarshalToolResult(empty)
}

// isVisibleSentMessage applies the same label eligibility as the Sent list query.
func isVisibleSentMessage(labels []string) bool {
	return labelListHas(labels, "SENT") && !labelListHas(labels, "SPAM") && !labelListHas(labels, "TRASH")
}

func parseSentAuditFilters(args map[string]any) (sentAuditFilters, *mcp.CallToolResult) {
	var filters sentAuditFilters
	messageID, err := strictOptionalString(args, "message_id")
	if err != nil {
		return filters, common.NewToolResultError(err.Error())
	}
	messageID = strings.TrimSpace(messageID)
	if messageID != "" {
		if err := validateHeaderValue("message_id", messageID); err != nil {
			return filters, common.NewToolResultError(err.Error())
		}
	}
	filters.messageID = messageID

	from, err := strictOptionalString(args, "from")
	if err != nil {
		return filters, common.NewToolResultError(err.Error())
	}
	alias, err := strictOptionalString(args, "alias")
	if err != nil {
		return filters, common.NewToolResultError(err.Error())
	}
	from = strings.TrimSpace(from)
	alias = strings.TrimSpace(alias)
	if from != "" && alias != "" && !strings.EqualFold(from, alias) {
		return filters, common.NewToolResultError("from and alias filters differ; pass one sender address")
	}
	chosen := from
	if chosen == "" {
		chosen = alias
	}
	if chosen != "" {
		addr, parseErr := parseRequestedFrom(chosen)
		if parseErr != nil {
			return filters, common.NewToolResultError(fmt.Sprintf("from filter must be an email address: %v", parseErr))
		}
		if messageID == "" && strings.IndexFunc(addr, func(r rune) bool {
			return r == '"' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
		}) >= 0 {
			return filters, common.NewToolResultError("from filter for Sent search cannot contain quotes, backslashes, whitespace, or control characters")
		}
		filters.from = addr
	}

	afterRaw, err := strictOptionalString(args, "after")
	if err != nil {
		return filters, common.NewToolResultError(err.Error())
	}
	beforeRaw, err := strictOptionalString(args, "before")
	if err != nil {
		return filters, common.NewToolResultError(err.Error())
	}
	if strings.TrimSpace(afterRaw) != "" {
		filters.after, err = parseAuditDate("after", afterRaw)
		if err != nil {
			return filters, common.NewToolResultError(err.Error())
		}
	}
	if strings.TrimSpace(beforeRaw) != "" {
		filters.before, err = parseAuditDate("before", beforeRaw)
		if err != nil {
			return filters, common.NewToolResultError(err.Error())
		}
	}
	if !filters.after.IsZero() && !filters.before.IsZero() && !filters.after.Before(filters.before) {
		return filters, common.NewToolResultError("after must be earlier than before")
	}

	pageToken, err := strictOptionalString(args, "page_token")
	if err != nil {
		return filters, common.NewToolResultError(err.Error())
	}
	filters.pageToken = strings.TrimSpace(pageToken)
	if filters.messageID != "" && filters.pageToken != "" {
		return filters, common.NewToolResultError("page_token cannot be combined with message_id")
	}
	filters.maxResults = sentAuditDefaultMaxResults
	if requested, ok := args["max_results"].(float64); ok && requested > 0 {
		if requested > float64(sentAuditMaxResultsLimit) {
			requested = float64(sentAuditMaxResultsLimit)
		}
		filters.maxResults = int64(max(requested, 1))
	}
	return filters, nil
}

func strictOptionalString(args map[string]any, key string) (string, error) {
	raw, present := args[key]
	if !present || raw == nil {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string, got %T", key, raw)
	}
	return s, nil
}

func parseAuditDate(name, value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	for _, layout := range []string{"2006-01-02", "2006/01/02"} {
		parsed, err := time.ParseInLocation(layout, value, time.UTC)
		if err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("%s must be a calendar date in YYYY-MM-DD form", name)
}

// sentAuditMessageMatches applies a sender filter and UTC calendar bounds.
// after is inclusive of that UTC day. before is exclusive of that UTC day.
// A zero time means that bound is unset. List queries pass the same dates to
// Gmail instead of calling this function; message_id lookup uses it directly.
func sentAuditMessageMatches(msg *gmail.Message, from string, after, before time.Time) (bool, error) {
	if from != "" {
		got, err := messageFromAddress(msg)
		if err != nil {
			return false, err
		}
		if !mailboxesMatch(got, from) {
			return false, nil
		}
	}
	if after.IsZero() && before.IsZero() {
		return true, nil
	}
	ts, err := messageTimeUTC(msg)
	if err != nil {
		return false, err
	}
	if !after.IsZero() && ts.Before(after) {
		return false, nil
	}
	if !before.IsZero() && !ts.Before(before) {
		return false, nil
	}
	return true, nil
}

func messageTimeUTC(msg *gmail.Message) (time.Time, error) {
	if msg == nil {
		return time.Time{}, fmt.Errorf("message is nil")
	}
	if raw := strings.TrimSpace(messageHeaderValue(msg, "Date")); raw != "" {
		parsed, err := mail.ParseDate(raw)
		if err == nil {
			return parsed.UTC(), nil
		}
		if msg.InternalDate <= 0 {
			return time.Time{}, fmt.Errorf("stored Date header %q: %w", raw, err)
		}
		log.Printf("gmail: gmail_list_sent_audit message %s has an invalid Date header; using its Gmail internal date: %v", msg.Id, err)
	}
	if msg.InternalDate > 0 {
		return time.UnixMilli(msg.InternalDate).UTC(), nil
	}
	return time.Time{}, fmt.Errorf("message %s has no Date header or internalDate", msg.Id)
}

func buildSentAuditRecord(account string, msg *gmail.Message) (sentAuditRecord, []string) {
	var problems []string
	record := sentAuditRecord{
		Account:      account,
		MessageID:    msg.Id,
		ThreadID:     msg.ThreadId,
		SenderHeader: strings.TrimSpace(messageHeaderValue(msg, "From")),
		Subject:      decodeSubject(strings.TrimSpace(messageHeaderValue(msg, "Subject"))),
	}
	sender, err := storedSenderAddress(msg)
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit Sender metadata for account %s message %s: %v", accountLabel(account), msg.Id, err)
		problems = append(problems, fmt.Sprintf("%s: Sender header does not identify a mailbox", msg.Id))
	} else {
		record.EffectiveSender = sender
	}
	from, err := messageFromAddress(msg)
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit From metadata for account %s message %s: %v", accountLabel(account), msg.Id, err)
		problems = append(problems, fmt.Sprintf("%s: From header does not identify a mailbox", msg.Id))
	} else {
		record.EffectiveFrom = from
	}
	replyTo, err := storedReplyTo(msg)
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit Reply-To metadata for account %s message %s: %v", accountLabel(account), msg.Id, err)
		problems = append(problems, fmt.Sprintf("%s: Reply-To header could not be read", msg.Id))
	} else {
		record.ReplyTo = replyTo
	}
	ts, err := messageTimeUTC(msg)
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit timestamp for account %s message %s: %v", accountLabel(account), msg.Id, err)
		problems = append(problems, fmt.Sprintf("%s: timestamp could not be read", msg.Id))
	} else {
		record.Timestamp = ts.Format(time.RFC3339)
	}
	count, err := sentToCount(msg)
	if err != nil {
		log.Printf("gmail: gmail_list_sent_audit To header for account %s message %s is not a valid address list", accountLabel(account), msg.Id)
		problems = append(problems, fmt.Sprintf("%s: To header could not be counted", msg.Id))
	}
	record.ToCount = count
	return record, problems
}

func sentToCount(msg *gmail.Message) (int, error) {
	raw := strings.TrimSpace(messageHeaderValue(msg, "To"))
	if raw == "" {
		return 0, nil
	}
	addrs, err := mailboxesFromHeaderList(raw)
	if err != nil {
		return 0, err
	}
	return len(addrs), nil
}
