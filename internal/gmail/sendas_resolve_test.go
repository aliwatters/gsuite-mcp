package gmail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
)

func TestOutboundFromSchema(t *testing.T) {
	s := server.NewMCPServer("gsuite-mcp", "test")
	RegisterTools(s)
	tools := listGmailTools(t, s)
	byName := map[string]mcp.Tool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"gmail_send", "gmail_reply", "gmail_draft", "gmail_update_draft"} {
		tool, ok := byName[name]
		if !ok {
			t.Fatalf("missing tool %s", name)
		}
		if _, ok := tool.InputSchema.Properties["from"]; !ok {
			t.Errorf("%s schema missing from", name)
		}
		if _, ok := tool.InputSchema.Properties["account"]; !ok {
			t.Errorf("%s schema missing account", name)
		}
		if _, ok := tool.InputSchema.Properties["reply_to"]; ok {
			t.Errorf("%s must not add a reply_to parameter", name)
		}
		blob := tool.Description + " " + propertyText(tool.InputSchema.Properties["from"]) + " " + propertyText(tool.InputSchema.Properties["account"])
		for _, want := range []string{"account", "From", "display name", "Reply-To", "accepted", "primary"} {
			if !strings.Contains(blob, want) && !strings.Contains(strings.ToLower(blob), strings.ToLower(want)) {
				t.Errorf("%s schema text missing %q\n%s", name, want, blob)
			}
		}
	}
	replyFrom := propertyText(byName["gmail_reply"].InputSchema.Properties["from"])
	for _, want := range []string{"omitted", "exactly one", "more than one", "refused"} {
		if !strings.Contains(strings.ToLower(replyFrom), want) {
			t.Errorf("gmail_reply from description missing %q\n%s", want, replyFrom)
		}
	}
	if strings.Contains(propertyText(byName["gmail_send"].InputSchema.Properties["from"]), "inbound recipients") {
		t.Error("gmail_send from description picked up reply auto-selection text")
	}
	updateBlob := strings.ToLower(byName["gmail_update_draft"].Description + " " + propertyText(byName["gmail_update_draft"].InputSchema.Properties["from"]))
	for _, want := range []string{"multipart", "preserved", "re-validated", "existing_draft"} {
		if !strings.Contains(updateBlob, want) {
			t.Errorf("gmail_update_draft schema text missing %q\n%s", want, updateBlob)
		}
	}
	if _, ok := byName["gmail_update_draft"].InputSchema.Properties["attachments"]; ok {
		t.Error("gmail_update_draft must not take attachments")
	}
	sendDraft, ok := byName["gmail_send_draft"]
	if !ok {
		t.Fatal("missing tool gmail_send_draft")
	}
	if _, ok := sendDraft.InputSchema.Properties["from"]; ok {
		t.Error("gmail_send_draft must not take from; it re-validates the stored From")
	}
	for _, want := range []string{"re-validated", "accepted", "effective_from", "from_source"} {
		if !strings.Contains(sendDraft.Description, want) {
			t.Errorf("gmail_send_draft description missing %q", want)
		}
	}
}

func TestGmailSend_ExplicitVerifiedAlias(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["support@example.com"].Signature = "SIG-MARKER"

	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"subject": "Hello",
		"body":    "Body",
		"from":    "Support@Example.com",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["requested_from"] != "Support@Example.com" {
		t.Errorf("requested_from = %v", response["requested_from"])
	}
	if response["effective_from"] != "support@example.com" {
		t.Errorf("effective_from = %v", response["effective_from"])
	}
	if response["sender_status"] != SenderStatusConfirmed || response["from_source"] != FromSourceExplicit {
		t.Errorf("status=%v source=%v", response["sender_status"], response["from_source"])
	}
	raw := decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
	name, address := decodedMailbox(t, rawHeaders(t, raw).Get("From"))
	if name != "Support" || address != "support@example.com" {
		t.Fatalf("From name=%q address=%q", name, address)
	}
	if rawHeaders(t, raw).Get("Reply-To") != "replies@example.com" {
		t.Fatalf("Reply-To = %q", rawHeaders(t, raw).Get("Reply-To"))
	}
	if strings.Contains(raw, "SIG-MARKER") {
		t.Fatal("signature was injected")
	}
	assertCallOrder(t, fx.MockService, "ListSendAs", "SendMessage")
	assertNoSendAsMutation(t, fx.MockService)
	if !metadataRead(fx.MockService, "GetMessage", "metadata") {
		t.Fatal("expected metadata GetMessage after send")
	}
}

func TestGmailSend_OmittedFromLeavesDefault(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["test@example.com"].IsDefault = false
	fx.MockService.SendAs["defaultalias@example.com"].IsDefault = true

	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"subject": "Hello",
		"body":    "Body",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["requested_from"] != "" || response["from_source"] != FromSourceDefault {
		t.Fatalf("response = %#v", response)
	}
	if response["effective_from"] != common.TestEmail || response["sender_status"] != SenderStatusConfirmed {
		t.Fatalf("stored sender = %#v", response)
	}
	if rawHeaders(t, decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)).Get("From") != "" {
		t.Fatal("omitted from wrote a From header")
	}
	if fx.MockService.WasMethodCalled("ListSendAs") {
		t.Fatal("omitted from on send must not call ListSendAs")
	}
	assertNoSendAsMutation(t, fx.MockService)
}

func TestGmailSend_ExplicitDefaultAlias(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "defaultalias@example.com",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceExplicit || response["effective_from"] != "defaultalias@example.com" {
		t.Fatalf("response = %#v", response)
	}
	if _, address := decodedMailbox(t, rawHeaders(t, decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)).Get("From")); address != "defaultalias@example.com" {
		t.Fatalf("From address = %s", address)
	}
}

func TestGmailSend_PrimaryAcceptedDespitePendingStatus(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["test@example.com"].VerificationStatus = "pending"
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "test@example.com",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["sender_status"] != SenderStatusConfirmed || response["effective_from"] != "test@example.com" {
		t.Fatalf("response = %#v", response)
	}
}

func TestGmailSend_Rejections(t *testing.T) {
	scopeErr := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Request had insufficient authentication scopes.",
		Errors: []googleapi.ErrorItem{{
			Reason:  "ACCESS_TOKEN_SCOPE_INSUFFICIENT",
			Message: "Request had insufficient authentication scopes.",
		}},
	}
	cases := []struct {
		name       string
		from       string
		setup      func(*MockGmailService)
		want       string
		unwant     string
		listCalled bool
	}{
		{
			name: "unknown same domain",
			from: "nope@example.com",
			want: "unknown",
		},
		{
			name:   "unknown other domain",
			from:   "support@newbrand.example",
			want:   "not a configured send-as address on this account (check send-as alias configuration and which account is selected)",
			unwant: "wrong account",
		},
		{
			name: "malformed",
			from: "not an email",
			want: "unknown",
			setup: func(m *MockGmailService) {
				// ListSendAs must not run for an unparseable address.
			},
		},
		{
			name: "pending",
			from: "pending@example.com",
			want: "pending verification",
		},
		{
			name: "pending status casing",
			from: "pending@example.com",
			setup: func(m *MockGmailService) {
				m.SendAs["pending@example.com"].VerificationStatus = "PENDING"
			},
			want: "pending verification",
		},
		{
			name: "empty verification",
			from: "billing@example.com",
			setup: func(m *MockGmailService) {
				m.SendAs["billing@example.com"].VerificationStatus = ""
			},
			want: "pending verification",
		},
		{
			name: "accepted casing",
			from: "support@example.com",
			setup: func(m *MockGmailService) {
				m.SendAs["support@example.com"].VerificationStatus = "Accepted"
			},
		},
		{
			name: "list failure",
			from: "support@example.com",
			setup: func(m *MockGmailService) {
				m.ListSendAsError = errors.New("send-as backend unavailable")
			},
			want: "send-as backend unavailable",
		},
		{
			name: "missing scope",
			from: "support@example.com",
			setup: func(m *MockGmailService) {
				m.ListSendAsError = scopeErr
			},
			want:   auth.ScopeGmailSettingsBasic,
			unwant: "Gmail API error:",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			if tc.setup != nil {
				tc.setup(fx.MockService)
			}
			result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
				"account": "test@example.com",
				"to":      "recipient@example.com",
				"body":    "Body",
				"from":    tc.from,
			}), fx.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.name == "accepted casing" {
				response := requireToolSuccess(t, result, err)
				if response["effective_from"] != "support@example.com" {
					t.Fatalf("response = %#v", response)
				}
				return
			}
			if result == nil || !result.IsError {
				t.Fatal("expected rejection")
			}
			text := getTextResult(result)
			if !strings.Contains(text, "test@example.com") || !strings.Contains(text, tc.from) || !strings.Contains(text, tc.want) {
				t.Fatalf("diagnostic = %s", text)
			}
			if tc.unwant != "" && strings.Contains(text, tc.unwant) {
				t.Fatalf("diagnostic contains %q: %s", tc.unwant, text)
			}
			if fx.MockService.WasMethodCalled("SendMessage") {
				t.Fatal("rejection wrote a message")
			}
			assertNoSendAsMutation(t, fx.MockService)
			if tc.name == "malformed" && fx.MockService.WasMethodCalled("ListSendAs") {
				t.Fatal("unparseable from called ListSendAs")
			}
		})
	}
}

func TestGmailSend_RejectsSuppliedInvalidFrom(t *testing.T) {
	cases := []struct {
		name string
		from any
		want string
	}{
		{name: "blank", from: "", want: "from is blank"},
		{name: "whitespace", from: "   ", want: "from is blank"},
		{name: "control only", from: "\r\n", want: "control characters"},
		{name: "trailing crlf", from: "alias@example.com\r\n", want: "control characters"},
		{name: "number", from: 123, want: "must be a string"},
		{name: "bool", from: true, want: "must be a string"},
		{name: "nil", from: nil, want: "must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			var logs bytes.Buffer
			log.SetOutput(&logs)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
				"account": "test@example.com",
				"to":      "recipient@example.com",
				"body":    "Body",
				"from":    tc.from,
			}), fx.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			text := getTextResult(result)
			if result == nil || !result.IsError || !strings.Contains(text, "test@example.com") || !strings.Contains(text, tc.want) {
				t.Fatalf("diagnostic = %s", text)
			}
			if strings.Contains(text, "from omitted") {
				t.Fatalf("supplied from was treated as omitted: %s", text)
			}
			if tc.name == "trailing crlf" && !strings.Contains(text, "alias@example.com") {
				t.Fatalf("diagnostic dropped the supplied address: %s", text)
			}
			if fx.MockService.WasMethodCalled("SendMessage") || fx.MockService.WasMethodCalled("ListSendAs") {
				t.Fatal("invalid from reached Gmail")
			}
			if !strings.Contains(logs.String(), "rejecting from argument") {
				t.Fatalf("log = %q", logs.String())
			}
		})
	}
}

func TestGmailSend_HeaderInjection(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com\r\nBcc: evil@example.com",
	}), fx.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text := getTextResult(result)
	if result == nil || !result.IsError || !strings.Contains(text, "test@example.com") || !strings.Contains(text, "support@example.com") {
		t.Fatalf("diagnostic = %s", text)
	}
	if fx.MockService.WasMethodCalled("SendMessage") || fx.MockService.WasMethodCalled("ListSendAs") {
		t.Fatal("header injection reached Gmail")
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["support@example.com"].DisplayName = "Bad\r\nBcc: evil@example.com"
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	text = getTextResult(result)
	if err != nil || result == nil || !result.IsError || !strings.Contains(text, "display name") || !strings.Contains(text, "test@example.com") {
		t.Fatalf("display-name diagnostic = %s err=%v", text, err)
	}
	if fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("display-name injection sent mail")
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["support@example.com"].ReplyToAddress = "ok@example.com\nBcc: evil@example.com"
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	text = getTextResult(result)
	if err != nil || result == nil || !result.IsError || !strings.Contains(text, "reply-to") {
		t.Fatalf("reply-to diagnostic = %s err=%v", text, err)
	}
	if fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("reply-to injection sent mail")
	}
}

func TestGmailSend_DisplayNameEncoding(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["support@example.com"].DisplayName = "Café Support"
	fx.MockService.SendAs["support@example.com"].ReplyToAddress = ""
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"subject": "Hello",
		"body":    "Body",
		"from":    "support@example.com",
	}), fx.Deps)
	requireToolSuccess(t, result, err)
	raw := decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
	headerBlock, _, _ := strings.Cut(raw, "\r\n\r\n")
	for _, r := range headerBlock {
		if r > 127 {
			t.Fatalf("raw headers contain non-ASCII: %q", headerBlock)
		}
	}
	if !strings.Contains(headerBlock, "=?utf-8?q?") || strings.Contains(headerBlock, "=?utf-8?b?") {
		t.Fatalf("display name was not Q-encoded:\n%s", headerBlock)
	}
	name, address := decodedMailbox(t, rawHeaders(t, raw).Get("From"))
	if name != "Café Support" || address != "support@example.com" {
		t.Fatalf("decoded From name=%q address=%q", name, address)
	}
	if rawHeaders(t, raw).Get("Reply-To") != "" {
		t.Fatal("empty ReplyToAddress wrote Reply-To")
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["billing@example.com"].DisplayName = `Support, "Inc"`
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "billing@example.com",
	}), fx.Deps)
	requireToolSuccess(t, result, err)
	raw = decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
	name, address = decodedMailbox(t, rawHeaders(t, raw).Get("From"))
	if name != `Support, "Inc"` || address != "billing@example.com" {
		t.Fatalf("quoted From name=%q address=%q header=%q", name, address, rawHeaders(t, raw).Get("From"))
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["support@example.com"].DisplayName = `Café, Inc. "West"`
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	requireToolSuccess(t, result, err)
	raw = decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
	headerBlock, _, _ = strings.Cut(raw, "\r\n\r\n")
	if !strings.Contains(headerBlock, "=?utf-8?q?") || strings.Contains(headerBlock, "=?utf-8?b?") || !strings.Contains(headerBlock, "=2C") || !strings.Contains(headerBlock, "=22") {
		t.Fatalf("phrase was not Q-encoded with encoded punctuation:\n%s", headerBlock)
	}
	parsed, err := mail.ParseAddress(rawHeaders(t, raw).Get("From"))
	if err != nil {
		t.Fatalf("ParseAddress: %v\nheader=%q", err, rawHeaders(t, raw).Get("From"))
	}
	if parsed.Name != `Café, Inc. "West"` || parsed.Address != "support@example.com" {
		t.Fatalf("parsed From = %#v", parsed)
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["support@example.com"].DisplayName = "Support\r\n"
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	text := getTextResult(result)
	if err != nil || result == nil || !result.IsError || !strings.Contains(text, "display name") {
		t.Fatalf("trailing CRLF display name diagnostic = %s err=%v", text, err)
	}
	if fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("trailing CRLF display name sent mail")
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.SendAs["support@example.com"].DisplayName = strings.Repeat("会議", 40)
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	requireToolSuccess(t, result, err)
	raw = decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
	name, address = decodedMailbox(t, rawHeaders(t, raw).Get("From"))
	if name != strings.Repeat("会議", 40) || address != "support@example.com" {
		t.Fatalf("folded From name len=%d address=%q", len(name), address)
	}
}

func TestGmailSend_WithAttachmentAndFrom(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("attachment contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":          "recipient@example.com",
		"subject":     "Files",
		"body":        "See attached",
		"from":        "support@example.com",
		"attachments": []any{path},
	}), fx.Deps)
	requireToolSuccess(t, result, err)
	raw := decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
	if rawHeaders(t, raw).Get("From") == "" || !strings.Contains(raw, "filename=notes.txt") {
		t.Fatalf("attachment send missing From or file:\n%s", raw)
	}
}

func TestGmailSend_UnconfirmedAndMismatch(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.GetMessageErrors = map[string]error{"msg-1": errors.New("metadata unavailable")}
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["sender_status"] != SenderStatusUnconfirmed || response["effective_from"] != "" || response["requested_from"] != "support@example.com" {
		t.Fatalf("response = %#v", response)
	}
	if response["readback_status"] != ReadbackStatusFailed || response["alias_rewritten"] != false || response["effective_reply_to"] != "" || response["sender_status"] == SenderStatusConfirmed {
		t.Fatalf("failed readback was treated as verified: %#v", response)
	}
	if strings.Contains(logs.String(), "readback_status=verified") || !strings.Contains(logs.String(), "metadata readback failed") {
		t.Fatalf("expected logged metadata readback failure, got %q", logs.String())
	}
	if !strings.Contains(logs.String(), "metadata unavailable") {
		t.Fatalf("expected logged metadata error, got %q", logs.String())
	}
	if !fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("send should succeed before confirmation fails")
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.StoredFromOverride = "other@example.com"
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	response = requireToolSuccess(t, result, err)
	if response["effective_from"] != "other@example.com" || response["sender_status"] != SenderStatusUnconfirmed || response["requested_from"] != "support@example.com" {
		t.Fatalf("mismatch response = %#v", response)
	}
	if response["alias_rewritten"] != true || response["readback_status"] != ReadbackStatusVerified || response["mismatch"] == "" {
		t.Fatalf("mismatch diagnostic = %#v", response)
	}
}

func TestGmailSend_UnknownWithoutStoredFrom(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.Profile.EmailAddress = ""
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["sender_status"] != SenderStatusUnknown || response["effective_from"] != "" || response["from_source"] != FromSourceDefault {
		t.Fatalf("response = %#v", response)
	}
}

func TestGmailReply_SingleAliasAndThreading(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	path := filepath.Join(t.TempDir(), "reply.txt")
	if err := os.WriteFile(path, []byte("reply-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	msg := newTestMessage("msg123", "thread123", "Original Subject", "sender@example.com", "Someone <support@example.com>", "Original", []string{"INBOX"})
	msg.Payload.Headers = append(msg.Payload.Headers,
		&gmail.MessagePartHeader{Name: "Cc", Value: "loop@example.com"},
		&gmail.MessagePartHeader{Name: "Delivered-To", Value: "support@example.com"},
		&gmail.MessagePartHeader{Name: "Message-ID", Value: "<msg123@example.com>"},
		&gmail.MessagePartHeader{Name: "References", Value: "<root@example.com>"},
	)
	fx.MockService.AddMessage(msg)

	result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{
		"message_id":  "msg123",
		"body":        "Reply with file",
		"reply_all":   true,
		"attachments": []any{path},
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceInboundRecipient || response["requested_from"] != "" || response["effective_from"] != "support@example.com" || response["sender_status"] != SenderStatusConfirmed {
		t.Fatalf("response = %#v", response)
	}
	sent := lastGmailMessageArg(t, fx, "SendMessage")
	if sent.ThreadId != "thread123" {
		t.Fatalf("thread = %s", sent.ThreadId)
	}
	raw := decodeRawEmail(t, sent.Raw)
	headers := rawHeaders(t, raw)
	if _, address := decodedMailbox(t, headers.Get("From")); address != "support@example.com" {
		t.Fatalf("From = %q", headers.Get("From"))
	}
	for _, want := range []string{"support@example.com", "loop@example.com"} {
		if !strings.Contains(headers.Get("Cc"), want) {
			t.Fatalf("Cc = %q", headers.Get("Cc"))
		}
	}
	if headers.Get("In-Reply-To") != "<msg123@example.com>" || !strings.Contains(headers.Get("References"), "<root@example.com>") || !strings.Contains(headers.Get("References"), "<msg123@example.com>") {
		t.Fatalf("threading headers = %#v", headers)
	}
	if !strings.Contains(raw, "filename=reply.txt") {
		t.Fatal("reply attachment missing")
	}
	assertNoSendAsMutation(t, fx.MockService)
}

func TestGmailReply_AliasSources(t *testing.T) {
	cases := []struct {
		name    string
		headers []*gmail.MessagePartHeader
		from    string
		want    string
		source  string
	}{
		{
			name:    "delivered-to only",
			headers: []*gmail.MessagePartHeader{{Name: "Delivered-To", Value: "billing@example.com"}, {Name: "To", Value: "external@elsewhere.test"}},
			want:    "billing@example.com",
			source:  FromSourceInboundRecipient,
		},
		{
			name:    "cc only",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "external@elsewhere.test"}, {Name: "Cc", Value: "Support <support@example.com>"}},
			want:    "support@example.com",
			source:  FromSourceInboundRecipient,
		},
		{
			name:    "same alias twice",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "support@example.com"}, {Name: "Delivered-To", Value: "support@example.com"}},
			want:    "support@example.com",
			source:  FromSourceInboundRecipient,
		},
		{
			name:    "primary only",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "test@example.com"}},
			source:  FromSourceDefault,
		},
		{
			name:    "default alias only",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "defaultalias@example.com"}},
			source:  FromSourceDefault,
		},
		{
			name:    "pending alias ignored",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "pending@example.com"}},
			source:  FromSourceDefault,
		},
		{
			name:    "folded address list",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "person@elsewhere.test,\r\n billing@example.com"}},
			want:    "billing@example.com",
			source:  FromSourceInboundRecipient,
		},
		{
			name:    "windows-1252 display name",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "=?windows-1252?q?Caf=E9?= <support@example.com>"}},
			want:    "support@example.com",
			source:  FromSourceInboundRecipient,
		},
		{
			name:    "explicit overrides ambiguity",
			headers: []*gmail.MessagePartHeader{{Name: "To", Value: "support@example.com, billing@example.com"}},
			from:    "billing@example.com",
			want:    "billing@example.com",
			source:  FromSourceExplicit,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "placeholder@example.com", "Body", nil)
			msg.Payload.Headers = append(msg.Payload.Headers, tc.headers...)
			fx.MockService.AddMessage(msg)
			args := map[string]any{"message_id": "msg123", "body": "Reply"}
			if tc.from != "" {
				args["from"] = tc.from
			}
			result, err := TestableGmailReply(t.Context(), makeRequest(args), fx.Deps)
			response := requireToolSuccess(t, result, err)
			if response["from_source"] != tc.source {
				t.Fatalf("source = %v", response["from_source"])
			}
			raw := decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
			got := rawHeaders(t, raw).Get("From")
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

func TestGmailReply_DefaultAliasAmbiguousWithAnother(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "support@example.com, defaultalias@example.com", "Body", nil)
	fx.MockService.AddMessage(msg)
	result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{
		"message_id": "msg123",
		"body":       "Reply",
	}), fx.Deps)
	if err != nil {
		t.Fatal(err)
	}
	text := getTextResult(result)
	if result == nil || !result.IsError || !strings.Contains(text, "pass from") {
		t.Fatalf("diagnostic = %s", text)
	}
	if !strings.Contains(text, "defaultalias@example.com, support@example.com") {
		t.Fatalf("aliases were not both counted: %s", text)
	}
	if fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("ambiguous default alias sent mail")
	}
}

func TestGmailReply_MalformedRecipientsFailWhenAliasesExist(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "not an address :::", "Body", nil)
	fx.MockService.AddMessage(msg)
	result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{
		"message_id": "msg123",
		"body":       "Reply",
	}), fx.Deps)
	text := getTextResult(result)
	if err != nil || result == nil || !result.IsError || !strings.Contains(text, "pass from") {
		t.Fatalf("parse diagnostic = %s err=%v", text, err)
	}
	if fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("unparsed recipients sent mail")
	}
	if !fx.MockService.WasMethodCalled("ListSendAs") {
		t.Fatal("recipient parsing ran before ListSendAs")
	}
	if !strings.Contains(logs.String(), "reply recipient headers") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestGmailSend_UndisclosedFromIsNotAMailbox(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.StoredFromOverride = "Undisclosed senders:;"
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	result, err := TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["sender_status"] != SenderStatusUnknown || response["effective_from"] != "" {
		t.Fatalf("omitted response = %#v", response)
	}
	id, _ := response["id"].(string)
	if id == "" ||
		strings.Contains(logs.String(), fx.MockService.StoredFromOverride) ||
		!strings.Contains(logs.String(), "stored From metadata for message "+id) ||
		!strings.Contains(logs.String(), "does not identify a mailbox") {
		t.Fatalf("log = %q", logs.String())
	}

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.StoredFromOverride = "Undisclosed senders:;"
	logs.Reset()
	result, err = TestableGmailSend(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	response = requireToolSuccess(t, result, err)
	if response["sender_status"] != SenderStatusUnconfirmed || response["effective_from"] != "" || response["requested_from"] != "support@example.com" {
		t.Fatalf("explicit response = %#v", response)
	}
}

func TestGmailReply_AmbiguousAliasesFailClosed(t *testing.T) {
	for range 20 {
		fx := NewGmailTestFixtures()
		seedMailbox(fx.MockService)
		fx.MockService.SendAs["zeta@example.com"] = &gmail.SendAs{SendAsEmail: "zeta@example.com", VerificationStatus: "accepted"}
		msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "support@example.com, zeta@example.com, billing@example.com", "Body", nil)
		fx.MockService.AddMessage(msg)
		result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{
			"message_id": "msg123",
			"body":       "Reply",
		}), fx.Deps)
		if err != nil {
			t.Fatal(err)
		}
		text := getTextResult(result)
		if result == nil || !result.IsError {
			t.Fatalf("expected refusal, got %s", text)
		}
		if !strings.Contains(text, "test@example.com") || !strings.Contains(text, "pass from") {
			t.Fatalf("diagnostic = %s", text)
		}
		if !strings.Contains(text, "billing@example.com, support@example.com, zeta@example.com") {
			t.Fatalf("aliases were not sorted: %s", text)
		}
		if strings.Contains(text, "defaultalias@example.com") || strings.Contains(text, "pending@example.com") {
			t.Fatalf("diagnostic listed a non-match: %s", text)
		}
		if fx.MockService.WasMethodCalled("SendMessage") {
			t.Fatal("ambiguous reply sent mail")
		}
	}
}

func TestGmailReply_ListSendAsFailClosed(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.AddMessage(newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "me@example.com", "Body", nil))
	fx.MockService.ListSendAsError = errors.New("send-as backend unavailable")
	result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{
		"message_id": "msg123",
		"body":       "Reply",
	}), fx.Deps)
	text := getTextResult(result)
	if err != nil || result == nil || !result.IsError || !strings.Contains(text, "(from omitted)") || !strings.Contains(text, "test@example.com") || !strings.Contains(text, "send-as backend unavailable") {
		t.Fatalf("diagnostic = %s err=%v", text, err)
	}
	if fx.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("reply sent despite ListSendAs failure")
	}

	fx = NewGmailTestFixtures()
	msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "not an address :::", "Body", nil)
	fx.MockService.AddMessage(msg)
	result, err = TestableGmailReply(t.Context(), makeRequest(map[string]any{
		"message_id": "msg123",
		"body":       "Reply",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceDefault {
		t.Fatalf("empty send-as list with a malformed To header = %#v", response)
	}
	if rawHeaders(t, decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)).Get("From") != "" {
		t.Fatal("empty send-as list wrote From")
	}
	if !fx.MockService.WasMethodCalled("ListSendAs") {
		t.Fatal("empty send-as reply did not list aliases before parsing headers")
	}
}

func TestGmailReply_EmptySendAsKeepsLegacy(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.AddMessage(newTestMessage("msg123", "thread123", "Subject", "sender@example.com", "me@example.com", "Body", nil))
	result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{
		"message_id": "msg123",
		"body":       "Reply",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceDefault {
		t.Fatalf("response = %#v", response)
	}
	if rawHeaders(t, decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)).Get("From") != "" {
		t.Fatal("empty send-as list wrote From")
	}
	if !fx.MockService.WasMethodCalled("ListSendAs") {
		t.Fatal("reply alias detection did not call ListSendAs")
	}
}

func TestGmailDraft_ExplicitAliasAndConfirmation(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	path := filepath.Join(t.TempDir(), "draft.txt")
	if err := os.WriteFile(path, []byte("draft-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := TestableGmailDraft(t.Context(), makeRequest(map[string]any{
		"to":          "recipient@example.com",
		"subject":     "Draft",
		"body":        "Body",
		"from":        "support@example.com",
		"thread_id":   "thread123",
		"attachments": []any{path},
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["effective_from"] != "support@example.com" || response["sender_status"] != SenderStatusConfirmed || response["from_source"] != FromSourceExplicit {
		t.Fatalf("response = %#v", response)
	}
	draft := lastGmailDraftArg(t, fx, "CreateDraft")
	if draft.Message == nil || draft.Message.ThreadId != "thread123" {
		t.Fatalf("draft = %#v", draft.Message)
	}
	raw := decodeRawEmail(t, draft.Message.Raw)
	if _, address := decodedMailbox(t, rawHeaders(t, raw).Get("From")); address != "support@example.com" {
		t.Fatalf("From = %q", rawHeaders(t, raw).Get("From"))
	}
	if !strings.Contains(raw, "filename=draft.txt") {
		t.Fatal("draft attachment missing")
	}
	if fx.MockService.WasMethodCalled("GetMessage") {
		t.Fatal("draft confirmation used GetMessage")
	}
	if !metadataRead(fx.MockService, "GetDraft", "metadata") {
		t.Fatal("expected metadata GetDraft")
	}
	if _, ok := fx.MockService.Drafts[response["id"].(string)]; !ok {
		t.Fatal("draft was not stored for GetDraft")
	}
	assertNoSendAsMutation(t, fx.MockService)

	fx = NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	fx.MockService.GetDraftErrors = map[string]error{"draft-1": errors.New("draft metadata unavailable")}
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	result, err = TestableGmailDraft(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
		"from": "support@example.com",
	}), fx.Deps)
	response = requireToolSuccess(t, result, err)
	if response["sender_status"] != SenderStatusUnconfirmed || response["effective_from"] != "" || response["requested_from"] != "support@example.com" {
		t.Fatalf("unconfirmed response = %#v", response)
	}
	if response["readback_status"] != ReadbackStatusFailed || response["operation"] != OperationDraftCreate || response["draft_id"] == "" {
		t.Fatalf("draft readback failure = %#v", response)
	}
	if strings.Contains(logs.String(), "readback_status=verified") || !strings.Contains(logs.String(), "metadata readback failed") || !strings.Contains(logs.String(), "draft metadata unavailable") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestGmailDraft_OmittedFrom(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	result, err := TestableGmailDraft(t.Context(), makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "Body",
	}), fx.Deps)
	response := requireToolSuccess(t, result, err)
	if response["from_source"] != FromSourceDefault || response["requested_from"] != "" {
		t.Fatalf("response = %#v", response)
	}
	if fx.MockService.WasMethodCalled("ListSendAs") {
		t.Fatal("omitted draft from called ListSendAs")
	}
	if rawHeaders(t, decodeRawEmail(t, lastGmailDraftArg(t, fx, "CreateDraft").Message.Raw)).Get("From") != "" {
		t.Fatal("omitted draft from wrote From")
	}
}

func seedMailbox(m *MockGmailService) {
	addSendAs(m, "test@example.com", "Test User", "accepted", true, true, "")
	addSendAs(m, "support@example.com", "Support", "accepted", false, false, "replies@example.com")
	addSendAs(m, "billing@example.com", "Billing", "accepted", false, false, "")
	addSendAs(m, "pending@example.com", "Pending", "pending", false, false, "")
	addSendAs(m, "defaultalias@example.com", "Default Alias", "accepted", false, true, "")
}

func addSendAs(m *MockGmailService, email, name, status string, primary, isDefault bool, replyTo string) {
	m.SendAs[email] = &gmail.SendAs{
		SendAsEmail:        email,
		DisplayName:        name,
		VerificationStatus: status,
		IsPrimary:          primary,
		IsDefault:          isDefault,
		ReplyToAddress:     replyTo,
	}
}

func requireToolSuccess(t *testing.T, result *mcp.CallToolResult, err error) map[string]any {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || result.IsError {
		t.Fatalf("expected success, got %s", getTextResult(result))
	}
	return extractResponse(t, result)
}

func rawHeaders(t *testing.T, raw string) mail.Header {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("read message: %v\n%s", err, raw)
	}
	return msg.Header
}

func decodedMailbox(t *testing.T, header string) (string, string) {
	t.Helper()
	parser := mail.AddressParser{WordDecoder: new(mime.WordDecoder)}
	addr, err := parser.Parse(header)
	if err != nil {
		t.Fatalf("parse %q: %v", header, err)
	}
	return addr.Name, addr.Address
}

func assertNoSendAsMutation(t *testing.T, m *MockGmailService) {
	t.Helper()
	for _, call := range m.MethodCalls {
		switch call.Method {
		case "UpdateSendAs", "CreateSendAs", "VerifySendAs", "DeleteSendAs":
			t.Fatalf("outbound path called %s", call.Method)
		}
	}
}

func assertCallOrder(t *testing.T, m *MockGmailService, first, second string) {
	t.Helper()
	firstAt, secondAt := -1, -1
	for i, call := range m.MethodCalls {
		if call.Method == first && firstAt < 0 {
			firstAt = i
		}
		if call.Method == second && secondAt < 0 {
			secondAt = i
		}
	}
	if firstAt < 0 || secondAt < 0 || firstAt > secondAt {
		t.Fatalf("expected %s before %s, calls=%v", first, second, m.MethodCalls)
	}
}

func metadataRead(m *MockGmailService, method, format string) bool {
	for _, call := range m.MethodCalls {
		if call.Method == method && len(call.Args) >= 2 && call.Args[1] == format {
			return true
		}
	}
	return false
}

func propertyText(value any) string {
	blob, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(blob)
}

func listGmailTools(t *testing.T, s *server.MCPServer) []mcp.Tool {
	t.Helper()
	initMsg := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)
	s.HandleMessage(context.Background(), initMsg)
	resp := s.HandleMessage(context.Background(), json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`))
	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Result struct {
			Tools []mcp.Tool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result.Result.Tools
}
