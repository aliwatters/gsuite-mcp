package gmail

import (
	"context"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"google.golang.org/api/gmail/v1"
)

func seedRecipientReplyDraft(m *MockGmailService) {
	m.AddDraft(&gmail.Draft{Id: "draft1", Message: &gmail.Message{
		Id: "m1", ThreadId: "thread-orig",
		Raw: rawPlainMessage("From: Support <support@example.com>\r\nTo: alice@example.com\r\nCc: team@example.net\r\nBcc: bob@example.org\r\nSubject: Re: Plan\r\nIn-Reply-To: <orig@example.com>\r\nReferences: <root@example.com>\r\n"),
	}})
}

func TestGmailUpdateDraft_OmittedRecipientsPreserved(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	for name, tc := range map[string]struct {
		args map[string]any
		to   string
	}{
		"body only":   {map[string]any{"draft_id": "draft1", "body": "Edited reply"}, "alice@example.com"},
		"explicit to": {map[string]any{"draft_id": "draft1", "to": "bob@example.org", "body": "Edited reply"}, "bob@example.org"},
	} {
		t.Run(name, func(t *testing.T) {
			seedRecipientReplyDraft(fx.MockService)
			result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(tc.args), fx.Deps)
			response := requireToolSuccess(t, result, err)
			update := lastMethodCall(t, fx, "UpdateDraft").Args[1].(*gmail.Draft)
			headers := rawHeaders(t, decodeRawEmail(t, update.Message.Raw))
			_, from := decodedMailbox(t, headers.Get("From"))
			if response["readback_status"] != ReadbackStatusVerified || response["thread_id"] != "thread-orig" || update.Message.ThreadId != "thread-orig" || from != "support@example.com" || headers.Get("Subject") != "Re: Plan" || headers.Get("To") != tc.to || headers.Get("Cc") != "team@example.net" || headers.Get("Bcc") != "bob@example.org" {
				t.Fatalf("receipt=%#v To=%q Cc=%q Bcc=%q From=%q Subject=%q thread=%q", response, headers.Get("To"), headers.Get("Cc"), headers.Get("Bcc"), headers.Get("From"), headers.Get("Subject"), update.Message.ThreadId)
			}
		})
	}
}

// dropHeaderService strips one header from every GetDraft after the pre-write read.
type dropHeaderService struct {
	*MockGmailService
	drop string
	n    int
}

func (s *dropHeaderService) GetDraft(ctx context.Context, id, format string) (*gmail.Draft, error) {
	s.n++
	draft, err := s.MockGmailService.GetDraft(ctx, id, format)
	if err != nil || draft == nil || draft.Message == nil || s.n == 1 {
		return draft, err
	}
	draft.Message.Raw = ""
	if p := draft.Message.Payload; p != nil {
		kept := make([]*gmail.MessagePartHeader, 0, len(p.Headers))
		for _, h := range p.Headers {
			if h != nil && !strings.EqualFold(h.Name, s.drop) {
				kept = append(kept, h)
			}
		}
		p.Headers = kept
	}
	return draft, nil
}

func TestGmailUpdateDraft_ReadbackFailsWhenRecipientLost(t *testing.T) {
	for _, header := range []string{"To", "Cc"} {
		t.Run(header, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			seedRecipientReplyDraft(fx.MockService)
			fx.Deps.ServiceFactory = &common.MockServiceFactory[GmailService]{MockService: &dropHeaderService{MockGmailService: fx.MockService, drop: header}}
			logs := captureLogs(t)
			result, err := TestableGmailUpdateDraft(t.Context(), makeRequest(map[string]any{"draft_id": "draft1", "body": "Edited reply"}), fx.Deps)
			response := requireToolSuccess(t, result, err)
			detail, _ := response["mismatch"].(string)
			if response["readback_status"] != ReadbackStatusFailed || !strings.Contains(detail, header) || !strings.Contains(logs.String(), "gmail_update_draft readback mismatch for draft draft1") || !strings.Contains(logs.String(), header) {
				t.Fatalf("receipt=%#v log=%q", response, logs.String())
			}
		})
	}
}
