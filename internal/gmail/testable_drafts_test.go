package gmail

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"google.golang.org/api/gmail/v1"
)

func TestGmailUpdateDraft_RecipientHeaders(t *testing.T) {
	stored := "From: Support <support@example.com>\r\nTo: alice@example.com\r\nCc: team@example.net\r\nBcc: bob@example.org\r\nSubject: Re: Plan\r\nIn-Reply-To: <orig@example.com>\r\nReferences: <root@example.com>\r\n"
	cases := []struct {
		name, to, drop string
		args           map[string]any
	}{
		{"body only", "alice@example.com", "", map[string]any{"draft_id": "draft1", "body": "Edited reply"}},
		{"explicit to", "bob@example.org", "", map[string]any{"draft_id": "draft1", "to": "bob@example.org", "body": "Edited reply"}},
		{"lost To", "alice@example.com", "To", map[string]any{"draft_id": "draft1", "body": "Edited reply"}},
		{"lost Cc", "alice@example.com", "Cc", map[string]any{"draft_id": "draft1", "body": "Edited reply"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			fx.MockService.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{Id: "m1", ThreadId: "thread-orig", Raw: rawPlainMessage(stored)}})
			if tc.drop != "" {
				fx.Deps.ServiceFactory = &common.MockServiceFactory[GmailService]{MockService: &dropHeaderReadback{MockGmailService: fx.MockService, drop: tc.drop}}
			}
			logs := captureLogs(t)
			result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(tc.args), fx.Deps)
			got := requireToolSuccess(t, result, err)
			if tc.drop == "" {
				msg := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft).Message
				h := rawHeaders(t, decodeRawEmail(t, msg.Raw))
				_, from := decodedMailbox(t, h.Get("From"))
				if from != "support@example.com" || msg.ThreadId != "thread-orig" || got["thread_id"] != "thread-orig" || got["readback_status"] != ReadbackStatusVerified || h.Get("Subject") != "Re: Plan" || h.Get("To") != tc.to || h.Get("Cc") != "team@example.net" || h.Get("Bcc") != "bob@example.org" {
					t.Fatalf("receipt=%#v to=%s cc=%s bcc=%s from=%s subj=%s thread=%s", got, h.Get("To"), h.Get("Cc"), h.Get("Bcc"), h.Get("From"), h.Get("Subject"), msg.ThreadId)
				}
			} else if detail, _ := got["mismatch"].(string); got["readback_status"] != ReadbackStatusFailed || !strings.Contains(detail, tc.drop) || !strings.Contains(logs.String(), "gmail_update_draft readback mismatch for draft draft1") || !strings.Contains(logs.String(), tc.drop) {
				t.Fatalf("receipt=%#v log=%q", got, logs.String())
			}
		})
	}
}

type dropHeaderReadback struct {
	*MockGmailService
	drop string
	n    int
}

func (s *dropHeaderReadback) GetDraft(ctx context.Context, id, format string) (*gmail.Draft, error) {
	s.n++
	d, err := s.MockGmailService.GetDraft(ctx, id, format)
	if err != nil || d == nil || d.Message == nil || s.n == 1 {
		return d, err
	}
	d.Message.Raw = ""
	if p := d.Message.Payload; p != nil {
		p.Headers = slices.DeleteFunc(p.Headers, func(h *gmail.MessagePartHeader) bool {
			return h == nil || strings.EqualFold(h.Name, s.drop)
		})
	}
	return d, nil
}
