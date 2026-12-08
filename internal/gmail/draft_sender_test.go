package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"
)

// storedFromDraft adds a plain-text draft whose payload already carries From.
func storedFromDraft(m *MockGmailService, id, threadID, from string) {
	headers := []*gmail.MessagePartHeader{{Name: "Content-Type", Value: "text/plain; charset=\"UTF-8\""}}
	if from != "" {
		headers = append(headers, &gmail.MessagePartHeader{Name: "From", Value: from})
	}
	m.AddDraft(&gmail.Draft{
		Id: id,
		Message: &gmail.Message{
			Id:       id + "-msg",
			ThreadId: threadID,
			Payload:  &gmail.MessagePart{MimeType: "text/plain", Headers: headers},
		},
	})
}

func rawPlainMessage(headers string) string {
	return base64.URLEncoding.EncodeToString([]byte(headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n\r\nBody"))
}

func requireToolFailure(t *testing.T, result *mcp.CallToolResult, err error, wants ...string) string {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected tool error, got %s", getTextResult(result))
	}
	text := getTextResult(result)
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("error %q missing %q", text, want)
		}
	}
	return text
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &logs
}

func updateDraftRequest(extra map[string]any) *mcp.CallToolRequest {
	args := map[string]any{
		"draft_id": "draft1",
		"to":       "recipient@example.com",
		"subject":  "Updated",
		"body":     "Updated body",
	}
	for k, v := range extra {
		args[k] = v
	}
	return makeRequest(args)
}

func TestGmailUpdateDraft_RefusesMultipart(t *testing.T) {
	multipartRaw, err := buildEmailMessageWithAttachments(EmailMessage{From: "support@example.com", Subject: "S", Body: "B"}, []emailAttachment{{Filename: "a.txt", MIMEType: "text/plain", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]*gmail.Message{
		"payload mime type":        {Id: "m", Payload: &gmail.MessagePart{MimeType: "Multipart/Mixed"}},
		"payload parts":            {Id: "m", Payload: &gmail.MessagePart{MimeType: "text/plain", Parts: []*gmail.MessagePart{{MimeType: "text/plain"}}}},
		"payload header":           {Id: "m", Payload: &gmail.MessagePart{Headers: []*gmail.MessagePartHeader{{Name: "content-type", Value: "multipart/alternative; boundary=x"}}}},
		"raw content type":         {Id: "m", Raw: multipartRaw},
		"single-part pdf filename": {Id: "m", Payload: &gmail.MessagePart{MimeType: "application/pdf", Filename: "invoice.pdf"}},
		"single-part payload disposition": {Id: "m", Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
			{Name: "Content-Type", Value: "text/plain"},
			{Name: "content-disposition", Value: "ATTACHMENT; filename=\"notes.txt\""},
		}}},
		"single-part raw disposition": {Id: "m", Raw: base64.URLEncoding.EncodeToString([]byte("From: support@example.com\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=\"notes.txt\"\r\n\r\nfile body"))},
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: msg})
			logs := captureLogs(t)
			result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(map[string]any{"from": "support@example.com"}), fx.Deps)
			requireToolFailure(t, result, err, "refuses multipart or attachment draft draft1", "attachments")
			if fx.MockService.WasMethodCalled("UpdateDraft") {
				t.Fatal("multipart draft was overwritten")
			}
			if !strings.Contains(logs.String(), "refused multipart or attachment draft draft1") {
				t.Fatalf("log = %q", logs.String())
			}
		})
	}
}

func TestGmailUpdateDraft_UndecodableRawFailsClosed(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{Raw: "!!!not-base64!!!"}})
	logs := captureLogs(t)
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(nil), fx.Deps)
	requireToolFailure(t, result, err, "cannot inspect the draft MIME structure")
	if fx.MockService.WasMethodCalled("UpdateDraft") {
		t.Fatal("undecodable draft was overwritten")
	}
	if !strings.Contains(logs.String(), "draft1") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestGmailUpdateDraft_GetDraftFailureFailsClosed(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	storedFromDraft(fx.MockService, "draft1", "thread1", "support@example.com")
	fx.MockService.GetDraftErrors = map[string]error{"draft1": errors.New("backend unavailable")}
	logs := captureLogs(t)
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(map[string]any{"from": "support@example.com"}), fx.Deps)
	requireToolFailure(t, result, err, "cannot read the existing draft", "backend unavailable")
	if fx.MockService.WasMethodCalled("UpdateDraft") {
		t.Fatal("update ran without reading the draft")
	}
	if !strings.Contains(logs.String(), "backend unavailable") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestGmailUpdateDraft_PreservesStoredFromAndThread(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	created, err := TestableGmailDraft(t.Context(), makeRequest(map[string]any{
		"to":        "recipient@example.com",
		"subject":   "Original",
		"body":      "Original body",
		"from":      "support@example.com",
		"thread_id": "thread-reply",
	}), fx.Deps)
	draftID := requireToolSuccess(t, created, err)["id"].(string)

	result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{
		"draft_id": draftID,
		"to":       "recipient@example.com",
		"subject":  "Edited",
		"body":     "Edited body",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceExistingDraft {
		t.Errorf("from_source = %v", response["from_source"])
	}
	if response["effective_from"] != "support@example.com" || response["sender_status"] != SenderStatusConfirmed {
		t.Errorf("receipt = %#v", response)
	}
	if response["requested_from"] != "" {
		t.Errorf("requested_from = %v", response["requested_from"])
	}
	if response["thread_id"] != "thread-reply" {
		t.Errorf("thread_id = %v", response["thread_id"])
	}
	update := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft)
	if update.Message.ThreadId != "thread-reply" {
		t.Errorf("UpdateDraft ThreadId = %q", update.Message.ThreadId)
	}
	headers := rawHeaders(t, decodeRawEmail(t, update.Message.Raw))
	if _, address := decodedMailbox(t, headers.Get("From")); address != "support@example.com" {
		t.Errorf("From = %q", headers.Get("From"))
	}
	if headers.Get("Reply-To") != "replies@example.com" {
		t.Errorf("Reply-To = %q", headers.Get("Reply-To"))
	}
	if headers.Get("Subject") != "Edited" {
		t.Errorf("Subject = %q", headers.Get("Subject"))
	}
	assertNoSendAsMutation(t, fx.MockService)
}

func TestGmailUpdateDraft_StoredFromInRawOnly(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
		Id:       "m1",
		ThreadId: "thread-raw",
		Raw:      rawPlainMessage("From: Billing <Billing@Example.com>\r\nSubject: Old\r\n"),
	}})
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(nil), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceExistingDraft || response["effective_from"] != "billing@example.com" {
		t.Fatalf("receipt = %#v", response)
	}
	update := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft)
	if update.Message.ThreadId != "thread-raw" {
		t.Errorf("ThreadId = %q", update.Message.ThreadId)
	}
}

func TestGmailUpdateDraft_ExplicitFromOverridesStored(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	storedFromDraft(fx.MockService, "draft1", "thread1", "Support <support@example.com>")
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(map[string]any{"from": "Billing@Example.com"}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceExplicit || response["requested_from"] != "Billing@Example.com" || response["effective_from"] != "billing@example.com" {
		t.Fatalf("receipt = %#v", response)
	}
	raw := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft).Message.Raw
	if _, address := decodedMailbox(t, rawHeaders(t, decodeRawEmail(t, raw)).Get("From")); address != "billing@example.com" {
		t.Errorf("From address = %s", address)
	}
	assertNoSendAsMutation(t, fx.MockService)
}

func TestGmailUpdateDraft_ExplicitFromRefusedBeforeWrite(t *testing.T) {
	cases := map[string]any{
		"unknown":    "stranger@elsewhere.test",
		"pending":    "pending@example.com",
		"blank":      "   ",
		"non-string": 42,
		"control":    "support@example.com\r\nBcc: evil@example.com",
	}
	for name, from := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			storedFromDraft(fx.MockService, "draft1", "thread1", "support@example.com")
			result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(map[string]any{"from": from}), fx.Deps)
			requireToolFailure(t, result, err, "cannot send as")
			if fx.MockService.WasMethodCalled("UpdateDraft") {
				t.Fatal("refused from still updated the draft")
			}
			assertNoSendAsMutation(t, fx.MockService)
		})
	}
}

func TestGmailUpdateDraft_StoredFromNoLongerAcceptedFailsClosed(t *testing.T) {
	cases := map[string]struct {
		stored string
		wants  []string
	}{
		"revoked alias": {stored: "Old <removed@example.com>", wants: []string{"removed@example.com", "re-validation", "unknown", "pass from"}},
		"pending alias": {stored: "pending@example.com", wants: []string{"pending verification", "pass from"}},
		"unparseable":   {stored: "Undisclosed senders:;", wants: []string{"does not identify a mailbox", "pass from"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			storedFromDraft(fx.MockService, "draft1", "thread1", tc.stored)
			logs := captureLogs(t)
			result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(nil), fx.Deps)
			requireToolFailure(t, result, err, tc.wants...)
			if fx.MockService.WasMethodCalled("UpdateDraft") {
				t.Fatal("draft updated after stored From failed validation")
			}
			if !strings.Contains(logs.String(), "gmail_update_draft refused draft draft1") {
				t.Fatalf("log = %q", logs.String())
			}
			assertNoSendAsMutation(t, fx.MockService)
		})
	}
}

func TestGmailUpdateDraft_ListSendAsFailureFailsClosed(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	storedFromDraft(fx.MockService, "draft1", "thread1", "support@example.com")
	fx.MockService.ListSendAsError = errors.New("settings backend down")
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(nil), fx.Deps)
	requireToolFailure(t, result, err, "settings backend down", "support@example.com")
	if fx.MockService.WasMethodCalled("UpdateDraft") {
		t.Fatal("draft updated without send-as validation")
	}
}

func TestGmailUpdateDraft_NoStoredFromKeepsDefault(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	storedFromDraft(fx.MockService, "draft1", "thread1", "")
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(nil), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceDefault {
		t.Fatalf("from_source = %v", response["from_source"])
	}
	if fx.MockService.WasMethodCalled("ListSendAs") {
		t.Error("ListSendAs called for a draft without From")
	}
	raw := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft).Message.Raw
	if got := rawHeaders(t, decodeRawEmail(t, raw)).Get("From"); got != "" {
		t.Errorf("From = %q", got)
	}
}

func TestGmailSendDraft_RevalidatesStoredFrom(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	storedFromDraft(fx.MockService, "draft1", "thread1", "Support <SUPPORT@example.com>")
	result, err := TestableGmailSendDraft(t.Context(), makeRequest(map[string]any{"draft_id": "draft1"}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceExistingDraft || response["sender_status"] != SenderStatusConfirmed {
		t.Fatalf("receipt = %#v", response)
	}
	if !strings.EqualFold(response["effective_from"].(string), "support@example.com") {
		t.Errorf("effective_from = %v", response["effective_from"])
	}
	assertCallOrder(t, fx.MockService, "GetDraft", "ListSendAs")
	assertCallOrder(t, fx.MockService, "ListSendAs", "SendDraft")
	assertNoSendAsMutation(t, fx.MockService)
}

func TestGmailSendDraft_BlocksUnverifiedStoredFrom(t *testing.T) {
	cases := map[string]struct {
		stored  string
		listErr error
		getErr  error
		wants   []string
	}{
		"pending":     {stored: "pending@example.com", wants: []string{"pending verification", "gmail_update_draft"}},
		"unknown":     {stored: "removed@example.com", wants: []string{"unknown"}},
		"unparseable": {stored: "not a mailbox", wants: []string{"does not identify a mailbox"}},
		"list error":  {stored: "support@example.com", listErr: errors.New("settings backend down"), wants: []string{"settings backend down"}},
		"get error":   {stored: "support@example.com", getErr: errors.New("draft read failed"), wants: []string{"cannot read the existing draft", "draft read failed"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			storedFromDraft(fx.MockService, "draft1", "thread1", tc.stored)
			fx.MockService.ListSendAsError = tc.listErr
			if tc.getErr != nil {
				fx.MockService.GetDraftErrors = map[string]error{"draft1": tc.getErr}
			}
			logs := captureLogs(t)
			result, err := TestableGmailSendDraft(t.Context(), makeRequest(map[string]any{"draft_id": "draft1"}), fx.Deps)
			requireToolFailure(t, result, err, tc.wants...)
			if fx.MockService.WasMethodCalled("SendDraft") {
				t.Fatal("draft sent despite failed From validation")
			}
			if !strings.Contains(logs.String(), "gmail_send_draft") {
				t.Fatalf("log = %q", logs.String())
			}
			assertNoSendAsMutation(t, fx.MockService)
		})
	}
}

func TestGmailSendDraft_NoStoredFromUsesDefault(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	storedFromDraft(fx.MockService, "draft1", "thread1", "")
	result, err := TestableGmailSendDraft(t.Context(), makeRequest(map[string]any{"draft_id": "draft1"}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceDefault {
		t.Fatalf("from_source = %v", response["from_source"])
	}
	if fx.MockService.WasMethodCalled("ListSendAs") {
		t.Error("ListSendAs called for a draft without From")
	}
}

func TestGmailReply_GroupAndCommentRecipients(t *testing.T) {
	cases := []struct {
		name    string
		headers []*gmail.MessagePartHeader
		want    string
		source  string
	}{
		{
			name:    "empty group with primary delivered-to",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "undisclosed-recipients:;"}, {Name: "Delivered-To", Value: "test@example.com"}},
			source:  FromSourceDefault,
		},
		{
			name:    "named group containing accepted alias",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "Team: a@elsewhere.test, Support <support@example.com>;"}},
			want:    "support@example.com",
			source:  FromSourceInboundRecipient,
		},
		{
			name:    "address with trailing comment",
			headers: []*gmail.MessagePartHeader{{Name: "Cc", Value: "john@elsewhere.test (John), billing@example.com (Billing desk)"}},
			want:    "billing@example.com",
			source:  FromSourceInboundRecipient,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "placeholder@example.com", "Body", nil)
			msg.Payload.Headers = append(msg.Payload.Headers, tc.headers...)
			fx.MockService.AddMessage(msg)
			result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{"message_id": "msg123", "body": "Reply"}), fx.Deps)
			response := requireToolSuccess(t, result, err)
			if response["from_source"] != tc.source {
				t.Fatalf("from_source = %v", response["from_source"])
			}
			got := rawHeaders(t, decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)).Get("From")
			if tc.want == "" {
				if got != "" {
					t.Fatalf("From = %q", got)
				}
				return
			}
			if _, address := decodedMailbox(t, got); address != tc.want {
				t.Fatalf("From address = %s (%q)", address, got)
			}
		})
	}
}

func TestMailboxesFromHeaderList(t *testing.T) {
	cases := []struct {
		value   string
		want    []string
		wantErr bool
	}{
		{value: "undisclosed-recipients:;", want: []string{}},
		{value: "Team: a@elsewhere.test, b@elsewhere.test;", want: []string{"a@elsewhere.test", "b@elsewhere.test"}},
		{value: "john@elsewhere.test (John)", want: []string{"john@elsewhere.test"}},
		{value: "=?windows-1252?q?Caf=E9?= <support@example.com>", want: []string{"support@example.com"}},
		{value: "a@elsewhere.test,\r\n b@elsewhere.test", want: []string{"a@elsewhere.test", "b@elsewhere.test"}},
		{value: "not an address :::", wantErr: true},
		{value: "<unclosed@example.com", wantErr: true},
		{value: "Team: Support <support@example.com>", wantErr: true},
		{value: "\"Team: Support\" <support@example.com>", want: []string{"support@example.com"}},
		{value: "Support (Team: desk) <support@example.com>", want: []string{"support@example.com"}},
	}
	for _, tc := range cases {
		got, err := mailboxesFromHeaderList(tc.value)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: expected error, got %v", tc.value, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", tc.value, err)
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %v want %v", tc.value, got, tc.want)
		}
	}
}

// replyDraft adds a plain-text reply draft carrying threading headers.
func replyDraft(m *MockGmailService, subject string) {
	m.AddDraft(&gmail.Draft{
		Id: "draft1",
		Message: &gmail.Message{
			Id:       "draft1-msg",
			ThreadId: "thread-orig",
			Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
				{Name: "From", Value: "Support <support@example.com>"},
				{Name: "Subject", Value: subject},
				{Name: "In-Reply-To", Value: "<orig@example.com>"},
				{Name: "References", Value: "<root@example.com> <orig@example.com>"},
			}},
		},
	})
}

func assertReplyLinkage(t *testing.T, fx *GmailTestFixtures, wantSubject string) {
	t.Helper()
	update := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft)
	if update.Message.ThreadId != "thread-orig" {
		t.Errorf("ThreadId = %q", update.Message.ThreadId)
	}
	headers := rawHeaders(t, decodeRawEmail(t, update.Message.Raw))
	if got := headers.Get("In-Reply-To"); got != "<orig@example.com>" {
		t.Errorf("In-Reply-To = %q", got)
	}
	if got := headers.Get("References"); got != "<root@example.com> <orig@example.com>" {
		t.Errorf("References = %q", got)
	}
	if got := decodeSubject(headers.Get("Subject")); got != wantSubject {
		t.Errorf("Subject = %q, want %q", got, wantSubject)
	}
}

func TestGmailUpdateDraft_ReplyBodyOnlyPreservesLinkage(t *testing.T) {
	for _, subject := range []string{"Re: Quarterly plan", "Re: Café — 会議"} {
		for name, extra := range map[string]map[string]any{
			"subject omitted": {},
			"subject blank":   {"subject": "  "},
		} {
			t.Run(name+"/"+subject, func(t *testing.T) {
				fx := NewGmailTestFixtures()
				seedMailbox(fx.MockService)
				replyDraft(fx.MockService, subject)
				args := map[string]any{"draft_id": "draft1", "to": "sender@example.com", "body": "Edited reply"}
				for k, v := range extra {
					args[k] = v
				}
				result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(args), fx.Deps)
				requireToolSuccess(t, result, err)
				assertReplyLinkage(t, fx, subject)
			})
		}
	}
}

func TestGmailUpdateDraft_ReplyEncodedStoredSubjectNotDoubleEncoded(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
		Id:       "m1",
		ThreadId: "thread-orig",
		Raw:      rawPlainMessage("From: support@example.com\r\nSubject: =?utf-8?q?Re:_Caf=C3=A9?=\r\nIn-Reply-To: <orig@example.com>\r\nReferences: <root@example.com> <orig@example.com>\r\n"),
	}})
	result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{"draft_id": "draft1", "body": "Edited"}), fx.Deps)
	requireToolSuccess(t, result, err)
	assertReplyLinkage(t, fx, "Re: Café")

	fx.MockService.MethodCalls = nil
	result, err = TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{"draft_id": "draft1", "subject": "Re: Café", "body": "Again"}), fx.Deps)
	requireToolSuccess(t, result, err)
	assertReplyLinkage(t, fx, "Re: Café")
}

func TestGmailUpdateDraft_ReplySameSubjectSucceeds(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	replyDraft(fx.MockService, "Re: Quarterly plan")
	result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{
		"draft_id": "draft1", "to": "sender@example.com", "subject": " Re: Quarterly plan ", "body": "Edited reply",
	}), fx.Deps)
	requireToolSuccess(t, result, err)
	assertReplyLinkage(t, fx, "Re: Quarterly plan")
}

func TestGmailUpdateDraft_ReplyChangedSubjectRefused(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	replyDraft(fx.MockService, "Re: Quarterly plan")
	logs := captureLogs(t)
	result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{
		"draft_id": "draft1", "to": "sender@example.com", "subject": "Something else", "body": "Edited reply",
	}), fx.Deps)
	requireToolFailure(t, result, err, "breaks Gmail thread linkage", "Re: Quarterly plan", "Something else")
	if fx.MockService.WasMethodCalled("UpdateDraft") {
		t.Fatal("subject change on reply draft was written")
	}
	if !strings.Contains(logs.String(), "refused reply draft draft1") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestGmailUpdateDraft_ThreadOnlyDraftAllowsSubjectChange(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	storedFromDraft(fx.MockService, "draft1", "thread1", "support@example.com")
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(map[string]any{"subject": "Renamed"}), fx.Deps)
	requireToolSuccess(t, result, err)
	update := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft)
	if update.Message.ThreadId != "thread1" {
		t.Errorf("ThreadId = %q", update.Message.ThreadId)
	}
	if got := rawHeaders(t, decodeRawEmail(t, update.Message.Raw)).Get("Subject"); got != "Renamed" {
		t.Errorf("Subject = %q", got)
	}
}

func TestDraftTools_BlankStoredFromFailsClosed(t *testing.T) {
	sources := map[string]func(m *MockGmailService){
		"payload": func(m *MockGmailService) {
			m.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
				Id: "m1", ThreadId: "thread1",
				Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{{Name: "From", Value: "   "}}},
			}})
		},
		"raw": func(m *MockGmailService) {
			m.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
				Id: "m1", ThreadId: "thread1",
				Raw: rawPlainMessage("From: \r\nSubject: Old\r\n"),
			}})
		},
	}
	tools := map[string]struct {
		handler func(context.Context, *mcp.CallToolRequest, *GmailHandlerDeps) (*mcp.CallToolResult, error)
		args    map[string]any
		write   string
	}{
		"gmail_update_draft": {TestableGmailUpdateDraft, map[string]any{"draft_id": "draft1", "to": "r@example.com", "body": "B"}, "UpdateDraft"},
		"gmail_send_draft":   {TestableGmailSendDraft, map[string]any{"draft_id": "draft1"}, "SendDraft"},
	}
	for srcName, seed := range sources {
		for toolName, tc := range tools {
			t.Run(toolName+"/"+srcName, func(t *testing.T) {
				fx := NewGmailTestFixtures()
				seedMailbox(fx.MockService)
				seed(fx.MockService)
				logs := captureLogs(t)
				result, err := tc.handler(t.Context(), makeRequest(tc.args), fx.Deps)
				requireToolFailure(t, result, err, "present but blank")
				if fx.MockService.WasMethodCalled(tc.write) {
					t.Fatalf("%s ran with a blank stored From", tc.write)
				}
				if !strings.Contains(logs.String(), toolName+" refused draft draft1") || !strings.Contains(logs.String(), "present but blank") {
					t.Fatalf("log = %q", logs.String())
				}
			})
		}
	}
}

func TestGmailUpdateDraft_SubjectWithCRLFRefused(t *testing.T) {
	for name, seed := range map[string]func(m *MockGmailService){
		"reply draft": func(m *MockGmailService) { replyDraft(m, "Re: Quarterly plan") },
		"plain draft": func(m *MockGmailService) { storedFromDraft(m, "draft1", "thread1", "support@example.com") },
	} {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			seed(fx.MockService)
			logs := captureLogs(t)
			result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(map[string]any{"subject": "Re: Quarterly plan\r\n"}), fx.Deps)
			requireToolFailure(t, result, err, "invalid subject")
			if fx.MockService.WasMethodCalled("UpdateDraft") {
				t.Fatal("subject with CRLF was written")
			}
			if !strings.Contains(logs.String(), "refused draft draft1") {
				t.Fatalf("log = %q", logs.String())
			}
		})
	}
}

func TestGmailUpdateDraft_ExplicitFromRefusalLogged(t *testing.T) {
	for name, tc := range map[string]struct {
		from    string
		listErr error
		reason  string
	}{
		"unknown alias":    {from: "stranger@elsewhere.test", reason: "unknown"},
		"list send-as err": {from: "support@example.com", listErr: errors.New("settings backend down"), reason: "settings backend down"},
	} {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			storedFromDraft(fx.MockService, "draft1", "thread1", "support@example.com")
			fx.MockService.ListSendAsError = tc.listErr
			logs := captureLogs(t)
			result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(map[string]any{"from": tc.from}), fx.Deps)
			text := requireToolFailure(t, result, err, "cannot send as", tc.reason)
			if fx.MockService.WasMethodCalled("UpdateDraft") {
				t.Fatal("refused from still updated the draft")
			}
			account := accountLabel(resolvedAccountLabel(makeRequest(nil), fx.Deps))
			line := logs.String()
			for _, want := range []string{"refused explicit from for draft draft1", "account " + account, tc.reason} {
				if !strings.Contains(line, want) {
					t.Errorf("log missing %q: %q", want, line)
				}
			}
			if strings.Contains(text, "refused explicit from") {
				t.Errorf("caller error changed: %q", text)
			}
		})
	}
}

func TestMailboxesFromHeaderList_UnterminatedGroupFailsClosed(t *testing.T) {
	for _, value := range []string{
		"Team: Support <support@example.com>",
		"billing@example.com, Team: Support <support@example.com>",
	} {
		t.Run(value, func(t *testing.T) {
			got, err := mailboxesFromHeaderList(value)
			if !errors.Is(err, errUnterminatedGroup) {
				t.Fatalf("err = %v, got %v", err, got)
			}
			if slices.Contains(got, "support@example.com") || slices.Contains(got, "billing@example.com") {
				t.Fatalf("fallback returned mailboxes %v", got)
			}
		})
	}
}

func TestGmailReply_UnterminatedGroupFailsClosed(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "placeholder@example.com", "Body", nil)
	msg.Payload.Headers = append(msg.Payload.Headers, &gmail.MessagePartHeader{
		Name: "Cc", Value: "Team: Support <support@example.com>",
	})
	fx.MockService.AddMessage(msg)
	logs := captureLogs(t)
	result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{"message_id": "msg123", "body": "Reply"}), fx.Deps)
	requireToolFailure(t, result, err, "cannot send as", "support@example.com", "missing ';'")
	if fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("unterminated group matched an alias and sent")
	}
	if !strings.Contains(logs.String(), "reply recipient headers") || !strings.Contains(logs.String(), "missing ';'") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestDraftTools_DuplicateFromHeadersFailClosed(t *testing.T) {
	sources := map[string]func(m *MockGmailService){
		"payload": func(m *MockGmailService) {
			m.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
				Id: "m1", ThreadId: "thread1",
				Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
					{Name: "From", Value: "Support <support@example.com>"},
					{Name: "FROM", Value: "Billing <billing@example.com>"},
				}},
			}})
		},
		"raw": func(m *MockGmailService) {
			m.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
				Id: "m1", ThreadId: "thread1",
				Raw: rawPlainMessage("From: support@example.com\r\nFrom: billing@example.com\r\nSubject: Old\r\n"),
			}})
		},
		"raw beneath one payload header": func(m *MockGmailService) {
			m.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
				Id: "m1", ThreadId: "thread1",
				Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
					{Name: "From", Value: "Support <support@example.com>"},
				}},
				Raw: rawPlainMessage("From: support@example.com\r\nFrom: billing@example.com\r\nSubject: Old\r\n"),
			}})
		},
	}
	tools := map[string]struct {
		handler func(context.Context, *mcp.CallToolRequest, *GmailHandlerDeps) (*mcp.CallToolResult, error)
		args    map[string]any
		write   string
	}{
		"gmail_update_draft": {TestableGmailUpdateDraft, map[string]any{"draft_id": "draft1", "to": "r@example.com", "body": "B"}, "UpdateDraft"},
		"gmail_send_draft":   {TestableGmailSendDraft, map[string]any{"draft_id": "draft1"}, "SendDraft"},
		"gmail_update_draft explicit from": {TestableGmailUpdateDraft, map[string]any{
			"draft_id": "draft1", "to": "r@example.com", "body": "B", "from": "support@example.com",
		}, "UpdateDraft"},
	}
	for srcName, seed := range sources {
		want := "2 in payload headers"
		if srcName != "payload" {
			want = "2 in the raw message"
		}
		for toolName, tc := range tools {
			t.Run(toolName+"/"+srcName, func(t *testing.T) {
				fx := NewGmailTestFixtures()
				seedMailbox(fx.MockService)
				seed(fx.MockService)
				logs := captureLogs(t)
				result, err := tc.handler(t.Context(), makeRequest(tc.args), fx.Deps)
				requireToolFailure(t, result, err, "multiple separate From headers", want)
				if fx.MockService.WasMethodCalled(tc.write) {
					t.Fatalf("%s ran with duplicate From headers", tc.write)
				}
				if fx.MockService.WasMethodCalled("ListSendAs") {
					t.Fatal("sender lookup ran before duplicate From headers were rejected")
				}
				if !strings.Contains(logs.String(), "multiple separate From headers") || !strings.Contains(logs.String(), want) {
					t.Fatalf("log = %q", logs.String())
				}
			})
		}
	}
}

func TestGmailUpdateDraft_SingleFromInPayloadAndRaw(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
		Id: "m1", ThreadId: "thread1",
		Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
			{Name: "From", Value: "Support <support@example.com>"},
			{Name: "Subject", Value: "Old"},
		}},
		Raw: rawPlainMessage("From: Support <support@example.com>\r\nSubject: Old\r\n"),
	}})
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(nil), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceExistingDraft || response["effective_from"] != "support@example.com" {
		t.Fatalf("receipt = %#v", response)
	}
}

func TestGmailUpdateDraft_FoldedThreadingHeadersAccepted(t *testing.T) {
	cases := []struct {
		name       string
		inReplyTo  string
		references string
		wantRefs   string
	}{
		{
			name:       "crlf space",
			inReplyTo:  "<orig@example.com>\r\n ",
			references: "<root@example.com>\r\n <orig@example.com>",
			wantRefs:   "<root@example.com> <orig@example.com>",
		},
		{
			name:       "crlf tab",
			inReplyTo:  "<orig@example.com>\r\n\t",
			references: "<root@example.com>\r\n\t<orig@example.com>",
			wantRefs:   "<root@example.com>\t<orig@example.com>",
		},
		{
			name:       "lf space",
			inReplyTo:  "<orig@example.com>\n ",
			references: "<root@example.com>\n <orig@example.com>",
			wantRefs:   "<root@example.com> <orig@example.com>",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
				Id: "m1", ThreadId: "thread-orig",
				Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
					{Name: "From", Value: "Support <support@example.com>"},
					{Name: "Subject", Value: "Re: Quarterly plan"},
					{Name: "In-Reply-To", Value: tc.inReplyTo},
					{Name: "References", Value: tc.references},
				}},
			}})
			result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{
				"draft_id": "draft1", "to": "sender@example.com", "body": "Edited reply",
			}), fx.Deps)
			requireToolSuccess(t, result, err)
			headers := rawHeaders(t, decodeRawEmail(t, lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft).Message.Raw))
			if got := headers.Get("In-Reply-To"); got != "<orig@example.com>" {
				t.Errorf("In-Reply-To = %q", got)
			}
			if got := headers.Get("References"); got != tc.wantRefs {
				t.Errorf("References = %q", got)
			}
		})
	}
}

func TestGmailUpdateDraft_ThreadingHeaderInjectionRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
	}{
		{name: "crlf", value: "<root@example.com>\r\nBcc: evil@example.com"},
		{name: "lf", value: "<root@example.com>\nBcc: evil@example.com"},
		{name: "cr", value: "<root@example.com>\rBcc: evil@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
				Id: "m1", ThreadId: "thread-orig",
				Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
					{Name: "From", Value: "Support <support@example.com>"},
					{Name: "Subject", Value: "Re: Quarterly plan"},
					{Name: "In-Reply-To", Value: "<orig@example.com>"},
					{Name: "References", Value: tc.value},
				}},
			}})
			logs := captureLogs(t)
			result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{
				"draft_id": "draft1", "to": "sender@example.com", "body": "Edited reply",
			}), fx.Deps)
			requireToolFailure(t, result, err, "stored References header is invalid", "line breaks")
			if fx.MockService.WasMethodCalled("UpdateDraft") {
				t.Fatal("injected References header was written")
			}
			if !strings.Contains(logs.String(), "refused draft draft1") || !strings.Contains(logs.String(), "References") {
				t.Fatalf("log = %q", logs.String())
			}
		})
	}
}

func TestGmailUpdateDraft_LongReferencesFolded(t *testing.T) {
	id := "<" + strings.Repeat("a", 40) + "@example.com>"
	ids := make([]string, 30)
	for i := range ids {
		ids[i] = id
	}
	references := strings.Join(ids, " ")
	if len("References: ")+len(references) <= rfc5322MaxLineLen {
		t.Fatalf("fixture is only %d octets", len("References: ")+len(references))
	}
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
		Id: "m1", ThreadId: "thread-orig",
		Payload: &gmail.MessagePart{MimeType: "text/plain", Headers: []*gmail.MessagePartHeader{
			{Name: "From", Value: "Support <support@example.com>"},
			{Name: "Subject", Value: "Re: Quarterly plan"},
			{Name: "In-Reply-To", Value: "<orig@example.com>"},
			{Name: "References", Value: references},
		}},
	}})
	result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{
		"draft_id": "draft1", "to": "sender@example.com", "body": "Edited reply",
	}), fx.Deps)
	requireToolSuccess(t, result, err)
	decoded := decodeRawEmail(t, lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft).Message.Raw)
	assertHeaderLinesWithin(t, decoded, rfc5322MaxLineLen)
	if !strings.Contains(decoded, "\r\n ") {
		t.Fatal("long References header was not folded")
	}
	if got := rawHeaders(t, decoded).Get("References"); got != references {
		t.Fatalf("unfolded References = %q", got)
	}
}

func assertHeaderLinesWithin(t *testing.T, raw string, limit int) {
	t.Helper()
	for i, line := range strings.Split(raw, "\r\n") {
		if len(line) > limit {
			t.Errorf("line %d is %d octets, limit %d: %.80q", i, len(line), limit, line)
		}
		if strings.Count(line, "<") != strings.Count(line, ">") {
			t.Errorf("line %d splits a message-id: %q", i, line)
		}
	}
}
