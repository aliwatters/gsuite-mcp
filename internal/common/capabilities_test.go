package common_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/citation"
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/aliwatters/gsuite-mcp/internal/config"
	"github.com/aliwatters/gsuite-mcp/internal/gmail"
)

func setupCommonCapabilityTestEnv(t *testing.T, configJSON string) (*common.Deps, *atomic.Int32) {
	t.Helper()
	var tokenHits atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"fresh-tok","token_type":"Bearer","expires_in":3600}`)
	}))
	t.Cleanup(tokenSrv.Close)

	prevDir := config.DefaultConfigDir()
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir(prevDir) })

	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	secret := fmt.Sprintf(`{"installed":{"client_id":"test-client","client_secret":"test-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":%q,"redirect_uris":["http://localhost"]}}`, tokenSrv.URL)
	if err := os.WriteFile(config.ClientSecretPath(), []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	if configJSON != "" {
		if err := os.WriteFile(config.ConfigPath(), []byte(configJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mgr, err := auth.NewManager()
	if err != nil {
		t.Fatalf("auth.NewManager: %v", err)
	}
	d := &common.Deps{AuthManager: mgr}
	return d, &tokenHits
}

func writeExpiredCredFile(t *testing.T, email string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"token":         "stale-access",
		"refresh_token": "refresh-tok",
		"token_uri":     "https://oauth2.googleapis.com/token",
		"client_id":     "test-client",
		"client_secret": "test-secret",
		"scopes":        []string{"openid"},
		"expiry":        time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail(email), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestServiceForToolNameAndRequiredServices(t *testing.T) {
	for _, svc := range config.KnownServices() {
		toolName := svc + "_example_tool"
		if got := common.ServiceForToolName(toolName); got != svc {
			t.Errorf("ServiceForToolName(%q) = %q, want %q", toolName, got, svc)
		}
		if req := common.RequiredServicesForTool(toolName); !slices.Equal(req, []string{svc}) {
			t.Errorf("RequiredServicesForTool(%q) = %v, want [%s]", toolName, req, svc)
		}
	}
	if got := common.ServiceForToolName("citation_lookup"); got != "citation" {
		t.Fatalf("ServiceForToolName(citation_lookup) = %q, want citation", got)
	}
	if req := common.RequiredServicesForTool("citation_lookup"); !slices.Equal(req, []string{"drive", "sheets", "slides"}) {
		t.Fatalf("RequiredServicesForTool(citation_lookup) = %v", req)
	}
	if got := common.ServiceForToolName("unknown_action"); got != "" {
		t.Fatalf("ServiceForToolName(unknown_action) = %q, want empty", got)
	}
}

func TestResolveAccountFromRequestWithDepsEnforcesCapabilities(t *testing.T) {
	cfgJSON := `{
  "accounts": {
    "student@university.example": {"status": "blocked", "reason": "Error 400: admin_policy_enforced"},
    "retired@example.com": {"status": "disabled", "reason": "offboarded"},
    "calonly@example.com": {"services": ["calendar", "tasks"]}
  }
}`
	d, tokenHits := setupCommonCapabilityTestEnv(t, cfgJSON)
	writeExpiredCredFile(t, "calonly@example.com")
	writeExpiredCredFile(t, "student@university.example")

	t.Run("blocked account fails fast even without credential file", func(t *testing.T) {
		// Remove credential file to confirm policy fires before credential check.
		_ = os.Remove(config.CredentialPathForEmail("student@university.example"))
		req := &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{
				Name:      "calendar_list_events",
				Arguments: json.RawMessage(`{"account":"student@university.example"}`),
			},
		}
		_, err := common.ResolveAccountFromRequestWithDeps(req, d)
		if !errors.Is(err, auth.ErrAccountBlocked) || !strings.Contains(err.Error(), "admin_policy_enforced") {
			t.Fatalf("got err=%v, want ErrAccountBlocked with reason", err)
		}
	})

	t.Run("disabled account fails fast", func(t *testing.T) {
		req := &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{
				Name:      "gmail_search",
				Arguments: json.RawMessage(`{"account":"retired@example.com"}`),
			},
		}
		_, err := common.ResolveAccountFromRequestWithDeps(req, d)
		if !errors.Is(err, auth.ErrAccountDisabled) {
			t.Fatalf("got err=%v, want ErrAccountDisabled", err)
		}
	})

	t.Run("disallowed service fails fast with allowed service list", func(t *testing.T) {
		req := &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{
				Name:      "gmail_search",
				Arguments: json.RawMessage(`{"account":"calonly@example.com"}`),
			},
		}
		_, err := common.ResolveAccountFromRequestWithDeps(req, d)
		if !errors.Is(err, auth.ErrServiceNotEnabledForAccount) || !strings.Contains(err.Error(), "calendar, tasks") {
			t.Fatalf("got err=%v, want ErrServiceNotEnabledForAccount listing [calendar, tasks]", err)
		}
	})

	t.Run("citation tool checks required drive/sheets/slides", func(t *testing.T) {
		req := &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{
				Name:      "citation_lookup",
				Arguments: json.RawMessage(`{"account":"calonly@example.com"}`),
			},
		}
		_, err := common.ResolveAccountFromRequestWithDeps(req, d)
		if !errors.Is(err, auth.ErrServiceNotEnabledForAccount) {
			t.Fatalf("got err=%v, want ErrServiceNotEnabledForAccount", err)
		}
	})

	t.Run("allowed service resolves account cleanly", func(t *testing.T) {
		req := &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{
				Name:      "calendar_list_events",
				Arguments: json.RawMessage(`{"account":"calonly@example.com"}`),
			},
		}
		got, err := common.ResolveAccountFromRequestWithDeps(req, d)
		if err != nil || got != "calonly@example.com" {
			t.Fatalf("got (%q, %v), want (calonly@example.com, nil)", got, err)
		}
	})

	if hits := tokenHits.Load(); hits != 0 {
		t.Fatalf("expected 0 token refresh calls during ResolveAccountFromRequestWithDeps, got %d", hits)
	}
}

func TestNewDefaultHandlerDepsInfersServiceAndEnforcesPolicyWithoutToolName(t *testing.T) {
	cfgJSON := `{
  "accounts": {
    "calonly@example.com": {"services": ["calendar", "tasks"]},
    "student@university.example": {"status": "blocked", "reason": "policy"}
  }
}`
	d, tokenHits := setupCommonCapabilityTestEnv(t, cfgJSON)
	writeExpiredCredFile(t, "calonly@example.com")
	writeExpiredCredFile(t, "student@university.example")

	prevGlobal := common.GetDeps()
	common.SetDeps(d)
	t.Cleanup(func() { common.SetDeps(prevGlobal) })

	gmailDeps := common.NewDefaultHandlerDeps(gmail.NewGmailService, d)
	reqNoName := common.CreateMCPRequest(map[string]any{"account": "calonly@example.com"})
	_, errRes, ok := common.ResolveServiceOrError(t.Context(), reqNoName, gmailDeps, gmailDeps)
	if ok || errRes == nil || !errRes.IsError {
		t.Fatalf("expected error result for disallowed gmail service, got ok=%v res=%#v", ok, errRes)
	}
	if msg := common.ResultText(errRes); !strings.Contains(msg, "service_not_enabled_for_account") || !strings.Contains(msg, "calendar, tasks") {
		t.Fatalf("unexpected error text: %q", msg)
	}

	// Citation service infers drive/sheets/slides dependencies.
	citDeps := common.NewDefaultHandlerDeps(func(ctx context.Context, client *http.Client) (citation.CitationService, error) {
		return citation.NewRealCitationService(ctx, client, nil)
	}, d)
	_, errRes, ok = common.ResolveServiceOrError(t.Context(), reqNoName, citDeps, citDeps)
	if ok || errRes == nil || !strings.Contains(common.ResultText(errRes), "service_not_enabled_for_account") {
		t.Fatalf("expected citation policy rejection, got ok=%v msg=%q", ok, common.ResultText(errRes))
	}

	// Blocked account fails fast without token refresh.
	reqBlocked := common.CreateMCPRequest(map[string]any{"account": "student@university.example"})
	_, errRes, ok = common.ResolveServiceOrError(t.Context(), reqBlocked, gmailDeps, gmailDeps)
	if ok || errRes == nil || !strings.Contains(common.ResultText(errRes), "blocked") {
		t.Fatalf("expected blocked rejection, got ok=%v msg=%q", ok, common.ResultText(errRes))
	}

	if hits := tokenHits.Load(); hits != 0 {
		t.Fatalf("expected 0 token refresh calls, got %d", hits)
	}
}

func TestWithDriveAccessCheckEnforcesAccountPolicyBeforeRefresh(t *testing.T) {
	cfgJSON := `{
  "drive_access": {"allowed": ["Shared Engineering"]},
  "accounts": {
    "calonly@example.com": {"services": ["calendar"]},
    "student@university.example": {"status": "blocked", "reason": "admin_policy_enforced"}
  }
}`
	d, tokenHits := setupCommonCapabilityTestEnv(t, cfgJSON)
	d.DriveAccessFilter = common.NewDriveAccessFilter(&config.DriveAccess{Allowed: []string{"Shared Engineering"}})
	writeExpiredCredFile(t, "calonly@example.com")
	writeExpiredCredFile(t, "student@university.example")

	handlerCalled := false
	wrapped := common.WithDriveAccessCheck(func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		handlerCalled = true
		return common.NewToolResultText("ok"), nil
	}, "document_id", d)

	for _, tc := range []struct {
		name    string
		account string
		wantSub string
	}{
		{name: "blocked", account: "student@university.example", wantSub: "admin_policy_enforced"},
		{name: "disallowed docs", account: "calonly@example.com", wantSub: "service_not_enabled_for_account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handlerCalled = false
			args, _ := json.Marshal(map[string]any{"account": tc.account, "document_id": "doc-123"})
			req := &mcp.CallToolRequest{
				Params: &mcp.CallToolParamsRaw{
					Name:      "docs_get",
					Arguments: args,
				},
			}
			res, err := wrapped(t.Context(), req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if handlerCalled {
				t.Fatal("wrapped handler ran despite policy rejection")
			}
			if res == nil || !res.IsError || !strings.Contains(common.ResultText(res), tc.wantSub) {
				t.Fatalf("got res=%#v, want error containing %q", res, tc.wantSub)
			}
		})
	}

	if hits := tokenHits.Load(); hits != 0 {
		t.Fatalf("expected 0 token refresh calls, got %d", hits)
	}
}

func TestWithDriveAccessCheckFailsClosedWhenDriveDisabled(t *testing.T) {
	cfgJSON := `{
  "drive_access": {"allowed": ["Shared Engineering"]},
  "accounts": {
    "docs@example.com": {"services": ["docs"]}
  }
}`
	d, tokenHits := setupCommonCapabilityTestEnv(t, cfgJSON)
	d.DriveAccessFilter = common.NewDriveAccessFilter(&config.DriveAccess{Allowed: []string{"Shared Engineering"}})
	writeExpiredCredFile(t, "docs@example.com")

	handlerCalled := false
	wrapped := common.WithDriveAccessCheck(func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		handlerCalled = true
		return common.NewToolResultText("ok"), nil
	}, "document_id", d)

	args, err := json.Marshal(map[string]any{"account": "docs@example.com", "document_id": "doc-123"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := wrapped(t.Context(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{
			Name:      "docs_get",
			Arguments: args,
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if handlerCalled {
		t.Fatal("wrapped handler ran when drive is disabled for the account")
	}
	if res == nil || !res.IsError || !strings.Contains(common.ResultText(res), "service_not_enabled_for_account") {
		t.Fatalf("got res=%#v, want service_not_enabled_for_account", res)
	}
	if hits := tokenHits.Load(); hits != 0 {
		t.Fatalf("expected 0 token refresh calls, got %d", hits)
	}
}
