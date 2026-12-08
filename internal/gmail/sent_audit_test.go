package gmail

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestGmailListSentAuditSchema(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "gsuite-mcp", Version: "test"}, nil)
	RegisterTools(s)
	var audit *mcp.Tool
	var found bool
	for _, tool := range listGmailTools(t, s) {
		if tool.Name == "gmail_list_sent_audit" {
			audit = tool
			found = true
		}
		if tool.Name == "gmail_send" && !strings.Contains(tool.Description, "accepted_by_api") {
			t.Error("gmail_send description missing accepted_by_api")
		}
		if tool.Name == "gmail_send_draft" && !strings.Contains(tool.Description, "draft_id") {
			t.Error("gmail_send_draft description missing draft_id correlation")
		}
	}
	if !found {
		t.Fatal("gmail_list_sent_audit is not registered")
	}
	for _, name := range []string{"account", "from", "alias", "message_id", "after", "before", "max_results", "page_token"} {
		if _, ok := common.SchemaProperties(audit.InputSchema)[name]; !ok {
			t.Errorf("schema missing %s", name)
		}
	}
	if len(common.SchemaRequired(audit.InputSchema)) != 0 {
		t.Errorf("required = %v", common.SchemaRequired(audit.InputSchema))
	}
	for _, want := range []string{"gmail_sent_metadata", "once per account", "50", "without message bodies"} {
		if !strings.Contains(audit.Description, want) {
			t.Errorf("description missing %q", want)
		}
	}
}

func TestGmailListSentAudit_FilterPaginationAndPrivacy(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.AddMessage(auditMessage("jan1", "Support <support@example.com>", "one@example.com, two@example.com", time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC), []string{"SENT"}))
	fx.MockService.AddMessage(auditMessage("jan15", "Support <support@example.com>", "one@example.com", time.Date(2024, 1, 15, 15, 0, 0, 0, time.UTC), []string{"SENT"}))
	fx.MockService.AddMessage(auditMessage("feb1", "Support <support@example.com>", "one@example.com", time.Date(2024, 2, 1, 8, 0, 0, 0, time.UTC), []string{"SENT"}))
	fx.MockService.AddMessage(auditMessage("other", "Other <other@example.com>", "one@example.com", time.Date(2024, 1, 15, 16, 0, 0, 0, time.UTC), []string{"SENT"}))
	fx.MockService.AddMessage(auditMessage("inbox", "Support <support@example.com>", "one@example.com", time.Date(2024, 1, 15, 17, 0, 0, 0, time.UTC), []string{"INBOX"}))

	response := auditOK(t, fx.Deps, map[string]any{
		"from":   "support@example.com",
		"after":  "2024-01-10",
		"before": "2024-02-01",
	})
	if response["source"] != sentAuditSource || response["complete"] != true || response["count"] != float64(1) || response["next_page_token"] != "" {
		t.Fatalf("coverage = %#v", response)
	}
	if response["account"] != common.TestEmail {
		t.Fatalf("account = %v", response["account"])
	}
	records := auditRecords(t, response)
	if len(records) != 1 || records[0]["message_id"] != "jan15" {
		t.Fatalf("records = %#v", records)
	}
	if records[0]["effective_from"] != "support@example.com" || records[0]["sender_header"] != "Support <support@example.com>" {
		t.Fatalf("sender = %#v", records[0])
	}
	if records[0]["reply_to"] != "replies@example.com" || records[0]["subject"] != "Subject jan15" || records[0]["to_count"] != float64(1) {
		t.Fatalf("record = %#v", records[0])
	}
	if records[0]["timestamp"] != "2024-01-15T15:00:00Z" || records[0]["thread_id"] != "thread-jan15" {
		t.Fatalf("when/thread = %#v", records[0])
	}
	assertNoSecret(t, response, "BODY-jan15", "SNIPPET-jan15", "RAW-jan15", "secret-jan15.pdf", "att-jan15", "ATTACH-jan15")

	query := sentListQuery(t, fx.MockService)
	if query != `in:sent from:"support@example.com" after:2024/01/10 before:2024/02/01` {
		t.Fatalf("query = %q", query)
	}

	page := auditOK(t, fx.Deps, map[string]any{
		"max_results": float64(2),
	})
	if page["complete"] != false || page["next_page_token"] != "2" || page["count"] != float64(2) {
		t.Fatalf("page = %#v", page)
	}
	// Sorted id order of the four SENT messages is feb1, jan1, jan15, other.
	firstIDs := auditIDs(t, page)
	if strings.Join(firstIDs, ",") != "feb1,jan1" {
		t.Fatalf("first page ids = %v", firstIDs)
	}
	next := auditOK(t, fx.Deps, map[string]any{
		"max_results": float64(2),
		"page_token":  page["next_page_token"],
	})
	if next["complete"] != true || next["next_page_token"] != "" || next["count"] != float64(2) {
		t.Fatalf("second page = %#v", next)
	}
	secondIDs := auditIDs(t, next)
	if strings.Join(secondIDs, ",") != "jan15,other" {
		t.Fatalf("second page ids = %v", secondIDs)
	}
	past := auditOK(t, fx.Deps, map[string]any{
		"page_token": "4",
	})
	if past["complete"] != true || past["count"] != float64(0) || past["next_page_token"] != "" {
		t.Fatalf("page past the end = %#v", past)
	}

	fx.MockService.MethodCalls = nil
	capped := auditOK(t, fx.Deps, map[string]any{
		"max_results": float64(80),
	})
	if capped["count"] != float64(4) {
		t.Fatalf("capped count = %v", capped["count"])
	}
	if _, maxResults, _ := splitSentListCall(t, fx.MockService); maxResults != int64(50) {
		t.Fatalf("max_results passed = %d", maxResults)
	}

	fx.MockService.MethodCalls = nil
	auditOK(t, fx.Deps, map[string]any{"max_results": 0.5})
	if _, maxResults, _ := splitSentListCall(t, fx.MockService); maxResults != 1 {
		t.Fatalf("fractional max_results passed as %d, want 1", maxResults)
	}

	fx.MockService.MethodCalls = nil
	auditOK(t, fx.Deps, map[string]any{})
	if _, maxResults, token := splitSentListCall(t, fx.MockService); maxResults != sentAuditDefaultMaxResults || token != "" {
		t.Fatalf("default max=%d token=%q", maxResults, token)
	}
}

func TestGmailSentAuditExcludesTrashedSent(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.AddMessage(auditMessage("sent1", "support@example.com", "one@example.com", time.Now(), []string{"SENT"}))
	if _, err := fx.MockService.TrashMessage(t.Context(), "sent1"); err != nil {
		t.Fatal(err)
	}

	for name, args := range map[string]map[string]any{
		"list":   nil,
		"lookup": {"message_id": "sent1"},
	} {
		t.Run(name, func(t *testing.T) {
			result := auditOK(t, fx.Deps, args)
			if len(auditRecords(t, result)) != 0 || result["complete"] != true {
				t.Fatalf("trashed sent mail appeared in audit: %#v", result)
			}
		})
	}
}

func TestGmailListSentAudit_MessageLookupAndReadFailures(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.AddMessage(auditMessage("sent1", "support@example.com", "a@example.com, b@example.com", time.Date(2024, 3, 2, 0, 0, 0, 0, time.UTC), []string{"SENT"}))
	fx.MockService.AddMessage(auditMessage("inbox1", "support@example.com", "a@example.com", time.Date(2024, 3, 2, 0, 0, 0, 0, time.UTC), []string{"INBOX"}))
	badTo := auditMessage("badto", "support@example.com", "not an address :::", time.Date(2024, 3, 2, 1, 0, 0, 0, time.UTC), []string{"SENT"})
	fx.MockService.AddMessage(badTo)

	fx.MockService.MethodCalls = nil
	found := auditOK(t, fx.Deps, map[string]any{
		"message_id": "sent1",
		"alias":      "support@example.com",
	})
	if fx.MockService.WasMethodCalled("ListMessages") {
		t.Fatal("message_id lookup listed the mailbox")
	}
	if found["count"] != float64(1) || found["complete"] != true {
		t.Fatalf("lookup = %#v", found)
	}
	record := auditRecords(t, found)[0]
	if record["to_count"] != float64(2) || record["effective_from"] != "support@example.com" {
		t.Fatalf("record = %#v", record)
	}
	assertNoSecret(t, found, "BODY-sent1", "SNIPPET-sent1", "RAW-sent1", "att-sent1")

	miss := auditOK(t, fx.Deps, map[string]any{
		"message_id": "sent1",
		"from":       "other@example.com",
	})
	if miss["count"] != float64(0) || miss["complete"] != true || len(auditRecords(t, miss)) != 0 {
		t.Fatalf("filtered lookup = %#v", miss)
	}

	notSent := auditOK(t, fx.Deps, map[string]any{
		"message_id": "inbox1",
	})
	if notSent["count"] != float64(0) {
		t.Fatalf("inbox lookup = %#v", notSent)
	}

	logs := captureLogs(t)
	listed := auditOK(t, fx.Deps, map[string]any{
		"message_id": "badto",
	})
	if listed["count"] != float64(1) {
		t.Fatalf("bad to count result = %#v", listed)
	}
	if auditRecords(t, listed)[0]["to_count"] != float64(0) {
		t.Fatalf("to_count = %v", auditRecords(t, listed)[0]["to_count"])
	}
	errs, _ := listed["errors"].([]any)
	if len(errs) == 0 || !strings.Contains(fmt.Sprint(errs), "To header could not be counted") {
		t.Fatalf("errors = %#v", listed["errors"])
	}
	if !strings.Contains(logs.String(), "To header") {
		t.Fatalf("log = %q", logs.String())
	}

	fx.MockService.GetMessageErrors = map[string]error{"sent1": errors.New("metadata boom")}
	logs.Reset()
	partial := auditOK(t, fx.Deps, map[string]any{})
	ids := auditIDs(t, partial)
	for _, id := range ids {
		if id == "sent1" {
			t.Fatalf("failed readback was returned as a record: %#v", partial)
		}
	}
	partialErrs := fmt.Sprint(partial["errors"])
	if !strings.Contains(partialErrs, "sent1") || !strings.Contains(partialErrs, "metadata boom") {
		t.Fatalf("errors = %s", partialErrs)
	}
	if !strings.Contains(logs.String(), "metadata read failed") || !strings.Contains(logs.String(), "metadata boom") {
		t.Fatalf("log = %q", logs.String())
	}
	if strings.Contains(logs.String(), "BODY-") || strings.Contains(partialErrs, "BODY-") {
		t.Fatal("metadata failure leaked a body")
	}

	fx.MockService.GetMessageErrors = nil
	fx.MockService.Error = errors.New("list down")
	logs.Reset()
	result, err := TestableGmailListSentAudit(t.Context(), makeRequest(map[string]any{}), fx.Deps)
	requireToolFailure(t, result, err, "list down")
	if !strings.Contains(logs.String(), "list failed") || strings.Contains(logs.String(), "BODY-") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestGmailSentAuditEmptyMetadata(t *testing.T) {
	mock := NewMockGmailService()
	mock.AddMessage(auditMessage("sent1", "support@example.com", "one@example.com", time.Now(), []string{"SENT"}))
	deps := common.NewTestFixtures[GmailService](emptySentMetadataService{mock, &gmail.Message{}}).Deps

	page := auditOK(t, deps, nil)
	if len(auditRecords(t, page)) != 0 || !strings.Contains(fmt.Sprint(page["errors"]), "sent1") {
		t.Errorf("empty metadata was counted: %#v", page)
	}

	result, err := TestableGmailListSentAudit(t.Context(), makeRequest(map[string]any{"message_id": "sent1"}), deps)
	requireToolFailure(t, result, err, "message id")
}

func TestGmailListSentAudit_RejectsBadFilters(t *testing.T) {
	fx := NewGmailTestFixtures()
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{name: "bad date", args: map[string]any{"after": "March 1"}, want: "YYYY-MM-DD"},
		{name: "empty range", args: map[string]any{"after": "2024-02-01", "before": "2024-01-01"}, want: "earlier than before"},
		{name: "bad from", args: map[string]any{"from": "not an address"}, want: "email address"},
		{name: "quoted mailbox with whitespace", args: map[string]any{"from": `"QA team"@example.com`}, want: "whitespace"},
		{name: "alias clash", args: map[string]any{"from": "a@example.com", "alias": "b@example.com"}, want: "differ"},
		{name: "page and id", args: map[string]any{"message_id": "abc", "page_token": "2"}, want: "page_token"},
		{name: "from type", args: map[string]any{"from": float64(3)}, want: "must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx.MockService.MethodCalls = nil
			logs := captureLogs(t)
			result, err := TestableGmailListSentAudit(t.Context(), makeRequest(tc.args), fx.Deps)
			requireToolFailure(t, result, err, tc.want)
			if !strings.Contains(logs.String(), "rejected arguments") {
				t.Fatalf("log = %q", logs.String())
			}
			if fx.MockService.WasMethodCalled("ListMessages") {
				t.Fatal("invalid filters queried Gmail")
			}
		})
	}

	fx.MockService.MethodCalls = nil
	result, err := TestableGmailListSentAudit(t.Context(), makeRequest(map[string]any{"page_token": "nope"}), fx.Deps)
	requireToolFailure(t, result, err, "invalid page token")
}

func TestGmailListSentAudit_CrossAccountSeparation(t *testing.T) {
	work := NewMockGmailService()
	work.Profile.EmailAddress = "work@example.com"
	addSendAs(work, "work@example.com", "Work", "accepted", true, true, "")
	addSendAs(work, "alias@work.example", "Alias", "accepted", false, false, "reply@work.example")
	personal := NewMockGmailService()
	personal.Profile.EmailAddress = "personal@example.com"
	addSendAs(personal, "personal@example.com", "Personal", "accepted", true, true, "")
	deps := &GmailHandlerDeps{
		EmailResolver: func(request *mcp.CallToolRequest) (string, error) {
			account, _ := common.Args(request)["account"].(string)
			account = strings.TrimSpace(account)
			if account == "" {
				return "", errors.New("account is required")
			}
			return account, nil
		},
		ServiceFactory: accountGmailFactory{
			"work@example.com":     work,
			"personal@example.com": personal,
		},
	}

	aliasSend := sendOK(t, deps, map[string]any{
		"account": "work@example.com",
		"to":      "recipient@example.com",
		"subject": "Work alias",
		"body":    "WORK-ALIAS-SECRET",
		"from":    "alias@work.example",
	})
	assertAcceptedReceipt(t, aliasSend, "work@example.com", OperationSend)
	if aliasSend["effective_from"] != "alias@work.example" || aliasSend["effective_reply_to"] != "reply@work.example" {
		t.Fatalf("work alias send = %#v", aliasSend)
	}
	primarySend := sendOK(t, deps, map[string]any{
		"account": "work@example.com",
		"to":      "recipient@example.com",
		"subject": "Work primary",
		"body":    "WORK-PRIMARY-SECRET",
	})
	if primarySend["account"] != "work@example.com" || primarySend["effective_from"] != "work@example.com" || primarySend["from_source"] != FromSourceDefault {
		t.Fatalf("work primary send = %#v", primarySend)
	}
	personalSend := sendOK(t, deps, map[string]any{
		"account": "personal@example.com",
		"to":      "recipient@example.com",
		"subject": "Personal primary",
		"body":    "PERSONAL-SECRET",
	})
	if personalSend["account"] != "personal@example.com" || personalSend["effective_from"] != "personal@example.com" {
		t.Fatalf("personal send = %#v", personalSend)
	}

	personalAlias, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"account": "personal@example.com",
		"to":      "recipient@example.com",
		"body":    "nope",
		"from":    "alias@work.example",
	}), deps)
	if err != nil || personalAlias == nil || !personalAlias.IsError || !strings.Contains(getTextResult(personalAlias), "cannot send as") {
		t.Fatalf("personal account sent as the work alias: %s err=%v", getTextResult(personalAlias), err)
	}

	workAudit := auditOK(t, deps, map[string]any{
		"account": "work@example.com",
	})
	if workAudit["count"] != float64(2) || workAudit["account"] != "work@example.com" {
		t.Fatalf("work audit = %#v", workAudit)
	}
	assertNoSecret(t, workAudit, "WORK-ALIAS-SECRET", "WORK-PRIMARY-SECRET", "PERSONAL-SECRET")
	seen := map[string]string{}
	for _, record := range auditRecords(t, workAudit) {
		if record["account"] != "work@example.com" {
			t.Fatalf("work record account = %v", record["account"])
		}
		seen[record["subject"].(string)] = record["effective_from"].(string)
	}
	if seen["Work alias"] != "alias@work.example" || seen["Work primary"] != "work@example.com" || len(seen) != 2 {
		t.Fatalf("work subjects = %#v", seen)
	}

	aliasOnly := auditOK(t, deps, map[string]any{
		"account": "work@example.com",
		"alias":   "alias@work.example",
	})
	if aliasOnly["count"] != float64(1) || auditRecords(t, aliasOnly)[0]["subject"] != "Work alias" {
		t.Fatalf("alias filter = %#v", aliasOnly)
	}

	personalAudit := auditOK(t, deps, map[string]any{
		"account": "personal@example.com",
	})
	if personalAudit["count"] != float64(1) {
		t.Fatalf("personal audit = %#v", personalAudit)
	}
	personalRecord := auditRecords(t, personalAudit)[0]
	if personalRecord["account"] != "personal@example.com" || personalRecord["subject"] != "Personal primary" || personalRecord["effective_from"] != "personal@example.com" {
		t.Fatalf("personal record = %#v", personalRecord)
	}
	assertNoSecret(t, personalAudit, "WORK-ALIAS-SECRET", "PERSONAL-SECRET")

	workOnlyID, _ := primarySend["message_id"].(string)
	result, err := TestableGmailListSentAudit(t.Context(), makeRequest(map[string]any{
		"account":    "personal@example.com",
		"message_id": workOnlyID,
	}), deps)
	requireToolFailure(t, result, err, "not found")
}

type accountGmailFactory map[string]*MockGmailService

func (f accountGmailFactory) CreateService(_ context.Context, email string) (GmailService, error) {
	svc, ok := f[email]
	if !ok || svc == nil {
		return nil, fmt.Errorf("account %s is not configured", email)
	}
	return svc, nil
}

func auditMessage(id, from, to string, when time.Time, labels []string) *gmail.Message {
	msg := newTestMessage(id, "thread-"+id, "Subject "+id, from, to, "BODY-"+id, labels)
	msg.Snippet = "SNIPPET-" + id
	msg.Raw = "RAW-" + id
	msg.InternalDate = when.UTC().UnixMilli()
	setMockHeader(msg, "Date", when.UTC().Format(time.RFC1123Z))
	setMockHeader(msg, "Reply-To", "replies@example.com")
	msg.Payload.Parts = []*gmail.MessagePart{{
		Filename: "secret-" + id + ".pdf",
		Body: &gmail.MessagePartBody{
			AttachmentId: "att-" + id,
			Data:         base64.StdEncoding.EncodeToString([]byte("ATTACH-" + id)),
		},
	}}
	return msg
}

func auditRecords(t *testing.T, response map[string]any) []map[string]any {
	t.Helper()
	raw, ok := response["messages"].([]any)
	if !ok {
		t.Fatalf("messages = %#v", response["messages"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		record, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("record type %T", item)
		}
		out = append(out, record)
	}
	return out
}

func auditIDs(t *testing.T, response map[string]any) []string {
	t.Helper()
	records := auditRecords(t, response)
	ids := make([]string, 0, len(records))
	for _, record := range records {
		ids = append(ids, record["message_id"].(string))
	}
	return ids
}

func sentListQuery(t *testing.T, mock *MockGmailService) string {
	t.Helper()
	query, _, _ := splitSentListCall(t, mock)
	return query
}

func splitSentListCall(t *testing.T, mock *MockGmailService) (string, int64, string) {
	t.Helper()
	var found bool
	var query string
	var maxResults int64
	var token string
	for _, call := range mock.MethodCalls {
		if call.Method != "ListMessages" {
			continue
		}
		found = true
		query, _ = call.Args[0].(string)
		maxResults, _ = call.Args[1].(int64)
		token, _ = call.Args[2].(string)
	}
	if !found {
		t.Fatal("ListMessages was not called")
	}
	return query, maxResults, token
}

func TestGmailListSentAudit_InvalidDateFallsBackToInternalDate(t *testing.T) {
	fx := NewGmailTestFixtures()
	internalDate := time.Date(2024, 3, 2, 9, 0, 0, 0, time.UTC)
	msg := auditMessage("sent1", "support@example.com", "recipient@example.com", internalDate, []string{"SENT"})
	setMockHeader(msg, "Date", "invalid date")
	fx.MockService.AddMessage(msg)
	logs := captureLogs(t)

	response := auditOK(t, fx.Deps, map[string]any{
		"message_id": msg.Id,
		"after":      "2024-03-02",
		"before":     "2024-03-03",
	})
	records := auditRecords(t, response)
	if len(records) != 1 || records[0]["timestamp"] != internalDate.Format(time.RFC3339) {
		t.Fatalf("lookup did not use internal date: %#v", response)
	}
	if !strings.Contains(logs.String(), "using its Gmail internal date") || !strings.Contains(logs.String(), msg.Id) {
		t.Fatalf("date fallback was not logged: %q", logs.String())
	}
}

func TestGmailSentAuditMalformedHeaderLogs(t *testing.T) {
	fx := NewGmailTestFixtures()
	const recipient = "private-recipient@example.test"
	msg := auditMessage("sent1", "private-from@example.test <invalid>", recipient+" <invalid>", time.Now(), []string{"SENT"})
	setMockHeader(msg, "Reply-To", "private-reply@example.test <invalid>")
	fx.MockService.AddMessage(msg)
	logs := captureLogs(t)

	result := auditOK(t, fx.Deps, map[string]any{"message_id": msg.Id})
	if !strings.Contains(fmt.Sprint(result["errors"]), "To header could not be counted") {
		t.Fatalf("missing diagnostic: %#v", result["errors"])
	}
	logged := logs.String()
	if !strings.Contains(logged, msg.Id) || !strings.Contains(logged, "To header") {
		t.Errorf("missing log context: %q", logged)
	}
	for _, value := range []string{recipient, "private-from", "private-reply"} {
		if strings.Contains(logged, value) {
			t.Errorf("log included malformed header value %q: %q", value, logged)
		}
	}
}
