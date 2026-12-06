package gmail

import (
	"testing"

	"google.golang.org/api/gmail/v1"
)

// TestGmailReply_GroupAndCommentRecipients covers RFC 5322 group and comment
// syntax in inbound recipient headers. A Bcc-only message addressed only to
// the primary keeps the default sender instead of being refused.
func TestGmailReply_GroupAndCommentRecipients(t *testing.T) {
	cases := []struct {
		name   string
		to     string
		want   string
		source string
	}{
		{name: "empty group", to: "undisclosed-recipients:;", source: FromSourceDefault},
		{name: "group with alias", to: "Team: support@example.com, person@elsewhere.test;", want: "support@example.com", source: FromSourceInboundRecipient},
		{name: "comment", to: "billing@example.com (Billing desk)", want: "billing@example.com", source: FromSourceInboundRecipient},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			msg := newTestMessage("msg123", "thread123", "Subject", "sender@example.com", tc.to, "Body", nil)
			msg.Payload.Headers = append(msg.Payload.Headers, &gmail.MessagePartHeader{Name: "Delivered-To", Value: "test@example.com"})
			fx.MockService.AddMessage(msg)
			result, err := TestableGmailReply(t.Context(), makeRequest(map[string]any{
				"message_id": "msg123",
				"body":       "Reply",
			}), fx.Deps)
			response := requireToolSuccess(t, result, err)
			if response["from_source"] != tc.source {
				t.Fatalf("source = %v", response["from_source"])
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
