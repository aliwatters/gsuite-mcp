package gmail

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
)

// getTextResult extracts the text from a tool result for error messages.
func getTextResult(result *mcp.CallToolResult) string {
	if len(result.Content) == 0 {
		return ""
	}
	tc, ok := result.Content[0].(mcp.TextContent)
	if !ok {
		return ""
	}
	return tc.Text
}

func TestTestableGmailSendAs(t *testing.T) {
	fix := NewGmailTestFixtures()
	ctx := context.Background()

	// Seed send-as aliases
	fix.MockService.AddSendAs(&gmail.SendAs{
		SendAsEmail:        "primary@example.com",
		DisplayName:        "Primary User",
		IsPrimary:          true,
		IsDefault:          true,
		VerificationStatus: "accepted",
	})
	fix.MockService.AddSendAs(&gmail.SendAs{
		SendAsEmail:        "alias@example.com",
		DisplayName:        "Alias User",
		ReplyToAddress:     "reply@example.com",
		Signature:          "<b>My Signature</b>",
		VerificationStatus: "accepted",
	})

	t.Run("ListSendAs", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{})
		result, err := TestableGmailListSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Fatalf("unexpected tool error: %s", getTextResult(result))
		}

		resp := extractResponse(t, result)
		if resp["send_as_count"] == nil {
			t.Error("expected send_as_count in response")
		}
		if !fix.MockService.WasMethodCalled("ListSendAs") {
			t.Error("expected ListSendAs to be called")
		}
	})

	t.Run("GetSendAs", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"send_as_email": "alias@example.com",
		})
		result, err := TestableGmailGetSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Fatalf("unexpected tool error: %s", getTextResult(result))
		}

		resp := extractResponse(t, result)
		if resp["send_as_email"] != "alias@example.com" {
			t.Errorf("expected alias@example.com, got %v", resp["send_as_email"])
		}
	})

	t.Run("GetSendAs_missing_email", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{})
		result, err := TestableGmailGetSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.IsError {
			t.Error("expected error for missing send_as_email")
		}
	})

	t.Run("GetSendAs_not_found", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"send_as_email": "notfound@example.com",
		})
		result, err := TestableGmailGetSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.IsError {
			t.Error("expected error for non-existent send-as")
		}
	})

	t.Run("CreateSendAs", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"send_as_email":    "new@example.com",
			"display_name":     "New Alias",
			"reply_to_address": "reply-new@example.com",
		})
		result, err := TestableGmailCreateSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Errorf("unexpected error: %s", getTextResult(result))
		}
		if !fix.MockService.WasMethodCalled("CreateSendAs") {
			t.Error("expected CreateSendAs to be called")
		}
		if _, ok := fix.MockService.SendAs["new@example.com"]; !ok {
			t.Error("expected send-as to be added to mock store")
		}
	})

	t.Run("UpdateSendAs", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"send_as_email": "alias@example.com",
			"display_name":  "Updated Alias",
		})
		result, err := TestableGmailUpdateSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Errorf("unexpected error: %s", getTextResult(result))
		}
	})

	t.Run("DeleteSendAs", func(t *testing.T) {
		fix.MockService.AddSendAs(&gmail.SendAs{
			SendAsEmail: "todelete@example.com",
			DisplayName: "To Delete",
		})

		req := common.CreateMCPRequest(map[string]any{
			"send_as_email": "todelete@example.com",
		})
		result, err := TestableGmailDeleteSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Errorf("unexpected error: %s", getTextResult(result))
		}
		if _, ok := fix.MockService.SendAs["todelete@example.com"]; ok {
			t.Error("expected send-as to be removed from mock store")
		}
	})

	t.Run("VerifySendAs", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"send_as_email": "alias@example.com",
		})
		result, err := TestableGmailVerifySendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Errorf("unexpected error: %s", getTextResult(result))
		}
		if !fix.MockService.WasMethodCalled("VerifySendAs") {
			t.Error("expected VerifySendAs to be called")
		}
	})

	t.Run("API_error", func(t *testing.T) {
		fix.MockService.SetError("send-as API failure")
		defer func() { fix.MockService.Error = nil }()

		req := common.CreateMCPRequest(map[string]any{})
		result, err := TestableGmailListSendAs(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.IsError {
			t.Error("expected error result for API failure")
		}
	})
}

func TestSendAsInsufficientScopeError(t *testing.T) {
	fix := NewGmailTestFixtures()
	account := "support@example.com"
	scopeErr := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Request had insufficient authentication scopes.",
		Errors: []googleapi.ErrorItem{{
			Reason:  "ACCESS_TOKEN_SCOPE_INSUFFICIENT",
			Message: "Request had insufficient authentication scopes.",
		}},
	}

	cases := []struct {
		name  string
		scope string
		args  map[string]any
		call  func(context.Context, mcp.CallToolRequest, *GmailHandlerDeps) (*mcp.CallToolResult, error)
	}{
		{
			name:  "create",
			scope: auth.ScopeGmailSettingsSharing,
			args:  map[string]any{"account": account, "send_as_email": "alias@example.com", "display_name": "Alias"},
			call:  TestableGmailCreateSendAs,
		},
		{
			name:  "update",
			scope: auth.ScopeGmailSettingsBasic,
			args:  map[string]any{"account": account, "send_as_email": "alias@example.com", "display_name": "Alias"},
			call:  TestableGmailUpdateSendAs,
		},
		{
			name:  "delete",
			scope: auth.ScopeGmailSettingsSharing,
			args:  map[string]any{"account": account, "send_as_email": "alias@example.com"},
			call:  TestableGmailDeleteSendAs,
		},
		{
			name:  "verify",
			scope: auth.ScopeGmailSettingsSharing,
			args:  map[string]any{"account": account, "send_as_email": "alias@example.com"},
			call:  TestableGmailVerifySendAs,
		},
		{
			name:  "list",
			scope: auth.ScopeGmailSettingsBasic,
			args:  map[string]any{"account": account},
			call:  TestableGmailListSendAs,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fix.MockService.Error = scopeErr
			t.Cleanup(func() { fix.MockService.Error = nil })

			result, err := tc.call(t.Context(), common.CreateMCPRequest(tc.args), fix.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result == nil || !result.IsError {
				t.Fatal("expected tool error for insufficient scope")
			}
			text := getTextResult(result)
			if !strings.Contains(text, tc.scope) {
				t.Errorf("error missing scope %s: %s", tc.scope, text)
			}
			if tc.scope == auth.ScopeGmailSettingsSharing {
				if !strings.Contains(text, "domain-wide delegation") || strings.Contains(text, "Run: gsuite-mcp auth") {
					t.Errorf("error did not explain the delegated credential requirement: %s", text)
				}
				if !strings.Contains(text, `Settings > Accounts > "Send mail as"`) || !strings.Contains(text, "issues/254") {
					t.Errorf("error missing Gmail web settings or #254 guidance: %s", text)
				}
			} else if !strings.Contains(text, "gsuite-mcp auth "+account) {
				t.Errorf("error missing re-auth command: %s", text)
			}
			if strings.Contains(text, "Gmail API error:") {
				t.Errorf("raw API error was returned: %s", text)
			}
		})
	}

	t.Run("default changes during request", func(t *testing.T) {
		fix := NewGmailTestFixtures()
		fix.MockService.Error = scopeErr
		resolutions := 0
		fix.Deps.EmailResolver = func(mcp.CallToolRequest) (string, error) {
			resolutions++
			if resolutions == 1 {
				return account, nil
			}
			return "new-default@example.com", nil
		}

		result, err := TestableGmailListSendAs(t.Context(), common.CreateMCPRequest(nil), fix.Deps)
		if err != nil || result == nil || !result.IsError {
			t.Fatalf("expected an insufficient-scope tool error, got %v, %v", result, err)
		}
		if message := getTextResult(result); resolutions != 1 || !strings.Contains(message, "gsuite-mcp auth "+account) {
			t.Fatalf("expected guidance for the original account after one resolution, got %d resolutions and %q", resolutions, message)
		}
	})

	t.Run("domain-wide delegation only error", func(t *testing.T) {
		fix.MockService.Error = &googleapi.Error{
			Code:    http.StatusForbidden,
			Message: "Access restricted to service accounts that have been delegated domain-wide authority",
			Errors:  []googleapi.ErrorItem{{Reason: "forbidden"}},
		}
		t.Cleanup(func() { fix.MockService.Error = nil })

		result, err := TestableGmailCreateSendAs(t.Context(), common.CreateMCPRequest(map[string]any{
			"account":       account,
			"send_as_email": "alias@example.com",
		}), fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		text := getTextResult(result)
		if result == nil || !result.IsError || !strings.Contains(text, "issues/254") || strings.Contains(text, "Gmail API error:") {
			t.Errorf("expected send-as guidance for domain-wide-only 403, got: %s", text)
		}
	})

	t.Run("unrelated error stays raw", func(t *testing.T) {
		fix.MockService.Error = &googleapi.Error{
			Code:    http.StatusForbidden,
			Message: "Permission denied",
			Errors:  []googleapi.ErrorItem{{Reason: "forbidden"}},
		}
		t.Cleanup(func() { fix.MockService.Error = nil })

		result, err := TestableGmailCreateSendAs(t.Context(), common.CreateMCPRequest(map[string]any{
			"account":       account,
			"send_as_email": "alias@example.com",
		}), fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil || !result.IsError {
			t.Fatal("expected tool error")
		}
		text := getTextResult(result)
		if !strings.Contains(text, "Gmail API error:") {
			t.Errorf("expected raw Gmail API error, got: %s", text)
		}
		if strings.Contains(text, auth.ScopeGmailSettingsSharing) {
			t.Errorf("unrelated 403 was rewritten as a missing scope: %s", text)
		}
	})
}

func TestTestableGmailDelegates(t *testing.T) {
	fix := NewGmailTestFixtures()
	ctx := context.Background()

	// Seed delegates
	fix.MockService.AddDelegate(&gmail.Delegate{
		DelegateEmail:      "delegate1@example.com",
		VerificationStatus: "accepted",
	})
	fix.MockService.AddDelegate(&gmail.Delegate{
		DelegateEmail:      "delegate2@example.com",
		VerificationStatus: "pending",
	})

	t.Run("ListDelegates", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{})
		result, err := TestableGmailListDelegates(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Fatalf("unexpected tool error: %s", getTextResult(result))
		}

		resp := extractResponse(t, result)
		if resp["delegate_count"] == nil {
			t.Error("expected delegate_count in response")
		}
		if !fix.MockService.WasMethodCalled("ListDelegates") {
			t.Error("expected ListDelegates to be called")
		}
	})

	t.Run("CreateDelegate", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"delegate_email": "newdelegate@example.com",
		})
		result, err := TestableGmailCreateDelegate(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Errorf("unexpected error: %s", getTextResult(result))
		}
		if !fix.MockService.WasMethodCalled("CreateDelegate") {
			t.Error("expected CreateDelegate to be called")
		}
		if _, ok := fix.MockService.Delegates["newdelegate@example.com"]; !ok {
			t.Error("expected delegate to be added to mock store")
		}
	})

	t.Run("CreateDelegate_missing_email", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{})
		result, err := TestableGmailCreateDelegate(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.IsError {
			t.Error("expected error for missing delegate_email")
		}
	})

	t.Run("DeleteDelegate", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"delegate_email": "delegate1@example.com",
		})
		result, err := TestableGmailDeleteDelegate(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Errorf("unexpected error: %s", getTextResult(result))
		}
		if _, ok := fix.MockService.Delegates["delegate1@example.com"]; ok {
			t.Error("expected delegate to be removed from mock store")
		}
	})

	t.Run("DeleteDelegate_not_found", func(t *testing.T) {
		req := common.CreateMCPRequest(map[string]any{
			"delegate_email": "notfound@example.com",
		})
		result, err := TestableGmailDeleteDelegate(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.IsError {
			t.Error("expected error for non-existent delegate")
		}
	})

	t.Run("API_error", func(t *testing.T) {
		fix.MockService.SetError("delegate API failure")
		defer func() { fix.MockService.Error = nil }()

		req := common.CreateMCPRequest(map[string]any{})
		result, err := TestableGmailListDelegates(ctx, req, fix.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.IsError {
			t.Error("expected error result for API failure")
		}
	})
}
