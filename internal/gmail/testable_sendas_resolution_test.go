package gmail

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestSendAsResolvesAccountOnce proves each send-as handler resolves the default
// account a single time and names that account in its error, even when the
// default changes between resolutions.
func TestSendAsResolvesAccountOnce(t *testing.T) {
	scopeErr := &googleapi.Error{
		Code:   http.StatusForbidden,
		Errors: []googleapi.ErrorItem{{Reason: "ACCESS_TOKEN_SCOPE_INSUFFICIENT"}},
	}
	args := map[string]any{"send_as_email": "alias@example.com"}
	handlers := map[string]func(context.Context, *mcp.CallToolRequest, *GmailHandlerDeps) (*mcp.CallToolResult, error){
		"list":   TestableGmailListSendAs,
		"get":    TestableGmailGetSendAs,
		"create": TestableGmailCreateSendAs,
		"update": TestableGmailUpdateSendAs,
		"delete": TestableGmailDeleteSendAs,
		"verify": TestableGmailVerifySendAs,
	}

	for name, call := range handlers {
		t.Run(name, func(t *testing.T) {
			fix := NewGmailTestFixtures()
			fix.MockService.Error = scopeErr

			var calls atomic.Int32
			var created []string
			deps := &GmailHandlerDeps{
				EmailResolver: func(*mcp.CallToolRequest) (string, error) {
					// The default account changes after the first resolution.
					if calls.Add(1) == 1 {
						return "first@example.com", nil
					}
					return "second@example.com", nil
				},
				ServiceFactory: recordingFactory{inner: fix.Deps.ServiceFactory, emails: &created},
			}

			result, err := call(t.Context(), common.CreateMCPRequest(args), deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result == nil || !result.IsError {
				t.Fatal("expected a tool error")
			}
			if got := calls.Load(); got != 1 {
				t.Errorf("EmailResolver called %d times, want 1", got)
			}
			if len(created) != 1 || created[0] != "first@example.com" {
				t.Errorf("service created for %v, want [first@example.com]", created)
			}
			text := getTextResult(result)
			if strings.Contains(text, "second@example.com") {
				t.Errorf("error named the wrong account: %s", text)
			}
			// Sharing-scope handlers give web-settings guidance with no account.
			sharing := name == "create" || name == "delete" || name == "verify"
			if !sharing && !strings.Contains(text, "gsuite-mcp auth first@example.com") {
				t.Errorf("error did not name the resolved account: %s", text)
			}
		})
	}
}

func TestGmailToolErrorForAccountUsesGivenAccount(t *testing.T) {
	scopeErr := &googleapi.Error{
		Code:   http.StatusForbidden,
		Errors: []googleapi.ErrorItem{{Reason: "ACCESS_TOKEN_SCOPE_INSUFFICIENT"}},
	}
	text := getTextResult(gmailToolErrorForAccount("given@example.com", auth.ScopeGmailSettingsBasic, scopeErr))
	if !strings.Contains(text, "gsuite-mcp auth given@example.com") {
		t.Errorf("message did not use the given account: %s", text)
	}
	if !strings.Contains(text, "Stop any running gsuite-mcp MCP server first") {
		t.Errorf("message missing stop-server guidance: %s", text)
	}
}

type recordingFactory struct {
	inner  common.ServiceFactory[GmailService]
	emails *[]string
}

func (f recordingFactory) CreateService(ctx context.Context, email string) (GmailService, error) {
	*f.emails = append(*f.emails, email)
	return f.inner.CreateService(ctx, email)
}
