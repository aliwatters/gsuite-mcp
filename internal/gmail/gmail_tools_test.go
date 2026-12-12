package gmail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// Helper function to create a CallToolRequest from a map
func makeRequest(args map[string]any) *mcp.CallToolRequest {
	return common.CreateMCPRequest(args)
}

// Helper function to extract JSON response from result
func extractResponse(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("result has no content")
	}

	// mcp.Content is an interface, we need to type assert to TextContent
	textContent, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", result.Content[0])
	}

	var response map[string]any
	if err := json.Unmarshal([]byte(textContent.Text), &response); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}
	return response
}

// Test fixtures
func newTestMessage(id, threadID, subject, from, to, body string, labelIDs []string) *gmail.Message {
	return &gmail.Message{
		Id:           id,
		ThreadId:     threadID,
		LabelIds:     labelIDs,
		Snippet:      body[:min(len(body), 100)],
		InternalDate: 1704067200000, // 2024-01-01 00:00:00 UTC
		Payload: &gmail.MessagePart{
			Headers: []*gmail.MessagePartHeader{
				{Name: "Subject", Value: subject},
				{Name: "From", Value: from},
				{Name: "To", Value: to},
				{Name: "Date", Value: "Mon, 1 Jan 2024 00:00:00 +0000"},
			},
			MimeType: "text/plain",
			Body: &gmail.MessagePartBody{
				Data: encodeBase64(body),
			},
		},
	}
}

// newTestMessageWithNoisyHeaders returns a message carrying the full curated
// header set plus headers the default (summary) headers map must never
// surface: ARC-Seal, X-Gm-Message-State, an arbitrary X-* header, and two
// repeated Received headers (only payload_headers, gated behind
// headers="raw", preserves repeats) (#199).
func newTestMessageWithNoisyHeaders(id, threadID string) *gmail.Message {
	msg := newTestMessage(id, threadID, "Important Email", "boss@company.com", "me@example.com", "Please review the attached document.", []string{"INBOX", "IMPORTANT"})
	msg.Payload.Headers = append(msg.Payload.Headers,
		&gmail.MessagePartHeader{Name: "Reply-To", Value: "team@example.com"},
		&gmail.MessagePartHeader{Name: "Cc", Value: "loop@example.com"},
		&gmail.MessagePartHeader{Name: "Bcc", Value: "archive@example.com"},
		&gmail.MessagePartHeader{Name: "Sender", Value: "sender@example.com"},
		&gmail.MessagePartHeader{Name: "Delivered-To", Value: "alias@example.com"},
		&gmail.MessagePartHeader{Name: "X-Original-To", Value: "original@example.com"},
		&gmail.MessagePartHeader{Name: "Return-Path", Value: "<bounce@example.com>"},
		&gmail.MessagePartHeader{Name: "In-Reply-To", Value: "<parent@example.com>"},
		&gmail.MessagePartHeader{Name: "References", Value: "<root@example.com> <parent@example.com>"},
		&gmail.MessagePartHeader{Name: "List-Unsubscribe", Value: "<mailto:unsubscribe@example.com>"},
		&gmail.MessagePartHeader{Name: "List-Unsubscribe-Post", Value: "List-Unsubscribe=One-Click"},
		&gmail.MessagePartHeader{Name: "List-Id", Value: "Example List <list.example.com>"},
		&gmail.MessagePartHeader{Name: "Auto-Submitted", Value: "auto-generated"},
		&gmail.MessagePartHeader{Name: "Precedence", Value: "bulk"},
		&gmail.MessagePartHeader{Name: "Content-Type", Value: "multipart/alternative"},
		&gmail.MessagePartHeader{Name: "Authentication-Results", Value: "mx.example.com; dkim=pass"},
		&gmail.MessagePartHeader{Name: "Received-SPF", Value: "pass"},
		&gmail.MessagePartHeader{Name: "DKIM-Signature", Value: "v=1; b=long-signature-blob"},
		&gmail.MessagePartHeader{Name: "X-Provider-Metadata", Value: "noisy"},
		&gmail.MessagePartHeader{Name: "ARC-Seal", Value: "i=1; a=rsa-sha256; d=example.com; s=arc; b=arcsealvalue"},
		&gmail.MessagePartHeader{Name: "X-Gm-Message-State", Value: "AOAM531verbosegmailstateblob"},
		&gmail.MessagePartHeader{Name: "Received", Value: "from first.example.com"},
		&gmail.MessagePartHeader{Name: "Received", Value: "from second.example.com"},
	)
	return msg
}

func newTestThread(id string, messages []*gmail.Message) *gmail.Thread {
	return &gmail.Thread{
		Id:       id,
		Messages: messages,
	}
}

func newTestLabel(id, name, labelType string, messagesTotal, messagesUnread int64) *gmail.Label {
	return &gmail.Label{
		Id:                    id,
		Name:                  name,
		Type:                  labelType,
		MessagesTotal:         messagesTotal,
		MessagesUnread:        messagesUnread,
		LabelListVisibility:   "labelShow",
		MessageListVisibility: "show",
	}
}

// encodeBase64 encodes a string to URL-safe base64
func encodeBase64(s string) string {
	// URL-safe base64 encoding without padding
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var result []byte
	for i := 0; i < len(s); i += 3 {
		var n uint32
		remaining := len(s) - i
		if remaining >= 3 {
			n = uint32(s[i])<<16 | uint32(s[i+1])<<8 | uint32(s[i+2])
			result = append(result, alphabet[n>>18&63], alphabet[n>>12&63], alphabet[n>>6&63], alphabet[n&63])
		} else if remaining == 2 {
			n = uint32(s[i])<<16 | uint32(s[i+1])<<8
			result = append(result, alphabet[n>>18&63], alphabet[n>>12&63], alphabet[n>>6&63])
		} else {
			n = uint32(s[i]) << 16
			result = append(result, alphabet[n>>18&63], alphabet[n>>12&63])
		}
	}
	return string(result)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func decodeRawEmail(t *testing.T, raw string) string {
	t.Helper()
	decoded, err := base64.URLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("failed to decode raw email: %v", err)
	}
	return string(decoded)
}

func lastMethodCall(t *testing.T, fixtures *GmailTestFixtures, method string) *MethodCall {
	t.Helper()
	var found *MethodCall
	for i := range fixtures.MockService.MethodCalls {
		if fixtures.MockService.MethodCalls[i].Method == method {
			found = &fixtures.MockService.MethodCalls[i]
		}
	}
	if found == nil {
		t.Fatalf("expected %s call", method)
	}
	return found
}

func lastGmailMessageArg(t *testing.T, fixtures *GmailTestFixtures, method string) *gmail.Message {
	t.Helper()
	lastCall := lastMethodCall(t, fixtures, method)
	if len(lastCall.Args) == 0 {
		t.Fatalf("expected %s call to include a message", method)
	}
	message, ok := lastCall.Args[0].(*gmail.Message)
	if !ok {
		t.Fatalf("expected gmail.Message arg, got %T", lastCall.Args[0])
	}
	return message
}

func lastGmailDraftArg(t *testing.T, fixtures *GmailTestFixtures, method string) *gmail.Draft {
	t.Helper()
	lastCall := lastMethodCall(t, fixtures, method)
	if len(lastCall.Args) == 0 {
		t.Fatalf("expected %s call to include a draft", method)
	}
	draft, ok := lastCall.Args[0].(*gmail.Draft)
	if !ok {
		t.Fatalf("expected gmail.Draft arg, got %T", lastCall.Args[0])
	}
	return draft
}

// === gmail_search tests ===

func TestGmailSearch_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	// Add test messages
	msg1 := newTestMessage("msg1", "thread1", "Test Subject 1", "sender@example.com", "me@example.com", "Test body 1", []string{"INBOX", "UNREAD"})
	msg2 := newTestMessage("msg2", "thread2", "Test Subject 2", "other@example.com", "me@example.com", "Test body 2", []string{"INBOX"})
	fixtures.MockService.AddMessage(msg1)
	fixtures.MockService.AddMessage(msg2)

	request := makeRequest(map[string]any{
		"query": "is:unread",
	})

	result, err := TestableGmailSearch(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify mock was called correctly
	if !fixtures.MockService.WasMethodCalled("ListMessages") {
		t.Error("expected ListMessages to be called")
	}

	// Verify response structure
	response := extractResponse(t, result)
	messages, ok := response["messages"].([]any)
	if !ok {
		t.Fatal("expected messages array in response")
	}
	if len(messages) != 2 {
		t.Errorf("expected 2 messages, got %d", len(messages))
	}
}

func TestGmailSearch_EmptyQuery(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"query": "",
	})

	result, err := TestableGmailSearch(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Empty query should return error
	if !result.IsError {
		t.Error("expected error for empty query")
	}
}

func TestGmailSearch_WithPagination(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	// Add many messages
	for i := 0; i < 30; i++ {
		msg := newTestMessage(
			fmt.Sprintf("msg%d", i),
			fmt.Sprintf("thread%d", i),
			"Subject",
			"sender@example.com",
			"me@example.com",
			"Body",
			[]string{"INBOX"},
		)
		fixtures.MockService.AddMessage(msg)
	}

	request := makeRequest(map[string]any{
		"query":       "in:inbox",
		"max_results": float64(10),
	})

	result, err := TestableGmailSearch(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify max_results was passed
	lastCall := fixtures.MockService.GetLastCall()
	if lastCall == nil {
		t.Fatal("ListMessages was not called")
	}
	if lastCall.Method != "ListMessages" {
		t.Fatalf("expected ListMessages to be last call, got %v", lastCall.Method)
	}
	// Args[1] is maxResults (Args[0] is query, Args[1] is maxResults, Args[2] is pageToken)
	if len(lastCall.Args) > 1 {
		if lastCall.Args[1] != int64(10) {
			t.Errorf("expected maxResults=10, got %v", lastCall.Args[1])
		}
	}
}

// === gmail_get_message tests ===

func TestGmailGetMessage_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestMessage("msg123", "thread123", "Important Email", "boss@company.com", "me@example.com", "Please review the attached document.", []string{"INBOX", "IMPORTANT"})
	fixtures.MockService.AddMessage(msg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
	})

	result, err := TestableGmailGetMessage(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify response contains message data
	response := extractResponse(t, result)
	if response["id"] != "msg123" {
		t.Errorf("expected id=msg123, got %v", response["id"])
	}
	// Subject is in headers map
	headers, ok := response["headers"].(map[string]any)
	if !ok {
		t.Fatal("expected headers map in response")
	}
	if headers["subject"] != "Important Email" {
		t.Errorf("expected subject='Important Email', got %v", headers["subject"])
	}
}

func TestGmailGetMessage_HeadersRawIncludesPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestMessageWithNoisyHeaders("msg123", "thread123")
	fixtures.MockService.AddMessage(msg)

	// The same fixture omits payload_headers by default and includes them only
	// when headers="raw".
	defaultResult, err := TestableGmailGetMessage(t.Context(), makeRequest(map[string]any{
		"message_id": "msg123",
	}), fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected default-mode error: %v", err)
	}
	if defaultResult.IsError {
		t.Fatalf("expected default-mode success, got error: %v", defaultResult.Content)
	}
	if _, ok := extractResponse(t, defaultResult)["payload_headers"]; ok {
		t.Error("expected payload_headers to be absent by default (#199)")
	}

	// headers="raw" opts into payload_headers explicitly; the curated
	// headers map below is present in every mode (#199).
	request := makeRequest(map[string]any{
		"message_id": "msg123",
		"format":     "full",
		"headers":    "raw",
	})

	result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	headers, ok := response["headers"].(map[string]any)
	if !ok {
		t.Fatal("expected headers map in response")
	}
	if headers["reply-to"] != "team@example.com" {
		t.Errorf("expected reply-to header, got %v", headers["reply-to"])
	}
	if headers["authentication-results"] != "mx.example.com; dkim=pass" {
		t.Errorf("expected authentication-results header, got %v", headers["authentication-results"])
	}
	expectedHeaders := map[string]string{
		"cc":                    "loop@example.com",
		"bcc":                   "archive@example.com",
		"sender":                "sender@example.com",
		"delivered-to":          "alias@example.com",
		"x-original-to":         "original@example.com",
		"return-path":           "<bounce@example.com>",
		"in-reply-to":           "<parent@example.com>",
		"references":            "<root@example.com> <parent@example.com>",
		"list-unsubscribe":      "<mailto:unsubscribe@example.com>",
		"list-unsubscribe-post": "List-Unsubscribe=One-Click",
		"list-id":               "Example List <list.example.com>",
		"auto-submitted":        "auto-generated",
		"precedence":            "bulk",
		"content-type":          "multipart/alternative",
		"received-spf":          "pass",
		"dkim-signature":        "present",
	}
	for name, want := range expectedHeaders {
		if headers[name] != want {
			t.Errorf("expected %s=%q, got %v", name, want, headers[name])
		}
	}
	if _, ok := headers["received"]; ok {
		t.Error("did not expect verbose Received trace in default headers map")
	}
	if headers["dkim-signature"] == "v=1; b=long-signature-blob" {
		t.Error("did not expect full DKIM-Signature value in default headers map")
	}
	if _, ok := headers["x-provider-metadata"]; ok {
		t.Error("did not expect arbitrary X-* header in default headers map")
	}

	payloadHeaders, ok := response["payload_headers"].([]any)
	if !ok {
		t.Fatal("expected payload_headers array in response")
	}

	var receivedValues []string
	for _, rawHeader := range payloadHeaders {
		header, ok := rawHeader.(map[string]any)
		if !ok {
			t.Fatalf("expected payload header object, got %T", rawHeader)
		}
		if header["name"] == "Received" {
			value, ok := header["value"].(string)
			if !ok {
				t.Fatalf("expected string Received value, got %T", header["value"])
			}
			receivedValues = append(receivedValues, value)
		}
	}

	if len(receivedValues) != 2 {
		t.Fatalf("expected 2 Received headers, got %d", len(receivedValues))
	}
	if receivedValues[0] != "from first.example.com" || receivedValues[1] != "from second.example.com" {
		t.Errorf("expected Received headers to preserve order, got %v", receivedValues)
	}
}

// TestGmailGetMessage_DefaultOmitsPayloadHeaders locks in the #199 default:
// no "headers" argument means payload_headers is absent while the curated
// headers map is still fully populated.
func TestGmailGetMessage_DefaultOmitsPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestMessageWithNoisyHeaders("msg123", "thread123")
	fixtures.MockService.AddMessage(msg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
	})

	result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	if _, ok := response["payload_headers"]; ok {
		t.Error("expected payload_headers to be absent by default (#199)")
	}
	headers, ok := response["headers"].(map[string]any)
	if !ok {
		t.Fatal("expected headers map in response")
	}
	if headers["subject"] != "Important Email" {
		t.Errorf("expected subject header in curated map, got %v", headers["subject"])
	}
	if headers["reply-to"] != "team@example.com" {
		t.Errorf("expected reply-to header in curated map, got %v", headers["reply-to"])
	}
	if headers["dkim-signature"] != "present" {
		t.Errorf("expected dkim-signature=present in curated map, got %v", headers["dkim-signature"])
	}
}

// TestGmailGetMessage_HeadersSummaryExplicitMatchesDefault verifies
// headers="summary" behaves identically to omitting the argument.
func TestGmailGetMessage_HeadersSummaryExplicitMatchesDefault(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestMessageWithNoisyHeaders("msg123", "thread123")
	fixtures.MockService.AddMessage(msg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
		"headers":    "summary",
	})

	result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	if _, ok := response["payload_headers"]; ok {
		t.Error("expected payload_headers to be absent for headers=summary")
	}
	headers, ok := response["headers"].(map[string]any)
	if !ok {
		t.Fatal("expected headers map in response")
	}
	if headers["subject"] != "Important Email" {
		t.Errorf("expected subject header in curated map, got %v", headers["subject"])
	}
}

// TestGmailGetMessage_SummaryOmitsNoisyHeadersEntirely asserts that noisy
// headers (ARC-Seal, X-Gm-Message-State, an arbitrary X-* header, repeated
// Received) do not leak anywhere in the summary response, not just outside
// the curated map (#199).
func TestGmailGetMessage_SummaryOmitsNoisyHeadersEntirely(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestMessageWithNoisyHeaders("msg123", "thread123")
	fixtures.MockService.AddMessage(msg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
	})

	result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("failed to marshal response: %v", err)
	}
	body := string(raw)

	for _, noisy := range []string{"ARC-Seal", "arcsealvalue", "X-Gm-Message-State", "AOAM531verbosegmailstateblob", "X-Provider-Metadata", "from first.example.com", "from second.example.com"} {
		if strings.Contains(body, noisy) {
			t.Errorf("expected summary response to omit %q entirely, got: %s", noisy, body)
		}
	}
}

// TestGmailGetMessage_HeadersInvalidValueReturnsError verifies an
// unrecognized "headers" value is a hard error rather than a silent
// fallback, per the repo's No Silent Failures standard.
// TestGmailGetMessage_HeadersNonStringReturnsError covers the malformed-type
// case. The server is constructed without input-schema validation, so a client
// can send a non-string "headers" value. Routing that through
// common.ParseStringArg would collapse it to "" and silently serve summary to
// a caller who may have asked for raw — the exact silent failure the hard
// error on an unrecognized value exists to prevent.
func TestGmailGetMessage_HeadersNonStringReturnsError(t *testing.T) {
	for _, tc := range []struct {
		name string
		val  any
	}{
		{"number", 123},
		{"bool", true},
		{"array", []any{"raw"}},
		{"object", map[string]any{"mode": "raw"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtures := NewGmailTestFixtures()
			fixtures.MockService.AddMessage(newTestMessageWithNoisyHeaders("msg123", "thread123"))

			request := makeRequest(map[string]any{
				"message_id": "msg123",
				"headers":    tc.val,
			})

			result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !result.IsError {
				t.Fatalf("expected error for non-string headers value %#v", tc.val)
			}
			if fixtures.MockService.WasMethodCalled("GetMessage") {
				t.Error("expected rejection before the Gmail API call")
			}
			errText := common.ResultText(result)
			if !strings.Contains(errText, "expected a string") {
				t.Errorf("expected error to say a string was expected, got: %s", errText)
			}
		})
	}
}

// TestGmailGetMessage_HeadersNilTreatedAsDefault documents that an explicit
// JSON null is treated as absent (summary), not as a malformed value.
func TestGmailGetMessage_HeadersNilTreatedAsDefault(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	fixtures.MockService.AddMessage(newTestMessageWithNoisyHeaders("msg123", "thread123"))

	request := makeRequest(map[string]any{
		"message_id": "msg123",
		"headers":    nil,
	})

	result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success for nil headers, got error: %v", result.Content)
	}
	response := extractResponse(t, result)
	if _, present := response["payload_headers"]; present {
		t.Error("nil headers should behave as summary and omit payload_headers")
	}
}

// TestFormatMessageWithOptions_EmptyAndNilHeaders locks in the empty-list rule
// the gating change had to preserve: payload_headers is omitted rather than
// emitted as an empty array, even in raw mode, and nil header entries are
// skipped without panicking.
func TestFormatMessageWithOptions_EmptyAndNilHeaders(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []*gmail.MessagePartHeader
	}{
		{"no headers", nil},
		{"empty slice", []*gmail.MessagePartHeader{}},
		{"all nil entries", []*gmail.MessagePartHeader{nil, nil}},
	} {
		for _, mode := range []HeaderMode{HeaderModeSummary, HeaderModeRaw} {
			t.Run(fmt.Sprintf("%s/%s", tc.name, mode), func(t *testing.T) {
				msg := &gmail.Message{
					Id:       "msg123",
					ThreadId: "thread123",
					Payload:  &gmail.MessagePart{Headers: tc.headers},
				}

				result := FormatMessageWithOptions(msg, FormatMessageOptions{HeaderMode: mode})

				if _, present := result["payload_headers"]; present {
					t.Errorf("payload_headers should be omitted when there are no headers (mode %s)", mode)
				}
				headers, ok := result["headers"].(map[string]string)
				if !ok {
					t.Fatalf("expected a curated headers map, got %T", result["headers"])
				}
				if len(headers) != 0 {
					t.Errorf("expected an empty curated map, got %v", headers)
				}
			})
		}
	}
}

// TestFormatMessageWithOptions_NilPayloadOmitsHeaders documents that the
// curated map is present only when Gmail returns a payload — format=minimal
// returns none, which is why the docs say "whenever Gmail returns a payload"
// rather than "always".
func TestFormatMessageWithOptions_NilPayloadOmitsHeaders(t *testing.T) {
	msg := &gmail.Message{Id: "msg123", ThreadId: "thread123"}

	result := FormatMessageWithOptions(msg, FormatMessageOptions{HeaderMode: HeaderModeRaw})

	if _, present := result["headers"]; present {
		t.Error("expected no curated headers map when the payload is nil")
	}
	if _, present := result["payload_headers"]; present {
		t.Error("expected no payload_headers when the payload is nil")
	}
}

func TestGmailGetMessage_HeadersInvalidValueReturnsError(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestMessage("msg123", "thread123", "Subject", "a@example.com", "me@example.com", "Body", []string{"INBOX"})
	fixtures.MockService.AddMessage(msg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
		"headers":    "rawish",
	})

	result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected error for invalid headers value")
	}
	errText := common.ResultText(result)
	if !strings.Contains(errText, "rawish") {
		t.Errorf("expected error to name the rejected value %q, got: %s", "rawish", errText)
	}
}

func TestGmailGetMessage_RawFormatIncludesRawPayload(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestMessage("msg123", "thread123", "Important Email", "boss@company.com", "me@example.com", "Please review the attached document.", []string{"INBOX", "IMPORTANT"})
	msg.Raw = "UmVjZWl2ZWQ6IGZyb20gZXhhbXBsZS5jb20K"
	fixtures.MockService.AddMessage(msg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
		"format":     "raw",
	})

	result, err := TestableGmailGetMessage(t.Context(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	lastCall := fixtures.MockService.GetLastCall()
	if lastCall == nil || lastCall.Method != "GetMessage" {
		t.Fatalf("expected GetMessage call, got %#v", lastCall)
	}
	if gotFormat := lastCall.Args[1]; gotFormat != "raw" {
		t.Fatalf("expected format raw, got %v", gotFormat)
	}

	response := extractResponse(t, result)
	if response["raw"] != msg.Raw {
		t.Errorf("expected raw payload %q, got %v", msg.Raw, response["raw"])
	}
}

func TestGmailGetMessage_NotFound(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"message_id": "nonexistent",
	})

	result, err := TestableGmailGetMessage(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error for nonexistent message")
	}
}

func TestGmailGetMessage_MissingID(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{})

	result, err := TestableGmailGetMessage(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error for missing message_id")
	}
}

// === gmail_get_messages tests ===

func TestGmailGetMessages_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessage("msg1", "thread1", "Subject 1", "a@example.com", "me@example.com", "Body 1", []string{"INBOX"})
	msg2 := newTestMessage("msg2", "thread2", "Subject 2", "b@example.com", "me@example.com", "Body 2", []string{"INBOX"})
	msg3 := newTestMessage("msg3", "thread3", "Subject 3", "c@example.com", "me@example.com", "Body 3", []string{"INBOX"})
	fixtures.MockService.AddMessage(msg1)
	fixtures.MockService.AddMessage(msg2)
	fixtures.MockService.AddMessage(msg3)

	request := makeRequest(map[string]any{
		"message_ids": []any{"msg1", "msg2", "msg3"},
	})

	result, err := TestableGmailGetMessages(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify response
	response := extractResponse(t, result)
	messages, ok := response["messages"].([]any)
	if !ok {
		t.Fatal("expected messages array in response")
	}
	if len(messages) != 3 {
		t.Errorf("expected 3 messages, got %d", len(messages))
	}
}

func TestGmailGetMessages_PartialSuccess(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessage("msg1", "thread1", "Subject 1", "a@example.com", "me@example.com", "Body 1", []string{"INBOX"})
	fixtures.MockService.AddMessage(msg1)

	request := makeRequest(map[string]any{
		"message_ids": []any{"msg1", "nonexistent"},
	})

	result, err := TestableGmailGetMessages(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should succeed with partial results
	if result.IsError {
		t.Fatalf("expected success with partial results, got error: %v", result.Content)
	}
}

func TestGmailGetMessages_TooMany(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	// Create array of 30 message IDs (exceeds max of 25)
	ids := make([]any, 30)
	for i := range ids {
		ids[i] = fmt.Sprintf("msg%d", i)
	}

	request := makeRequest(map[string]any{
		"message_ids": ids,
	})

	result, err := TestableGmailGetMessages(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error for too many message IDs")
	}
}

// TestGmailGetMessages_DefaultOmitsPayloadHeaders verifies the #199 default
// applies to the batch surface too: no "headers" argument means no message
// in the batch carries payload_headers, while each still gets the curated
// headers map.
func TestGmailGetMessages_DefaultOmitsPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessageWithNoisyHeaders("msg1", "thread1")
	msg2 := newTestMessageWithNoisyHeaders("msg2", "thread2")
	fixtures.MockService.AddMessage(msg1)
	fixtures.MockService.AddMessage(msg2)

	request := makeRequest(map[string]any{
		"message_ids": []any{"msg1", "msg2"},
	})

	result, err := TestableGmailGetMessages(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	messages, ok := response["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("expected 2 messages in response, got %v", response["messages"])
	}
	for _, rawMsg := range messages {
		message, ok := rawMsg.(map[string]any)
		if !ok {
			t.Fatalf("expected message object, got %T", rawMsg)
		}
		if _, ok := message["payload_headers"]; ok {
			t.Error("expected payload_headers to be absent by default (#199)")
		}
		headers, ok := message["headers"].(map[string]any)
		if !ok {
			t.Fatal("expected headers map in each message")
		}
		if headers["subject"] != "Important Email" {
			t.Errorf("expected subject header in curated map, got %v", headers["subject"])
		}
	}
}

// TestGmailGetMessages_HeadersRawIncludesPayloadHeaders verifies the batch
// surface opts into payload_headers per message when headers="raw",
// preserving repeated headers in order.
func TestGmailGetMessages_HeadersRawIncludesPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessageWithNoisyHeaders("msg1", "thread1")
	fixtures.MockService.AddMessage(msg1)

	// The same fixture omits payload_headers by default and includes them only
	// when headers="raw".
	defaultResult, err := TestableGmailGetMessages(context.Background(), makeRequest(map[string]any{
		"message_ids": []any{"msg1"},
	}), fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected default-mode error: %v", err)
	}
	if defaultResult.IsError {
		t.Fatalf("expected default-mode success, got error: %v", defaultResult.Content)
	}
	defaultResponse := extractResponse(t, defaultResult)
	defaultMessages, ok := defaultResponse["messages"].([]any)
	if !ok || len(defaultMessages) != 1 {
		t.Fatalf("expected 1 message in default response, got %v", defaultResponse["messages"])
	}
	defaultMessage, ok := defaultMessages[0].(map[string]any)
	if !ok {
		t.Fatalf("expected default message object, got %T", defaultMessages[0])
	}
	if _, ok := defaultMessage["payload_headers"]; ok {
		t.Error("expected payload_headers to be absent by default (#199)")
	}

	request := makeRequest(map[string]any{
		"message_ids": []any{"msg1"},
		"headers":     "raw",
	})

	result, err := TestableGmailGetMessages(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	messages, ok := response["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("expected 1 message in response, got %v", response["messages"])
	}
	message, ok := messages[0].(map[string]any)
	if !ok {
		t.Fatalf("expected message object, got %T", messages[0])
	}
	payloadHeaders, ok := message["payload_headers"].([]any)
	if !ok {
		t.Fatal("expected payload_headers array with headers=raw")
	}

	var receivedValues []string
	for _, rawHeader := range payloadHeaders {
		header, ok := rawHeader.(map[string]any)
		if !ok {
			t.Fatalf("expected payload header object, got %T", rawHeader)
		}
		if header["name"] == "Received" {
			receivedValues = append(receivedValues, fmt.Sprintf("%v", header["value"]))
		}
	}
	if len(receivedValues) != 2 || receivedValues[0] != "from first.example.com" || receivedValues[1] != "from second.example.com" {
		t.Errorf("expected 2 ordered Received headers, got %v", receivedValues)
	}
}

// TestGmailGetMessages_HeadersInvalidValueReturnsError mirrors the single-get
// hard-error behavior for the batch surface.
func TestGmailGetMessages_HeadersInvalidValueReturnsError(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessage("msg1", "thread1", "Subject", "a@example.com", "me@example.com", "Body", []string{"INBOX"})
	fixtures.MockService.AddMessage(msg1)

	request := makeRequest(map[string]any{
		"message_ids": []any{"msg1"},
		"headers":     "rawish",
	})

	result, err := TestableGmailGetMessages(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected error for invalid headers value")
	}
	errText := common.ResultText(result)
	if !strings.Contains(errText, "rawish") {
		t.Errorf("expected error to name the rejected value %q, got: %s", "rawish", errText)
	}
}

// newTestMessageWithHeavyMetadata returns a realistic metadata-format message
// (~1.5+ KB of curated header values) using RFC 2606 domains for testing
// compact triage header mode (#299).
func newTestMessageWithHeavyMetadata(id, threadID, authResults, receivedSPF string) *gmail.Message {
	longBounce := "<bounces+20240101-abcdef1234567890-recipient=example.com@bounce.updates.example.org>"
	longUnsub := "<mailto:unsubscribe-1234567890abcdef@updates.example.org?subject=unsubscribe>, <https://updates.example.org/unsubscribe/v2?token=" + strings.Repeat("a1b2c3d4", 20) + ">"
	longRefs := "<msg-0001@updates.example.org> <msg-0002@updates.example.org> <msg-0003@updates.example.org> <msg-0004@updates.example.org>"
	longARC := "i=1; mx.example.com; dkim=pass header.i=@updates.example.org header.s=sel2024 header.b=AbCdEfGh; spf=pass (mx.example.com: domain of bounce@updates.example.org designates 192.0.2.42 as permitted sender) smtp.mailfrom=bounce@updates.example.org; dmarc=pass (p=REJECT sp=REJECT dis=NONE) header.from=updates.example.org"

	headers := []*gmail.MessagePartHeader{
		{Name: "Date", Value: "Mon, 1 Jan 2024 12:34:56 +0000"},
		{Name: "From", Value: "Example Updates <news@updates.example.org>"},
		{Name: "To", Value: "recipient@example.com"},
		{Name: "Subject", Value: "Monthly Release Summary"},
		{Name: "Reply-To", Value: "support@updates.example.org"},
		{Name: "List-Id", Value: "Updates Digest <digest.updates.example.org>"},
		{Name: "Cc", Value: "archive@example.com"},
		{Name: "Sender", Value: "mailer@updates.example.org"},
		{Name: "Message-ID", Value: "<20240101123456.98765@updates.example.org>"},
		{Name: "Return-Path", Value: longBounce},
		{Name: "Delivered-To", Value: "recipient+updates@example.com"},
		{Name: "X-Original-To", Value: "recipient@example.com"},
		{Name: "In-Reply-To", Value: "<msg-0004@updates.example.org>"},
		{Name: "References", Value: longRefs},
		{Name: "List-Unsubscribe", Value: longUnsub},
		{Name: "List-Unsubscribe-Post", Value: "List-Unsubscribe=One-Click"},
		{Name: "Auto-Submitted", Value: "auto-generated"},
		{Name: "Precedence", Value: "bulk"},
		{Name: "Content-Type", Value: "multipart/alternative; boundary=\"0000000000001234567890abcdef\""},
		{Name: "DKIM-Signature", Value: "v=1; a=rsa-sha256; d=updates.example.org; s=sel2024; b=" + strings.Repeat("x", 256)},
		{Name: "ARC-Authentication-Results", Value: longARC},
		{Name: "ARC-Seal", Value: "i=1; a=rsa-sha256; d=example.com; s=arc2024; b=" + strings.Repeat("y", 256)},
		{Name: "Received", Value: "from mail1.updates.example.org (192.0.2.42) by mx.example.com with ESMTPS; Mon, 1 Jan 2024 12:34:56 +0000"},
	}
	if authResults != "" {
		headers = append(headers, &gmail.MessagePartHeader{Name: "Authentication-Results", Value: authResults})
	}
	if receivedSPF != "" {
		headers = append(headers, &gmail.MessagePartHeader{Name: "Received-SPF", Value: receivedSPF})
	}

	return &gmail.Message{
		Id:           id,
		ThreadId:     threadID,
		LabelIds:     []string{"INBOX"},
		Snippet:      "Monthly release highlights and upcoming schedule.",
		InternalDate: 1704112496000,
		Payload: &gmail.MessagePart{
			Headers: headers,
		},
	}
}

func TestGmailGetMessages_DefaultMetadataUnchanged(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	authResults := "mx.example.com; " +
		"dkim=pass header.i=@updates.example.org header.s=sel2024 header.b=AbCdEfGh; " +
		"spf=pass (mx.example.com: domain of bounce@updates.example.org designates 192.0.2.42 as permitted sender) smtp.mailfrom=bounce@updates.example.org; " +
		"dmarc=pass (p=REJECT sp=REJECT dis=NONE) header.from=updates.example.org"
	receivedSPF := "pass (mx.example.com: domain of bounce@updates.example.org designates 192.0.2.42 as permitted sender) client-ip=192.0.2.42;"

	msg := newTestMessageWithHeavyMetadata("msg-default", "thread-1", authResults, receivedSPF)
	fixtures.MockService.AddMessage(msg)

	result, err := TestableGmailGetMessages(t.Context(), makeRequest(map[string]any{
		"message_ids": []any{"msg-default"},
		"format":      "metadata",
	}), fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	messages := response["messages"].([]any)
	message := messages[0].(map[string]any)

	if _, hasAuth := message["auth"]; hasAuth {
		t.Error("expected default metadata mode not to add auth object")
	}
	headers := message["headers"].(map[string]any)
	for _, curatedKey := range []string{"authentication-results", "received-spf", "return-path", "list-unsubscribe", "dkim-signature"} {
		if _, ok := headers[curatedKey]; !ok {
			t.Errorf("expected default metadata mode to keep curated header %q", curatedKey)
		}
	}
}

func TestGmailGetMessages_HeadersTriageCompactAndSizeBudget(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	longAuthResults := "mx.example.com; " +
		"dkim=pass header.i=@updates.example.org header.s=sel2024 header.b=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789; " +
		"spf=pass (mx.example.com: domain of bounce+20240101@updates.example.org designates 192.0.2.42 as permitted sender; " +
		"details=" + strings.Repeat("s", 300) + ") smtp.mailfrom=bounce+20240101@updates.example.org; " +
		"dmarc=pass (p=REJECT sp=REJECT dis=NONE) header.from=updates.example.org"
	longReceivedSPF := "pass (mx.example.com: domain of bounce+20240101@updates.example.org designates 192.0.2.42 as permitted sender; " +
		strings.Repeat("v", 200) + ") client-ip=192.0.2.42;"

	msg := newTestMessageWithHeavyMetadata("msg-triage", "thread-triage", longAuthResults, longReceivedSPF)
	fixtures.MockService.AddMessage(msg)

	// Measure default metadata message size for comparison.
	defaultRes, err := TestableGmailGetMessages(t.Context(), makeRequest(map[string]any{
		"message_ids": []any{"msg-triage"},
		"format":      "metadata",
	}), fixtures.Deps)
	if err != nil || defaultRes.IsError {
		t.Fatalf("default call failed: err=%v res=%v", err, defaultRes)
	}
	defaultText := common.ResultText(defaultRes)

	// Measure triage metadata response.
	triageRes, err := TestableGmailGetMessages(t.Context(), makeRequest(map[string]any{
		"message_ids": []any{"msg-triage"},
		"format":      "metadata",
		"headers":     "triage",
	}), fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if triageRes.IsError {
		t.Fatalf("expected success, got error: %v", triageRes.Content)
	}

	response := extractResponse(t, triageRes)
	messages, ok := response["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("expected 1 message, got %v", response["messages"])
	}
	message := messages[0].(map[string]any)

	if _, hasPayloadHeaders := message["payload_headers"]; hasPayloadHeaders {
		t.Error("expected payload_headers to be absent in triage mode")
	}

	headers := message["headers"].(map[string]any)
	wantHeaders := map[string]string{
		"from":     "Example Updates <news@updates.example.org>",
		"to":       "recipient@example.com",
		"subject":  "Monthly Release Summary",
		"date":     "Mon, 1 Jan 2024 12:34:56 +0000",
		"reply-to": "support@updates.example.org",
		"list-id":  "Updates Digest <digest.updates.example.org>",
	}
	if len(headers) != len(wantHeaders) {
		t.Fatalf("expected %d triage headers, got %d: %v", len(wantHeaders), len(headers), headers)
	}
	for k, want := range wantHeaders {
		if headers[k] != want {
			t.Errorf("headers[%q] = %v, want %q", k, headers[k], want)
		}
	}
	for _, omitted := range []string{"authentication-results", "received-spf", "return-path", "list-unsubscribe", "list-unsubscribe-post", "dkim-signature", "cc", "sender", "references"} {
		if _, present := headers[omitted]; present {
			t.Errorf("expected heavy/non-triage header %q to be omitted", omitted)
		}
	}

	auth, ok := message["auth"].(map[string]any)
	if !ok {
		t.Fatalf("expected parsed auth object, got %T", message["auth"])
	}
	if auth["spf"] != "pass" || auth["dkim"] != "pass" || auth["dmarc"] != "pass" || auth["dkim_domain"] != "updates.example.org" {
		t.Errorf("unexpected auth verdicts: %v", auth)
	}

	msgBytes, err := json.Marshal(message)
	if err != nil {
		t.Fatalf("failed to marshal triage message: %v", err)
	}
	if len(msgBytes) >= 600 {
		t.Errorf("expected triage message JSON < 600 bytes, got %d bytes: %s", len(msgBytes), string(msgBytes))
	}
	if len(defaultText) <= len(msgBytes)*2 {
		t.Errorf("expected triage message (%d bytes) to be much smaller than default metadata response (%d bytes)", len(msgBytes), len(defaultText))
	}
}

func TestGmailGetMessages_HeadersTriageAuthVariants(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	fixtures.MockService.AddMessage(newTestMessageWithHeavyMetadata(
		"msg-fail", "t1",
		"mx.example.com; dkim=fail header.d=spoof.example.com; spf=softfail smtp.mailfrom=spoof.example.com; dmarc=fail header.from=spoof.example.com",
		"",
	))
	fixtures.MockService.AddMessage(newTestMessageWithHeavyMetadata(
		"msg-multi-dkim", "t2",
		"mx.example.com; dkim=fail header.d=stale.example.net; dkim=pass header.d=verified.example.org; spf=pass; dmarc=pass",
		"",
	))
	fixtures.MockService.AddMessage(newTestMessageWithHeavyMetadata(
		"msg-spf-fallback", "t3",
		"",
		"pass (mx.example.com: domain of sender@example.net designates 192.0.2.8 as permitted sender) client-ip=192.0.2.8;",
	))
	fixtures.MockService.AddMessage(newTestMessageWithHeavyMetadata(
		"msg-none", "t4",
		"",
		"",
	))

	result, err := TestableGmailGetMessages(t.Context(), makeRequest(map[string]any{
		"message_ids": []any{"msg-fail", "msg-multi-dkim", "msg-spf-fallback", "msg-none"},
		"format":      "metadata",
		"headers":     "triage",
	}), fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	messages := response["messages"].([]any)
	if len(messages) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(messages))
	}

	wantAuth := []struct {
		id         string
		spf        string
		dkim       string
		dmarc      string
		dkimDomain string
	}{
		{id: "msg-fail", spf: "fail", dkim: "fail", dmarc: "fail", dkimDomain: "spoof.example.com"},
		{id: "msg-multi-dkim", spf: "pass", dkim: "pass", dmarc: "pass", dkimDomain: "verified.example.org"},
		{id: "msg-spf-fallback", spf: "pass", dkim: "none", dmarc: "none", dkimDomain: ""},
		{id: "msg-none", spf: "none", dkim: "none", dmarc: "none", dkimDomain: ""},
	}

	for i, want := range wantAuth {
		msg := messages[i].(map[string]any)
		if msg["id"] != want.id {
			t.Fatalf("message[%d].id = %v, want %q", i, msg["id"], want.id)
		}
		auth := msg["auth"].(map[string]any)
		if auth["spf"] != want.spf || auth["dkim"] != want.dkim || auth["dmarc"] != want.dmarc {
			t.Errorf("%s auth = %v, want spf=%s dkim=%s dmarc=%s", want.id, auth, want.spf, want.dkim, want.dmarc)
		}
		gotDomain, _ := auth["dkim_domain"].(string)
		if gotDomain != want.dkimDomain {
			t.Errorf("%s dkim_domain = %q, want %q", want.id, gotDomain, want.dkimDomain)
		}
	}
}

// === gmail_get_thread tests ===

func TestGmailGetThread_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessage("msg1", "thread123", "Original Subject", "alice@example.com", "me@example.com", "Original message", []string{"INBOX"})
	msg2 := newTestMessage("msg2", "thread123", "Re: Original Subject", "me@example.com", "alice@example.com", "Reply message", []string{"SENT"})
	thread := newTestThread("thread123", []*gmail.Message{msg1, msg2})
	fixtures.MockService.AddThread(thread)

	request := makeRequest(map[string]any{
		"thread_id": "thread123",
	})

	result, err := TestableGmailGetThread(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify response
	response := extractResponse(t, result)
	if response["thread_id"] != "thread123" {
		t.Errorf("expected thread id=thread123, got %v", response["thread_id"])
	}
	messages, ok := response["messages"].([]any)
	if !ok {
		t.Fatal("expected messages array in response")
	}
	if len(messages) != 2 {
		t.Errorf("expected 2 messages in thread, got %d", len(messages))
	}
}

func TestGmailGetThread_NotFound(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"thread_id": "nonexistent",
	})

	result, err := TestableGmailGetThread(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error for nonexistent thread")
	}
}

// TestGmailGetThread_DefaultOmitsPayloadHeaders verifies the #199 default
// applies to the thread surface: no "headers" argument means no message in
// the thread carries payload_headers, while each still gets the curated
// headers map.
func TestGmailGetThread_DefaultOmitsPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessageWithNoisyHeaders("msg1", "thread123")
	msg2 := newTestMessageWithNoisyHeaders("msg2", "thread123")
	thread := newTestThread("thread123", []*gmail.Message{msg1, msg2})
	fixtures.MockService.AddThread(thread)

	request := makeRequest(map[string]any{
		"thread_id": "thread123",
	})

	result, err := TestableGmailGetThread(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	messages, ok := response["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("expected 2 messages in response, got %v", response["messages"])
	}
	for _, rawMsg := range messages {
		message, ok := rawMsg.(map[string]any)
		if !ok {
			t.Fatalf("expected message object, got %T", rawMsg)
		}
		if _, ok := message["payload_headers"]; ok {
			t.Error("expected payload_headers to be absent by default (#199)")
		}
		if _, ok := message["headers"].(map[string]any); !ok {
			t.Fatal("expected headers map in each message")
		}
	}
}

// TestGmailGetThread_HeadersRawIncludesPayloadHeaders verifies the thread
// surface opts into payload_headers per message when headers="raw",
// preserving repeated headers in order.
func TestGmailGetThread_HeadersRawIncludesPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessageWithNoisyHeaders("msg1", "thread123")
	thread := newTestThread("thread123", []*gmail.Message{msg1})
	fixtures.MockService.AddThread(thread)

	// The same fixture omits payload_headers by default and includes them only
	// when headers="raw".
	defaultResult, err := TestableGmailGetThread(context.Background(), makeRequest(map[string]any{
		"thread_id": "thread123",
	}), fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected default-mode error: %v", err)
	}
	if defaultResult.IsError {
		t.Fatalf("expected default-mode success, got error: %v", defaultResult.Content)
	}
	defaultResponse := extractResponse(t, defaultResult)
	defaultMessages, ok := defaultResponse["messages"].([]any)
	if !ok || len(defaultMessages) != 1 {
		t.Fatalf("expected 1 message in default response, got %v", defaultResponse["messages"])
	}
	defaultMessage, ok := defaultMessages[0].(map[string]any)
	if !ok {
		t.Fatalf("expected default message object, got %T", defaultMessages[0])
	}
	if _, ok := defaultMessage["payload_headers"]; ok {
		t.Error("expected payload_headers to be absent by default (#199)")
	}

	request := makeRequest(map[string]any{
		"thread_id": "thread123",
		"headers":   "raw",
	})

	result, err := TestableGmailGetThread(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	response := extractResponse(t, result)
	messages, ok := response["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("expected 1 message in response, got %v", response["messages"])
	}
	message, ok := messages[0].(map[string]any)
	if !ok {
		t.Fatalf("expected message object, got %T", messages[0])
	}
	payloadHeaders, ok := message["payload_headers"].([]any)
	if !ok {
		t.Fatal("expected payload_headers array with headers=raw")
	}

	var receivedValues []string
	for _, rawHeader := range payloadHeaders {
		header, ok := rawHeader.(map[string]any)
		if !ok {
			t.Fatalf("expected payload header object, got %T", rawHeader)
		}
		if header["name"] == "Received" {
			receivedValues = append(receivedValues, fmt.Sprintf("%v", header["value"]))
		}
	}
	if len(receivedValues) != 2 || receivedValues[0] != "from first.example.com" || receivedValues[1] != "from second.example.com" {
		t.Errorf("expected 2 ordered Received headers, got %v", receivedValues)
	}
}

// TestGmailGetThread_HeadersInvalidValueReturnsError mirrors the single-get
// hard-error behavior for the thread surface.
func TestGmailGetThread_HeadersInvalidValueReturnsError(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg1 := newTestMessage("msg1", "thread123", "Subject", "a@example.com", "me@example.com", "Body", []string{"INBOX"})
	thread := newTestThread("thread123", []*gmail.Message{msg1})
	fixtures.MockService.AddThread(thread)

	request := makeRequest(map[string]any{
		"thread_id": "thread123",
		"headers":   "rawish",
	})

	result, err := TestableGmailGetThread(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected error for invalid headers value")
	}
	errText := common.ResultText(result)
	if !strings.Contains(errText, "rawish") {
		t.Errorf("expected error to name the rejected value %q, got: %s", "rawish", errText)
	}
}

// === gmail_send tests ===

func TestGmailSend_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"subject": "Test Email",
		"body":    "This is a test email.",
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify SendMessage was called
	if !fixtures.MockService.WasMethodCalled("SendMessage") {
		t.Error("expected SendMessage to be called")
	}

	// Verify response has message id (indicating success)
	response := extractResponse(t, result)
	if response["id"] == nil || response["id"] == "" {
		t.Errorf("expected message id in response, got %v", response["id"])
	}
}

func TestGmailSend_WithCCAndBCC(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"cc":      "cc@example.com",
		"bcc":     "bcc@example.com",
		"subject": "Test Email",
		"body":    "This is a test email.",
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}
}

func TestGmailSend_MissingTo(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"subject": "Test Email",
		"body":    "This is a test email.",
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error for missing 'to' field")
	}
}

func TestGmailSend_NoSubjectAllowed(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	// Gmail allows sending emails without a subject
	request := makeRequest(map[string]any{
		"to":   "recipient@example.com",
		"body": "This is a test email.",
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should succeed - subject is optional
	if result.IsError {
		t.Errorf("expected success for email without subject, got error: %v", result.Content)
	}
}

func TestGmailSend_WithAttachment(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	attachmentPath := filepath.Join(t.TempDir(), "notes.txt")
	attachmentData := []byte("attachment contents")
	if err := os.WriteFile(attachmentPath, attachmentData, 0o600); err != nil {
		t.Fatalf("write attachment fixture: %v", err)
	}

	request := makeRequest(map[string]any{
		"to":          "recipient@example.com",
		"subject":     "Test Email",
		"body":        "This is a test email.",
		"attachments": []any{attachmentPath},
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	raw := decodeRawEmail(t, lastGmailMessageArg(t, fixtures, "SendMessage").Raw)
	for _, want := range []string{
		"Content-Type: multipart/mixed;",
		"Content-Type: text/plain; charset=\"UTF-8\"",
		"Content-Disposition: attachment; filename=notes.txt",
		"name=notes.txt",
		"Content-Transfer-Encoding: base64",
		base64.StdEncoding.EncodeToString(attachmentData),
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw message missing %q:\n%s", want, raw)
		}
	}
}

func TestGmailSend_MissingAttachmentPath(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	missingPath := filepath.Join(t.TempDir(), "missing.pdf")

	request := makeRequest(map[string]any{
		"to":          "recipient@example.com",
		"subject":     "Test Email",
		"body":        "This is a test email.",
		"attachments": []any{missingPath},
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected error for missing attachment path")
	}
	if !strings.Contains(getTextResult(result), missingPath) {
		t.Fatalf("expected error to name missing path %q, got %q", missingPath, getTextResult(result))
	}
	if fixtures.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("SendMessage should not be called when attachment validation fails")
	}
}

func TestGmailSend_AttachmentSizeLimit(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	largePath := filepath.Join(t.TempDir(), "large.bin")
	file, err := os.Create(largePath)
	if err != nil {
		t.Fatalf("create large attachment fixture: %v", err)
	}
	if err := file.Truncate(gmailMaxOutgoingRawBytes + 1); err != nil {
		t.Fatalf("resize large attachment fixture: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close large attachment fixture: %v", err)
	}

	request := makeRequest(map[string]any{
		"to":          "recipient@example.com",
		"subject":     "Test Email",
		"body":        "This is a test email.",
		"attachments": []any{largePath},
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected error for oversized attachment")
	}
	if !strings.Contains(getTextResult(result), largePath) {
		t.Fatalf("expected error to name oversized path %q, got %q", largePath, getTextResult(result))
	}
	if fixtures.MockService.WasMethodCalled("SendMessage") {
		t.Fatal("SendMessage should not be called when attachment validation fails")
	}
}

// === gmail_reply tests ===

func TestGmailReply_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	// Add original message to reply to
	originalMsg := newTestMessage("msg123", "thread123", "Original Subject", "sender@example.com", "me@example.com", "Original body", []string{"INBOX"})
	fixtures.MockService.AddMessage(originalMsg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
		"body":       "Thanks for your email!",
	})

	result, err := TestableGmailReply(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify GetMessage was called to fetch original
	if !fixtures.MockService.WasMethodCalled("GetMessage") {
		t.Error("expected GetMessage to be called")
	}

	// Verify SendMessage was called
	if !fixtures.MockService.WasMethodCalled("SendMessage") {
		t.Error("expected SendMessage to be called")
	}
}

func TestGmailReply_ReplyAll(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	originalMsg := newTestMessage("msg123", "thread123", "Original Subject", "sender@example.com", "me@example.com, other@example.com", "Original body", []string{"INBOX"})
	fixtures.MockService.AddMessage(originalMsg)

	request := makeRequest(map[string]any{
		"message_id": "msg123",
		"body":       "Reply to all!",
		"reply_all":  true,
	})

	result, err := TestableGmailReply(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}
}

func TestGmailReply_MessageNotFound(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"message_id": "nonexistent",
		"body":       "Reply body",
	})

	result, err := TestableGmailReply(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error for nonexistent message")
	}
}

func TestGmailReply_WithAttachment(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	attachmentPath := filepath.Join(t.TempDir(), "reply.pdf")
	attachmentData := []byte("%PDF-1.4 fake pdf data")
	if err := os.WriteFile(attachmentPath, attachmentData, 0o600); err != nil {
		t.Fatalf("write attachment fixture: %v", err)
	}

	originalMsg := newTestMessage("msg123", "thread123", "Original Subject", "sender@example.com", "me@example.com", "Original body", []string{"INBOX"})
	originalMsg.Payload.Headers = append(originalMsg.Payload.Headers, &gmail.MessagePartHeader{Name: "Message-ID", Value: "<msg123@example.com>"})
	fixtures.MockService.AddMessage(originalMsg)

	request := makeRequest(map[string]any{
		"message_id":  "msg123",
		"body":        "Reply with file",
		"attachments": []any{attachmentPath},
	})

	result, err := TestableGmailReply(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	message := lastGmailMessageArg(t, fixtures, "SendMessage")
	if message.ThreadId != "thread123" {
		t.Fatalf("expected reply to stay in thread123, got %q", message.ThreadId)
	}
	raw := decodeRawEmail(t, message.Raw)
	for _, want := range []string{
		"In-Reply-To: <msg123@example.com>",
		"References: <msg123@example.com>",
		"Content-Type: multipart/mixed;",
		"Content-Type: application/pdf; name=reply.pdf",
		"Content-Disposition: attachment; filename=reply.pdf",
		base64.StdEncoding.EncodeToString(attachmentData),
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw reply missing %q:\n%s", want, raw)
		}
	}
}

// === gmail_draft tests ===

func TestGmailDraft_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"subject": "Draft Subject",
		"body":    "Draft body content",
	})

	result, err := TestableGmailDraft(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify CreateDraft was called
	if !fixtures.MockService.WasMethodCalled("CreateDraft") {
		t.Error("expected CreateDraft to be called")
	}

	// Verify response contains draft ID
	response := extractResponse(t, result)
	if response["id"] == nil {
		t.Error("expected draft id in response")
	}
}

func TestGmailDraft_ForThread(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{
		"to":        "recipient@example.com",
		"subject":   "Re: Original Subject",
		"body":      "Draft reply",
		"thread_id": "thread123",
	})

	result, err := TestableGmailDraft(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}
}

func TestGmailDraft_WithAttachment(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	attachmentPath := filepath.Join(t.TempDir(), "README")
	attachmentData := []byte("no extension")
	if err := os.WriteFile(attachmentPath, attachmentData, 0o600); err != nil {
		t.Fatalf("write attachment fixture: %v", err)
	}

	request := makeRequest(map[string]any{
		"to":          "recipient@example.com",
		"subject":     "Draft Subject",
		"body":        "Draft body content",
		"attachments": []any{attachmentPath},
	})

	result, err := TestableGmailDraft(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	draft := lastGmailDraftArg(t, fixtures, "CreateDraft")
	if draft.Message == nil {
		t.Fatal("expected draft message")
	}
	raw := decodeRawEmail(t, draft.Message.Raw)
	for _, want := range []string{
		"Content-Type: multipart/mixed;",
		"Content-Type: application/octet-stream; name=README",
		"Content-Disposition: attachment; filename=README",
		base64.StdEncoding.EncodeToString(attachmentData),
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw draft missing %q:\n%s", want, raw)
		}
	}
}

// === gmail_list_labels tests ===

func TestGmailListLabels_Success(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	// Add test labels
	fixtures.MockService.AddLabel(newTestLabel("INBOX", "INBOX", "system", 100, 10))
	fixtures.MockService.AddLabel(newTestLabel("SENT", "SENT", "system", 50, 0))
	fixtures.MockService.AddLabel(newTestLabel("Label_1", "Work", "user", 25, 5))

	request := makeRequest(map[string]any{})

	result, err := TestableGmailListLabels(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify ListLabels was called
	if !fixtures.MockService.WasMethodCalled("ListLabels") {
		t.Error("expected ListLabels to be called")
	}

	// Verify response
	response := extractResponse(t, result)
	labels, ok := response["labels"].([]any)
	if !ok {
		t.Fatal("expected labels array in response")
	}
	if len(labels) != 3 {
		t.Errorf("expected 3 labels, got %d", len(labels))
	}
}

func TestGmailListLabels_Empty(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	request := makeRequest(map[string]any{})

	result, err := TestableGmailListLabels(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}

	// Verify response has empty labels array
	response := extractResponse(t, result)
	labels, ok := response["labels"].([]any)
	if !ok {
		t.Fatal("expected labels array in response")
	}
	if len(labels) != 0 {
		t.Errorf("expected 0 labels, got %d", len(labels))
	}
}

// === Error handling tests ===

func TestGmailSearch_ServiceError(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	fixtures.MockService.SetError("simulated API error")

	request := makeRequest(map[string]any{
		"query": "test",
	})

	result, err := TestableGmailSearch(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error when service fails")
	}
}

func TestGmailGetMessage_ServiceError(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	fixtures.MockService.SetError("simulated API error")

	request := makeRequest(map[string]any{
		"message_id": "msg123",
	})

	result, err := TestableGmailGetMessage(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error when service fails")
	}
}

func TestGmailSend_ServiceError(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	fixtures.MockService.SetError("simulated API error")

	request := makeRequest(map[string]any{
		"to":      "recipient@example.com",
		"subject": "Test",
		"body":    "Body",
	})

	result, err := TestableGmailSend(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.IsError {
		t.Error("expected error when service fails")
	}
}

// === body_format tests ===

// encodeBase64Standard encodes using standard base64 URL encoding (with padding),
// matching the decoding used by ExtractBodyParts.
func encodeBase64Standard(s string) string {
	return base64.URLEncoding.EncodeToString([]byte(s))
}

// newTestHTMLMessage creates a message with both text/plain and text/html parts.
func newTestHTMLMessage(id, body string) *gmail.Message {
	return &gmail.Message{
		Id:       id,
		ThreadId: "thread1",
		Payload: &gmail.MessagePart{
			MimeType: "multipart/alternative",
			Parts: []*gmail.MessagePart{
				{
					MimeType: "text/plain",
					Body:     &gmail.MessagePartBody{Data: encodeBase64Standard("plain: " + body)},
				},
				{
					MimeType: "text/html",
					Body:     &gmail.MessagePartBody{Data: encodeBase64Standard("<p>html: " + body + "</p>")},
				},
			},
		},
	}
}

// TestGmailGetMessage_DefaultBodyFormatIsText verifies that the default body_format
// is text (plain text), not html, to minimise token usage.
func TestGmailGetMessage_DefaultBodyFormatIsText(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestHTMLMessage("msg1", "hello world")
	fixtures.MockService.AddMessage(msg)

	// No body_format specified — should default to text.
	request := makeRequest(map[string]any{
		"message_id": "msg1",
	})

	result, err := TestableGmailGetMessage(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}

	response := extractResponse(t, result)
	body, _ := response["body"].(string)

	// Default should be plain text, not HTML.
	if body == "" {
		t.Fatal("expected body in response")
	}
	if body != "plain: hello world" {
		t.Errorf("default body_format should be text; got body=%q", body)
	}
	// HTML body should not be present when using text format.
	if _, hasHTML := response["body_html"]; hasHTML {
		t.Error("body_html should not be present when body_format=text (default)")
	}
}

// TestGmailGetMessage_ExplicitHTMLBodyFormat verifies that callers can still request HTML explicitly.
func TestGmailGetMessage_ExplicitHTMLBodyFormat(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestHTMLMessage("msg2", "hello world")
	fixtures.MockService.AddMessage(msg)

	request := makeRequest(map[string]any{
		"message_id":  "msg2",
		"body_format": "html",
	})

	result, err := TestableGmailGetMessage(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}

	response := extractResponse(t, result)
	body, _ := response["body"].(string)

	if body == "" {
		t.Fatal("expected body in response for html format")
	}
	// HTML body should be returned when explicitly requested.
	if body != "<p>html: hello world</p>" {
		t.Errorf("expected HTML body; got %q", body)
	}
}

// TestGmailGetMessages_DefaultBodyFormatIsText verifies that gmail_get_messages also
// defaults to text body format.
func TestGmailGetMessages_DefaultBodyFormatIsText(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	msg := newTestHTMLMessage("msg3", "batch message")
	fixtures.MockService.AddMessage(msg)

	// No body_format specified — should default to text.
	request := makeRequest(map[string]any{
		"message_ids": []any{"msg3"},
	})

	result, err := TestableGmailGetMessages(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected tool error: %v", result.Content)
	}

	response := extractResponse(t, result)
	messages, ok := response["messages"].([]any)
	if !ok || len(messages) == 0 {
		t.Fatal("expected messages in response")
	}

	msg0 := messages[0].(map[string]any)
	body, _ := msg0["body"].(string)
	if body != "plain: batch message" {
		t.Errorf("default body_format for get_messages should be text; got body=%q", body)
	}
}

// === attachment exposure tests (#156) ===

// newTestMessageWithAttachment builds a multipart/mixed message whose first
// child is a text/plain body and second child is a PDF attachment. This is
// the shape Gmail returns for a normal "email with one PDF" — the attachment
// has Filename, MimeType, and Body.AttachmentId populated.
func newTestMessageWithAttachment(id string) *gmail.Message {
	return &gmail.Message{
		Id:       id,
		ThreadId: "thread1",
		Payload: &gmail.MessagePart{
			MimeType: "multipart/mixed",
			Parts: []*gmail.MessagePart{
				{
					PartId:   "0",
					MimeType: "text/plain",
					Body:     &gmail.MessagePartBody{Data: encodeBase64Standard("body text")},
				},
				{
					PartId:   "1",
					MimeType: "application/pdf",
					Filename: "spec.pdf",
					Body:     &gmail.MessagePartBody{AttachmentId: "ATT-PDF-1", Size: 123456},
				},
			},
		},
	}
}

// newTestMessageWithNestedAttachment models a multipart/mixed → multipart/alternative
// (text+html) + a sibling image attachment. Verifies recursion reaches all
// branches and the alternative sub-tree doesn't shadow the sibling attachment.
func newTestMessageWithNestedAttachment(id string) *gmail.Message {
	return &gmail.Message{
		Id:       id,
		ThreadId: "thread1",
		Payload: &gmail.MessagePart{
			MimeType: "multipart/mixed",
			Parts: []*gmail.MessagePart{
				{
					PartId:   "0",
					MimeType: "multipart/alternative",
					Parts: []*gmail.MessagePart{
						{
							PartId:   "0.0",
							MimeType: "text/plain",
							Body:     &gmail.MessagePartBody{Data: encodeBase64Standard("inline text")},
						},
						{
							PartId:   "0.1",
							MimeType: "text/html",
							Body:     &gmail.MessagePartBody{Data: encodeBase64Standard("<p>inline html</p>")},
						},
					},
				},
				{
					PartId:   "1",
					MimeType: "image/png",
					Filename: "screenshot.png",
					Body:     &gmail.MessagePartBody{AttachmentId: "ATT-IMG-1", Size: 9876},
				},
			},
		},
	}
}

// TestFormatMessage_AttachmentsExposed is the canonical regression for #156:
// a message with one PDF attachment must surface an `attachments` array on the
// response containing attachment_id, filename, mime_type, and size — the four
// fields a caller needs to round-trip through gmail_get_attachment.
func TestFormatMessage_AttachmentsExposed(t *testing.T) {
	msg := newTestMessageWithAttachment("msg-att-1")

	result := FormatMessage(msg)

	atts, ok := result["attachments"].([]map[string]any)
	if !ok {
		t.Fatalf("expected []map[string]any attachments field, got %T", result["attachments"])
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}

	att := atts[0]
	if got := att["attachment_id"]; got != "ATT-PDF-1" {
		t.Errorf("attachment_id: got %v, want ATT-PDF-1", got)
	}
	if got := att["filename"]; got != "spec.pdf" {
		t.Errorf("filename: got %v, want spec.pdf", got)
	}
	if got := att["mime_type"]; got != "application/pdf" {
		t.Errorf("mime_type: got %v, want application/pdf", got)
	}
	if got, ok := att["size"].(int64); !ok || got != 123456 {
		t.Errorf("size: got %v (%T), want int64(123456)", att["size"], att["size"])
	}
	if got := att["part_id"]; got != "1" {
		t.Errorf("part_id: got %v, want 1", got)
	}
}

// TestFormatMessage_NestedAttachments verifies the walker reaches attachments
// that are siblings of nested multipart sub-trees (the common
// multipart/mixed → multipart/alternative shape Gmail uses for HTML emails
// with attachments).
func TestFormatMessage_NestedAttachments(t *testing.T) {
	msg := newTestMessageWithNestedAttachment("msg-att-2")

	result := FormatMessage(msg)

	atts, ok := result["attachments"].([]map[string]any)
	if !ok {
		t.Fatalf("expected attachments field, got %T", result["attachments"])
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment after nested walk, got %d", len(atts))
	}
	if got := atts[0]["attachment_id"]; got != "ATT-IMG-1" {
		t.Errorf("attachment_id: got %v, want ATT-IMG-1", got)
	}
	if got := atts[0]["part_id"]; got != "1" {
		t.Errorf("part_id: got %v, want 1 (top-level sibling, not 0.x)", got)
	}
}

// TestFormatMessage_NoAttachmentsOmitsKey verifies that a message with no
// attachments does NOT include the `attachments` key at all (rather than an
// empty slice). Callers can rely on key absence as the no-attachments signal.
func TestFormatMessage_NoAttachmentsOmitsKey(t *testing.T) {
	msg := newTestHTMLMessage("msg-no-att", "no attachments here")

	result := FormatMessage(msg)

	if _, has := result["attachments"]; has {
		t.Errorf("attachments key should be absent when there are no attachments, got %v", result["attachments"])
	}
}

// TestExtractAttachments_NilPayload guards against a nil payload (Gmail can
// return responses with no payload for format=minimal). Must not panic.
func TestExtractAttachments_NilPayload(t *testing.T) {
	if got := ExtractAttachments(nil); got != nil {
		t.Errorf("expected nil for nil payload, got %v", got)
	}
}

// TestExtractAttachments_MultipleAttachments verifies the walker accumulates
// across all attachment-bearing parts when several siblings carry attachments.
func TestExtractAttachments_MultipleAttachments(t *testing.T) {
	payload := &gmail.MessagePart{
		MimeType: "multipart/mixed",
		Parts: []*gmail.MessagePart{
			{
				PartId:   "0",
				MimeType: "text/plain",
				Body:     &gmail.MessagePartBody{Data: encodeBase64Standard("body")},
			},
			{
				PartId:   "1",
				MimeType: "application/pdf",
				Filename: "first.pdf",
				Body:     &gmail.MessagePartBody{AttachmentId: "A1", Size: 100},
			},
			{
				PartId:   "2",
				MimeType: "image/jpeg",
				Filename: "second.jpg",
				Body:     &gmail.MessagePartBody{AttachmentId: "A2", Size: 200},
			},
		},
	}

	atts := ExtractAttachments(payload)
	if len(atts) != 2 {
		t.Fatalf("expected 2 attachments, got %d", len(atts))
	}
	ids := []string{atts[0]["attachment_id"].(string), atts[1]["attachment_id"].(string)}
	if ids[0] != "A1" || ids[1] != "A2" {
		t.Errorf("expected ids [A1, A2] in walk order, got %v", ids)
	}
}
