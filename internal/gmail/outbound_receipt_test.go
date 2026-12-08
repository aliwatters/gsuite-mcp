package gmail

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func assertAcceptedReceipt(t *testing.T, response map[string]any, account, operation string) {
	t.Helper()
	if response["account"] != account {
		t.Errorf("account = %v, want %s", response["account"], account)
	}
	if response["operation"] != operation {
		t.Errorf("operation = %v, want %s", response["operation"], operation)
	}
	if response["delivery_status"] != DeliveryStatusAcceptedByAPI {
		t.Errorf("delivery_status = %v", response["delivery_status"])
	}
	raw, _ := response["timestamp"].(string)
	ts, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Errorf("timestamp %q: %v", raw, err)
		return
	}
	if ts.Location() != time.UTC {
		t.Errorf("timestamp zone = %v", ts.Location())
	}
	if time.Since(ts) > 2*time.Minute || time.Until(ts) > time.Minute {
		t.Errorf("timestamp %s is not current", raw)
	}
}

func sendOK(t *testing.T, deps *GmailHandlerDeps, args map[string]any) map[string]any {
	t.Helper()
	result, err := TestableGmailSend(t.Context(), makeRequest(args), deps)
	return requireToolSuccess(t, result, err)
}

func replyOK(t *testing.T, deps *GmailHandlerDeps, args map[string]any) map[string]any {
	t.Helper()
	result, err := TestableGmailReply(t.Context(), makeRequest(args), deps)
	return requireToolSuccess(t, result, err)
}

func draftOK(t *testing.T, deps *GmailHandlerDeps, args map[string]any) map[string]any {
	t.Helper()
	result, err := TestableGmailDraft(t.Context(), makeRequest(args), deps)
	return requireToolSuccess(t, result, err)
}

func sendDraftOK(t *testing.T, deps *GmailHandlerDeps, args map[string]any) map[string]any {
	t.Helper()
	result, err := TestableGmailSendDraft(t.Context(), makeRequest(args), deps)
	return requireToolSuccess(t, result, err)
}

func updateOK(t *testing.T, deps *GmailHandlerDeps) map[string]any {
	t.Helper()
	result, err := TestableGmailUpdateDraft(t.Context(), updateDraftRequest(nil), deps)
	return requireToolSuccess(t, result, err)
}

func auditOK(t *testing.T, deps *GmailHandlerDeps, args map[string]any) map[string]any {
	t.Helper()
	result, err := TestableGmailListSentAudit(t.Context(), makeRequest(args), deps)
	return requireToolSuccess(t, result, err)
}

func assertNoSecret(t *testing.T, response map[string]any, secrets ...string) {
	t.Helper()
	blob := propertyText(response)
	for _, secret := range secrets {
		if secret != "" && strings.Contains(blob, secret) {
			t.Errorf("response contains %q", secret)
		}
	}
}

func TestMailboxIdentityComparison(t *testing.T) {
	cases := []struct {
		stored, selected string
		match            bool
	}{
		{stored: "support@example.com", selected: "support@example.com", match: true},
		{stored: "Support@Example.com", selected: "support@example.com", match: true},
		{stored: "first.last@gmail.com", selected: "firstlast@googlemail.com", match: true},
		{stored: "first.last@example.com", selected: "firstlast@example.com", match: false},
		{stored: "user+tag@gmail.com", selected: "user@gmail.com", match: false},
		{stored: "User+tag@gmail.com", selected: "user+tag@gmail.com", match: true},
		{stored: "other@example.com", selected: "support@example.com", match: false},
	}
	for _, tc := range cases {
		if got := mailboxesMatch(tc.stored, tc.selected); got != tc.match {
			t.Errorf("mailboxesMatch(%q, %q) = %v, want %v", tc.stored, tc.selected, got, tc.match)
		}
	}
}

func TestOutboundProvenanceUsesServiceAccount(t *testing.T) {
	work := NewMockGmailService()
	work.Profile.EmailAddress = "work@example.com"
	for _, operation := range []string{"send", "audit"} {
		t.Run(operation, func(t *testing.T) {
			lookups := 0
			deps := &GmailHandlerDeps{
				EmailResolver: func(*mcp.CallToolRequest) (string, error) {
					lookups++
					if lookups == 1 {
						return "work@example.com", nil
					}
					return "personal@example.com", nil
				},
				ServiceFactory: accountGmailFactory{"work@example.com": work},
			}
			var result map[string]any
			switch operation {
			case "send":
				result = sendOK(t, deps, map[string]any{"to": "recipient@example.com", "body": "sample"})
			case "audit":
				result = auditOK(t, deps, nil)
			}
			if result["account"] != "work@example.com" || lookups != 1 {
				t.Fatalf("work service produced account %q after %d lookups", result["account"], lookups)
			}
		})
	}
}

func TestConfirmSentSender_SkippedReadIsNotVerified(t *testing.T) {
	logs := captureLogs(t)
	receipt := ConfirmSentSender(t.Context(), nil, "msg-1", OutboundSender{
		Address:       "support@example.com",
		RequestedFrom: "support@example.com",
		FromSource:    FromSourceExplicit,
	}, OutboundReceiptMeta{Account: common.TestEmail, Operation: OperationSend, MessageID: "msg-1"})
	if receipt.ReadbackStatus != ReadbackStatusSkipped || receipt.SenderStatus != SenderStatusUnconfirmed {
		t.Fatalf("receipt = %#v", receipt)
	}
	if receipt.SenderStatus == SenderStatusConfirmed || receipt.ReadbackStatus == ReadbackStatusVerified || receipt.AliasRewritten || receipt.EffectiveFrom != "" {
		t.Fatalf("skipped readback claimed a verified sender: %#v", receipt)
	}
	if !strings.Contains(logs.String(), "readback skipped") || strings.Contains(logs.String(), "readback_status=verified") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestOutboundReceipt_EmptySentMetadataIsNotVerified(t *testing.T) {
	for name, message := range map[string]*gmail.Message{"null": nil, "empty object": {}} {
		t.Run(name, func(t *testing.T) {
			mock := NewMockGmailService()
			seedMailbox(mock)
			deps := common.NewTestFixtures[GmailService](emptySentMetadataService{mock, message}).Deps
			logs := captureLogs(t)
			result := sendOK(t, deps, map[string]any{"to": "recipient@example.com", "body": "sample", "from": "support@example.com"})
			assertAcceptedReceipt(t, result, common.TestEmail, OperationSend)
			if result["readback_status"] != ReadbackStatusFailed || result["sender_status"] != SenderStatusUnconfirmed || result["effective_from"] != "" {
				t.Fatalf("empty stored message produced receipt %#v", result)
			}
			if !strings.Contains(logs.String(), "metadata readback failed") || !strings.Contains(logs.String(), "no message id") {
				t.Fatalf("metadata failure was not logged: %q", logs.String())
			}
		})
	}
}

type emptySentMetadataService struct {
	*MockGmailService
	message *gmail.Message
}

func (s emptySentMetadataService) GetMessage(context.Context, string, string) (*gmail.Message, error) {
	return s.message, nil
}

func TestOutboundReceipt_PrimaryAndAlias(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	primary := sendOK(t, fx.Deps, map[string]any{
		"to":      "recipient@example.com",
		"subject": "Primary",
		"body":    "PRIMARY-SECRET-BODY",
	})
	assertAcceptedReceipt(t, primary, common.TestEmail, OperationSend)
	if primary["from_source"] != FromSourceDefault || primary["effective_from"] != common.TestEmail || primary["sender_status"] != SenderStatusConfirmed {
		t.Fatalf("primary = %#v", primary)
	}
	if primary["requested_from"] != "" || primary["effective_reply_to"] != "" || primary["alias_rewritten"] != false || primary["readback_status"] != ReadbackStatusVerified {
		t.Fatalf("primary receipt = %#v", primary)
	}
	if primary["message_id"] == "" || primary["message_id"] != primary["id"] || primary["thread_id"] == "" {
		t.Fatalf("primary ids = %#v", primary)
	}
	assertNoSecret(t, primary, "PRIMARY-SECRET-BODY")

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	alias := sendOK(t, fx.Deps, map[string]any{
		"to":      "recipient@example.com",
		"subject": "Alias",
		"body":    "ALIAS-SECRET-BODY",
		"from":    "support@example.com",
		"account": "work@example.com",
	})
	assertAcceptedReceipt(t, alias, "work@example.com", OperationSend)
	if alias["effective_from"] != "support@example.com" || alias["from_source"] != FromSourceExplicit || alias["sender_status"] != SenderStatusConfirmed {
		t.Fatalf("alias = %#v", alias)
	}
	if alias["effective_reply_to"] != "replies@example.com" || alias["requested_from"] != "support@example.com" || alias["alias_rewritten"] != false {
		t.Fatalf("alias receipt = %#v", alias)
	}
	if alias["account"] == alias["effective_from"] {
		t.Fatal("authenticated account collapsed into the alias")
	}
	assertNoSecret(t, alias, "ALIAS-SECRET-BODY")
}

func TestGmailStoredSenderHeader(t *testing.T) {
	fx := NewGmailTestFixtures()
	msg := auditMessage("sent1", "Support <support@example.com>", "one@example.com", time.Now(), []string{"SENT"})
	setMockHeader(msg, "Sender", "Delegate <delegate@example.com>")
	fx.MockService.AddMessage(msg)

	receipt := make(map[string]any)
	selected := OutboundSender{Address: "support@example.com"}
	putSenderReceipt(receipt, ConfirmSentSender(t.Context(), fx.MockService, msg.Id, selected, OutboundReceiptMeta{Account: common.TestEmail}))
	record := auditRecords(t, auditOK(t, fx.Deps, map[string]any{"message_id": msg.Id}))[0]
	for name, fields := range map[string]map[string]any{"receipt": receipt, "audit": record} {
		if fields["effective_from"] != "support@example.com" || fields["effective_sender"] != "delegate@example.com" {
			t.Errorf("%s did not distinguish From and Sender: %#v", name, fields)
		}
	}
}

func TestOutboundReceipt_Operations(t *testing.T) {
	t.Run("reply", func(t *testing.T) {
		fx := NewGmailTestFixtures()
		seedMailbox(fx.MockService)
		fx.MockService.AddMessage(newTestMessage("msg123", "thread123", "Original", "sender@example.com", "external@example.com", "ORIGINAL-SECRET", nil))
		response := replyOK(t, fx.Deps, map[string]any{
			"message_id": "msg123",
			"body":       "REPLY-SECRET",
			"from":       "support@example.com",
		})
		assertAcceptedReceipt(t, response, common.TestEmail, OperationReply)
		if response["thread_id"] != "thread123" || response["effective_from"] != "support@example.com" || response["from_source"] != FromSourceExplicit {
			t.Fatalf("reply = %#v", response)
		}
		assertNoSecret(t, response, "ORIGINAL-SECRET", "REPLY-SECRET")
	})

	t.Run("forward", func(t *testing.T) {
		fx := NewGmailTestFixtures()
		seedMailbox(fx.MockService)
		seedForwardOriginal(fx.MockService, fwdPlainOriginal)
		response := runForward(t, fx, map[string]any{"from": "support@example.com", "note": "FORWARD-SECRET-NOTE"})
		assertAcceptedReceipt(t, response, common.TestEmail, OperationForward)
		if response["effective_reply_to"] != "replies@example.com" || response["readback_status"] != ReadbackStatusVerified {
			t.Fatalf("forward = %#v", response)
		}
		assertNoSecret(t, response, "FORWARD-SECRET-NOTE")
	})

	t.Run("draft_update", func(t *testing.T) {
		fx := NewGmailTestFixtures()
		seedMailbox(fx.MockService)
		storedFromDraft(fx.MockService, "draft1", "thread-reply", "support@example.com")
		response := updateOK(t, fx.Deps)
		assertAcceptedReceipt(t, response, common.TestEmail, OperationDraftUpdate)
		if response["draft_id"] != "draft1" || response["from_source"] != FromSourceExistingDraft || response["effective_from"] != "support@example.com" {
			t.Fatalf("update = %#v", response)
		}
		if response["thread_id"] != "thread-reply" {
			t.Fatalf("thread_id = %v", response["thread_id"])
		}
	})
}

func TestOutboundReceipt_DraftToSendCorrelation(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	created := draftOK(t, fx.Deps, map[string]any{
		"to":      "recipient@example.com",
		"subject": "Queued",
		"body":    "DRAFT-SECRET-BODY",
		"from":    "support@example.com",
	})
	assertAcceptedReceipt(t, created, common.TestEmail, OperationDraftCreate)
	draftID, _ := created["id"].(string)
	if created["draft_id"] != draftID || created["message_id"] == "" || created["effective_from"] != "support@example.com" {
		t.Fatalf("created = %#v", created)
	}
	assertNoSecret(t, created, "DRAFT-SECRET-BODY")

	sent := sendDraftOK(t, fx.Deps, map[string]any{
		"draft_id": draftID,
	})
	assertAcceptedReceipt(t, sent, common.TestEmail, OperationSendDraft)
	if sent["draft_id"] != draftID || sent["message_id"] != sent["id"] || sent["message_id"] == created["message_id"] {
		t.Fatalf("sent ids draft=%v message=%v created_message=%v", sent["draft_id"], sent["message_id"], created["message_id"])
	}
	if sent["from_source"] != FromSourceExistingDraft || sent["effective_from"] != "support@example.com" || sent["sender_status"] != SenderStatusConfirmed {
		t.Fatalf("sent = %#v", sent)
	}
	if sent["readback_status"] != ReadbackStatusVerified || sent["effective_reply_to"] != "replies@example.com" {
		t.Fatalf("sent receipt = %#v", sent)
	}
	assertNoSecret(t, sent, "DRAFT-SECRET-BODY")
}

func TestOutboundReceipt_RewriteAndMismatch(t *testing.T) {
	t.Run("case normalization stays confirmed", func(t *testing.T) {
		fx := NewGmailTestFixtures()
		seedMailbox(fx.MockService)
		fx.MockService.StoredFromOverride = "Support@Example.com"
		logs := captureLogs(t)
		response := sendOK(t, fx.Deps, map[string]any{
			"to":   "recipient@example.com",
			"body": "CASE-SECRET",
			"from": "support@example.com",
		})
		if response["sender_status"] != SenderStatusConfirmed || response["effective_from"] != "Support@Example.com" || response["alias_rewritten"] != true {
			t.Fatalf("response = %#v", response)
		}
		if !strings.Contains(response["mismatch"].(string), "normalized") || response["readback_status"] != ReadbackStatusVerified {
			t.Fatalf("diagnostic = %#v", response)
		}
		if !strings.Contains(logs.String(), "alias_rewritten=true") || strings.Contains(logs.String(), "CASE-SECRET") {
			t.Fatalf("log = %q", logs.String())
		}
	})

	t.Run("gmail canonicalization stays confirmed", func(t *testing.T) {
		fx := NewGmailTestFixtures()
		seedMailbox(fx.MockService)
		addSendAs(fx.MockService, "first.last@gmail.com", "First", "accepted", false, false, "")
		fx.MockService.StoredFromOverride = "firstlast@googlemail.com"
		response := sendOK(t, fx.Deps, map[string]any{
			"to":   "recipient@example.com",
			"body": "Body",
			"from": "first.last@gmail.com",
		})
		if response["sender_status"] != SenderStatusConfirmed || response["effective_from"] != "firstlast@googlemail.com" || response["alias_rewritten"] != true {
			t.Fatalf("response = %#v", response)
		}
		if !strings.Contains(response["mismatch"].(string), "normalized") {
			t.Fatalf("mismatch = %v", response["mismatch"])
		}
	})

	t.Run("different mailbox is a mismatch", func(t *testing.T) {
		fx := NewGmailTestFixtures()
		seedMailbox(fx.MockService)
		fx.MockService.StoredFromOverride = "other@example.com"
		logs := captureLogs(t)
		response := sendOK(t, fx.Deps, map[string]any{
			"to":   "recipient@example.com",
			"body": "MISMATCH-SECRET",
			"from": "support@example.com",
		})
		if response["sender_status"] != SenderStatusUnconfirmed || response["effective_from"] != "other@example.com" || response["alias_rewritten"] != true {
			t.Fatalf("response = %#v", response)
		}
		diagnostic, _ := response["mismatch"].(string)
		if !strings.Contains(diagnostic, "differs") || !strings.Contains(diagnostic, "other@example.com") || !strings.Contains(diagnostic, "support@example.com") {
			t.Fatalf("mismatch = %q", diagnostic)
		}
		if response["readback_status"] != ReadbackStatusVerified || response["delivery_status"] != DeliveryStatusAcceptedByAPI {
			t.Fatalf("status flags = %#v", response)
		}
		if !strings.Contains(logs.String(), "sender_status=unconfirmed") || !strings.Contains(logs.String(), diagnostic) || strings.Contains(logs.String(), "MISMATCH-SECRET") {
			t.Fatalf("log = %q", logs.String())
		}
	})
}

func TestOutboundReceipt_SendFailureIsLogged(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.Error = errors.New("send rejected")
	logs := captureLogs(t)
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"subject": "Hello",
		"body":    "TOP-SECRET-BODY",
	}), fx.Deps)
	text := requireToolFailure(t, result, err, "send rejected")
	if !strings.Contains(logs.String(), "send failed") || !strings.Contains(logs.String(), "send rejected") {
		t.Fatalf("log = %q", logs.String())
	}
	if strings.Contains(logs.String(), "TOP-SECRET-BODY") || strings.Contains(text, "TOP-SECRET-BODY") {
		t.Fatalf("failure leaked the body\nlog=%s\nresult=%s", logs.String(), text)
	}
	if fx.MockService.WasMethodCalled("GetMessage") {
		t.Fatal("failed send still read metadata")
	}
}

func TestOutboundReceipt_SendDraftFailureIsLogged(t *testing.T) {
	mock := NewMockGmailService()
	seedMailbox(mock)
	storedFromDraft(mock, "draft1", "thread1", "support@example.com")
	mock.Drafts["draft1"].Message.Snippet = "DRAFT-BODY-SECRET"
	deps := &GmailHandlerDeps{
		EmailResolver: func(*mcp.CallToolRequest) (string, error) { return common.TestEmail, nil },
		ServiceFactory: &common.MockServiceFactory[GmailService]{
			MockService: sendDraftFailingService{mock},
		},
	}
	logs := captureLogs(t)
	result, err := TestableGmailSendDraft(t.Context(), makeRequest(map[string]any{"draft_id": "draft1"}), deps)
	text := requireToolFailure(t, result, err, "draft send rejected")
	if !strings.Contains(logs.String(), "send_draft failed") || !strings.Contains(logs.String(), "draft send rejected") {
		t.Fatalf("log = %q", logs.String())
	}
	if strings.Contains(text, "DRAFT-BODY-SECRET") || strings.Contains(logs.String(), "DRAFT-BODY-SECRET") {
		t.Fatal("failure leaked draft content")
	}
}

type sendDraftFailingService struct {
	*MockGmailService
}

func (s sendDraftFailingService) SendDraft(context.Context, *gmail.Draft) (*gmail.Message, error) {
	s.recordCall("SendDraft")
	return nil, errors.New("draft send rejected")
}

type replacedDraftMetadataService struct {
	*MockGmailService
}

func (s replacedDraftMetadataService) GetDraft(context.Context, string, string) (*gmail.Draft, error) {
	return &gmail.Draft{
		Id: "draft1",
		Message: &gmail.Message{
			Id: "later-message",
			Payload: &gmail.MessagePart{Headers: []*gmail.MessagePartHeader{
				{Name: "From", Value: "other@example.com"},
			}},
		},
	}, nil
}

func TestOutboundReceipt_DoesNotVerifyReplacedDraftRevision(t *testing.T) {
	logs := captureLogs(t)
	sender := OutboundSender{Address: "support@example.com"}
	meta := OutboundReceiptMeta{Account: common.TestEmail, Operation: OperationDraftUpdate, MessageID: "written-message"}
	receipt := ConfirmDraftSender(t.Context(), replacedDraftMetadataService{}, "draft1", sender, meta)
	if receipt.MessageID != meta.MessageID || receipt.DeliveryStatus != DeliveryStatusAcceptedByAPI ||
		receipt.ReadbackStatus != ReadbackStatusFailed || receipt.SenderStatus != SenderStatusUnconfirmed || receipt.EffectiveFrom != "" {
		t.Fatalf("readback of a different draft revision yielded %#v", receipt)
	}
	if !strings.Contains(logs.String(), "metadata readback failed") || !strings.Contains(logs.String(), "later-message") || !strings.Contains(logs.String(), meta.MessageID) {
		t.Fatalf("draft revision mismatch was not logged: %q", logs.String())
	}
}

func TestOutboundReceipt_DoesNotVerifyDraftWithoutWriteRevision(t *testing.T) {
	logs := captureLogs(t)
	result, failure := finishDraftResult(t.Context(), replacedDraftMetadataService{},
		&gmail.Draft{Id: "draft1"}, OutboundSender{Address: "other@example.com"},
		common.TestEmail, OperationDraftUpdate, "")
	if failure != nil {
		t.Fatalf("accepted draft write returned an error: %v", failure)
	}
	if result["delivery_status"] != DeliveryStatusAcceptedByAPI ||
		result["readback_status"] != ReadbackStatusSkipped || result["sender_status"] != SenderStatusUnconfirmed ||
		result["message_id"] != "" || result["effective_from"] != "" {
		t.Fatalf("accepted draft write without a revision ID yielded %#v", result)
	}
	if !strings.Contains(logs.String(), "missing written draft message id") || !strings.Contains(logs.String(), "draft1") {
		t.Fatalf("missing write revision was not logged: %q", logs.String())
	}
}
