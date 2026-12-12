package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
	searchconsole "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

func TestErrNoCredentials(t *testing.T) {
	// Test that ErrNoCredentials can be wrapped and unwrapped correctly
	wrappedErr := errors.New("no credentials for personal")
	testErr := errors.Join(ErrNoCredentials, wrappedErr)

	if !errors.Is(testErr, ErrNoCredentials) {
		t.Error("expected error to be ErrNoCredentials")
	}
}

func TestHandleOAuthCallback_ErrorResultShowsErrorPage(t *testing.T) {
	// Verify that when authResult contains an error, the callback handler
	// renders the error page instead of the success page with an empty email.
	state := "test-state"
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	resultCh := make(chan authResult, 1)

	handler := handleOAuthCallback(state, codeCh, errCh, resultCh)

	// Simulate: the main loop sends an authResult with an error
	// (e.g., token exchange failed)
	resultCh <- authResult{err: fmt.Errorf("failed to exchange code for token: connection refused")}

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&code=valid-code", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	resp := w.Result()
	body := w.Body.String()

	// Should render error page (400), not success page (200)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for auth failure, got %d", resp.StatusCode)
	}

	// Should NOT contain success page indicators
	if strings.Contains(body, "Authentication Successful") {
		t.Error("expected error page, but got success page")
	}

	// Should contain the error message
	if !strings.Contains(body, "failed to exchange code") {
		t.Errorf("expected error message in body, got: %s", body)
	}
}

func TestHandleOAuthCallback_SuccessResultShowsSuccessPage(t *testing.T) {
	// Verify that when authResult has no error, success page is rendered.
	state := "test-state"
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	resultCh := make(chan authResult, 1)

	handler := handleOAuthCallback(state, codeCh, errCh, resultCh)

	resultCh <- authResult{email: "user@example.com", otherAccounts: []string{"other@example.com"}}

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&code=valid-code", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	resp := w.Result()
	body := w.Body.String()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 for success, got %d", resp.StatusCode)
	}

	if !strings.Contains(body, "user@example.com") {
		t.Errorf("expected email in success page, got: %s", body)
	}
	if !strings.Contains(body, "The default account was not changed.") {
		t.Errorf("expected default-account note when other accounts exist, got: %s", body)
	}
}

// === Unverified app / Workspace domain tests ===

func TestHandleOAuthCallback_AccessDeniedNoDesc_IsUnclassified(t *testing.T) {
	// access_denied with no error_description does not say whether the cause was
	// admin policy, Testing/audience, or a cancelled consent.
	state := "test-state"
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	resultCh := make(chan authResult, 1)

	handler := handleOAuthCallback(state, codeCh, errCh, resultCh)

	req := httptest.NewRequest(http.MethodGet,
		"/oauth2callback?state=test-state&error=access_denied&code=authcode-should-not-leak",
		nil)
	w := httptest.NewRecorder()

	handler(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", resp.StatusCode)
	}

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrOAuthAccessDenied) {
			t.Errorf("expected ErrOAuthAccessDenied, got %v", err)
		}
		if errors.Is(err, ErrOAuthAdminPolicy) || errors.Is(err, ErrOAuthAudience) || errors.Is(err, ErrOAuthConsentCancelled) {
			t.Errorf("empty description was classified as a specific denial: %v", err)
		}
		if !strings.Contains(err.Error(), "error=access_denied") {
			t.Errorf("original error was not preserved: %v", err)
		}
		if strings.Contains(err.Error(), "authcode-should-not-leak") {
			t.Errorf("authorization code leaked into error: %v", err)
		}
	default:
		t.Error("expected an error on errCh")
	}

	body := w.Body.String()
	if strings.Contains(body, "Workspace Admin Policy") {
		t.Errorf("empty description must not be labeled an unverified-app admin block: %s", body)
	}
	if !strings.Contains(body, "error=access_denied") {
		t.Errorf("expected verbatim error in page, got: %s", body)
	}
	if strings.Contains(body, "authcode-should-not-leak") {
		t.Errorf("authorization code leaked into page: %s", body)
	}
	if !strings.Contains(body, "not detected automatically") {
		t.Errorf("expected the undetectable-403 note, got: %s", body)
	}
}

func TestHandleOAuthCallback_AccessDeniedWithAdminDesc_IsAdminPolicy(t *testing.T) {
	state := "test-state"
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	resultCh := make(chan authResult, 1)

	handler := handleOAuthCallback(state, codeCh, errCh, resultCh)

	req := httptest.NewRequest(http.MethodGet,
		"/oauth2callback?state=test-state&error=access_denied&error_description=Admin+policy+restricts+access",
		nil)
	w := httptest.NewRecorder()

	handler(w, req)

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrOAuthAdminPolicy) {
			t.Errorf("expected ErrOAuthAdminPolicy, got %v", err)
		}
		if !strings.Contains(err.Error(), "error=access_denied") || !strings.Contains(err.Error(), "Admin policy restricts access") {
			t.Errorf("original error was not preserved: %v", err)
		}
	default:
		t.Error("expected an error on errCh")
	}

	body := w.Body.String()
	if !strings.Contains(body, "Workspace Admin Policy") || !strings.Contains(body, "Admin policy restricts access") {
		t.Errorf("expected admin diagnosis and original description, got: %s", body)
	}
}

func TestHandleOAuthCallback_AccessDeniedUserCancelled_IsCancellation(t *testing.T) {
	// access_denied can also happen when the user clicks "Cancel" — not an admin block.
	state := "test-state"
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	resultCh := make(chan authResult, 1)

	handler := handleOAuthCallback(state, codeCh, errCh, resultCh)

	req := httptest.NewRequest(http.MethodGet,
		"/oauth2callback?state=test-state&error=access_denied&error_description=User+denied+access",
		nil)
	w := httptest.NewRecorder()

	handler(w, req)

	select {
	case err := <-errCh:
		if errors.Is(err, ErrOAuthAdminPolicy) {
			t.Errorf("user-denied access_denied should NOT be ErrOAuthAdminPolicy, got %v", err)
		}
		if !errors.Is(err, ErrOAuthConsentCancelled) {
			t.Errorf("expected ErrOAuthConsentCancelled, got %v", err)
		}
		if !strings.Contains(err.Error(), "User denied access") {
			t.Errorf("original description was not preserved: %v", err)
		}
	default:
		t.Error("expected an error on errCh")
	}
}

func TestIsWorkspaceDomain(t *testing.T) {
	cases := []struct {
		email string
		want  bool
	}{
		{"user@gmail.com", false},
		{"user@googlemail.com", false},
		{"USER@GMAIL.COM", false}, // case-insensitive
		{"user@company.com", true},
		{"user@school.edu", true},
		{"user@corp.google.com", true},
		{"", false},
		{"notanemail", false},
	}

	for _, tc := range cases {
		got := isWorkspaceDomain(tc.email)
		if got != tc.want {
			t.Errorf("isWorkspaceDomain(%q) = %v, want %v", tc.email, got, tc.want)
		}
	}
}

func TestHandleOAuthCallback_TimeoutShowsErrorPage(t *testing.T) {
	// This test verifies the timeout path. We use a very short timeout
	// by not sending anything on resultCh.
	// Note: This test is slow because it waits for the oauthResultTimeout.
	// We skip it in short mode.
	if testing.Short() {
		t.Skip("skipping timeout test in short mode")
	}

	state := "test-state"
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	resultCh := make(chan authResult) // unbuffered, nothing will be sent

	handler := handleOAuthCallback(state, codeCh, errCh, resultCh)

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&code=valid-code", nil)
	w := httptest.NewRecorder()

	start := time.Now()
	handler(w, req)
	elapsed := time.Since(start)

	// Should have waited roughly oauthResultTimeout
	if elapsed < 5*time.Second {
		t.Errorf("expected handler to wait at least 5s, waited %v", elapsed)
	}

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 for timeout, got %d", resp.StatusCode)
	}
}

// === Refresh token preservation tests ===

// newTestManager creates a Manager with a minimal oauth2.Config and the given config dir.
func newTestManager(t *testing.T, configDir string) *Manager {
	t.Helper()
	config.SetConfigDir(configDir)
	t.Cleanup(func() { config.SetConfigDir("") })
	return &Manager{
		oauthConfig: &oauth2.Config{
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			Endpoint: oauth2.Endpoint{
				TokenURL: "https://oauth2.googleapis.com/token",
			},
			Scopes: []string{"openid"},
		},
	}
}

func TestSaveTokenForEmail_PreservesExistingRefreshToken(t *testing.T) {
	// When a refresh response omits refresh_token (the normal Google behaviour),
	// saveTokenForEmail must keep the original refresh token from disk.
	dir := t.TempDir()
	m := newTestManager(t, dir)

	email := "user@example.com"

	// First save: initial grant with refresh token.
	initial := &oauth2.Token{
		AccessToken:  "access1",
		RefreshToken: "refresh-original",
		Expiry:       time.Now().Add(time.Hour),
	}
	if err := m.saveTokenForEmail(email, initial); err != nil {
		t.Fatalf("initial save failed: %v", err)
	}

	// Simulate a silent refresh: Google returns new access token but NO refresh token.
	refreshed := &oauth2.Token{
		AccessToken:  "access2",
		RefreshToken: "", // empty — normal for refresh responses
		Expiry:       time.Now().Add(time.Hour),
	}
	if err := m.saveTokenForEmail(email, refreshed); err != nil {
		t.Fatalf("refresh save failed: %v", err)
	}

	// Read back and verify refresh token was preserved.
	stored, err := loadTokenForEmail(email)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if stored.RefreshToken != "refresh-original" {
		t.Errorf("expected refresh_token %q to be preserved, got %q", "refresh-original", stored.RefreshToken)
	}
	if stored.Token != "access2" {
		t.Errorf("expected access token to be updated to %q, got %q", "access2", stored.Token)
	}
}

func TestSaveTokenForEmail_NewRefreshTokenOverridesOld(t *testing.T) {
	// When a refresh response includes a new refresh token, it should replace the old one.
	// (Rare but can happen with prompt=consent or forced re-auth.)
	dir := t.TempDir()
	m := newTestManager(t, dir)

	email := "user@example.com"

	initial := &oauth2.Token{
		AccessToken:  "access1",
		RefreshToken: "refresh-original",
		Expiry:       time.Now().Add(time.Hour),
	}
	if err := m.saveTokenForEmail(email, initial); err != nil {
		t.Fatalf("initial save failed: %v", err)
	}

	updated := &oauth2.Token{
		AccessToken:  "access2",
		RefreshToken: "refresh-new",
		Expiry:       time.Now().Add(time.Hour),
	}
	if err := m.saveTokenForEmail(email, updated); err != nil {
		t.Fatalf("updated save failed: %v", err)
	}

	stored, err := loadTokenForEmail(email)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if stored.RefreshToken != "refresh-new" {
		t.Errorf("expected new refresh token %q, got %q", "refresh-new", stored.RefreshToken)
	}
}

func TestSaveTokenForEmail_ReplacesExistingAccessOnlyCredential(t *testing.T) {
	m := newTestManager(t, t.TempDir())
	const email = "access-only@example.com"
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatalf("create credential directory: %v", err)
	}
	if err := os.WriteFile(config.CredentialPathForEmail(email), []byte(`{"token":"old-access"}`), 0600); err != nil {
		t.Fatalf("write existing access-only credential: %v", err)
	}
	if err := m.saveTokenForEmail(email, &oauth2.Token{AccessToken: "new-access"}); err != nil {
		t.Fatalf("save access-only credential: %v", err)
	}
	stored, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("load access-only credential: %v", err)
	}
	if stored.Token != "new-access" || stored.RefreshToken != "" {
		t.Fatal("expected the new access token and no refresh token")
	}
}

func TestIsAuthExpiredError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"invalid_grant", fmt.Errorf("oauth2: %q %q", "invalid_grant", "Token has been expired or revoked."), true},
		{"invalid_grant bare", fmt.Errorf("oauth2: invalid_grant"), true},
		{"token has been expired lower", fmt.Errorf("token has been expired or revoked"), true},
		{"unrelated error", fmt.Errorf("connection refused"), false},
		{"401 but not grant", fmt.Errorf("oauth2: 401 Unauthorized"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isAuthExpiredError(tc.err)
			if got != tc.want {
				t.Errorf("isAuthExpiredError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestErrAuthExpired_IsDetectable(t *testing.T) {
	// Verify ErrAuthExpired wraps correctly so callers can use errors.Is.
	wrapped := fmt.Errorf("%w: token for user@example.com has expired: %w",
		ErrAuthExpired, fmt.Errorf("oauth2: invalid_grant"))
	if !errors.Is(wrapped, ErrAuthExpired) {
		t.Error("expected errors.Is(err, ErrAuthExpired) to be true")
	}
}

func TestAuthExpiredError_CLIFallback(t *testing.T) {
	// When no AuthServerURL is set, the remediation message must include the
	// gsuite-mcp auth CLI command, the affected account, and a note that no
	// MCP server restart is required. The raw oauth2 error must NOT appear in
	// the user-facing string (it stays in the error chain for errors.Is only).
	m := &Manager{}
	cause := fmt.Errorf("oauth2: %q %q", "invalid_grant", "Token has been expired or revoked.")
	email := "user@example.com"

	err := m.authExpiredError(email, cause)

	if !errors.Is(err, ErrAuthExpired) {
		t.Error("expected errors.Is(err, ErrAuthExpired) to be true")
	}
	msg := err.Error()
	if !strings.Contains(msg, email) {
		t.Errorf("expected account email %q in error message, got: %s", email, msg)
	}
	if !strings.Contains(msg, "gsuite-mcp auth") {
		t.Errorf("expected 'gsuite-mcp auth' in error message, got: %s", msg)
	}
	if !strings.Contains(msg, "no MCP server restart") {
		t.Errorf("expected 'no MCP server restart' in error message, got: %s", msg)
	}
	// Original error must be preserved in the chain (not in Error() string, but via errors.Is).
	if !errors.Is(err, cause) {
		t.Error("expected original cause error to be preserved in the error chain")
	}
	// Raw oauth2 error text must NOT appear in the user-facing message.
	if strings.Contains(msg, "oauth2:") {
		t.Errorf("raw oauth2 error text should not appear in user-facing message, got: %s", msg)
	}
}

func TestAuthExpiredError_AuthServerURL(t *testing.T) {
	// When AuthServerURL is set, the remediation message must surface the browser
	// URL with the account query param (?account=<email>) instead of the CLI command.
	m := &Manager{AuthServerURL: "http://localhost:38917/auth"}
	cause := fmt.Errorf("oauth2: invalid_grant")
	email := "work@company.com"

	err := m.authExpiredError(email, cause)

	if !errors.Is(err, ErrAuthExpired) {
		t.Error("expected errors.Is(err, ErrAuthExpired) to be true")
	}
	msg := err.Error()
	if !strings.Contains(msg, "http://localhost:38917/auth") {
		t.Errorf("expected auth server URL in error message, got: %s", msg)
	}
	// The ?account= query parameter must be present so the user gets a one-click URL.
	if !strings.Contains(msg, "?account=") {
		t.Errorf("expected '?account=' query param in error message, got: %s", msg)
	}
	if !strings.Contains(msg, email) {
		t.Errorf("expected account email %q in error message, got: %s", email, msg)
	}
	if !strings.Contains(msg, "no MCP server restart") {
		t.Errorf("expected 'no MCP server restart' in error message, got: %s", msg)
	}
	// Original error must be preserved in the chain (not in Error() string, but via errors.Is).
	if !errors.Is(err, cause) {
		t.Error("expected original cause error to be preserved in the error chain")
	}
	// Raw oauth2 error text must NOT appear in the user-facing message.
	if strings.Contains(msg, "oauth2:") {
		t.Errorf("raw oauth2 error text should not appear in user-facing message, got: %s", msg)
	}
}

func TestGetClientForEmail_InvalidGrantSurfacesRemediation(t *testing.T) {
	// When the token endpoint returns invalid_grant, GetClientForEmail must return
	// an error that wraps ErrAuthExpired and contains the remediation instruction.
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
	}))
	defer tokenServer.Close()

	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })

	m := &Manager{
		oauthConfig: &oauth2.Config{
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			Endpoint: oauth2.Endpoint{
				TokenURL:  tokenServer.URL,
				AuthStyle: oauth2.AuthStyleInParams,
			},
			Scopes: []string{"openid"},
		},
	}

	email := "expired@example.com"
	expired := &oauth2.Token{
		AccessToken:  "old",
		RefreshToken: "stale-refresh",
		Expiry:       time.Now().Add(-time.Hour),
	}
	if err := m.saveTokenForEmail(email, expired); err != nil {
		t.Fatalf("saving token: %v", err)
	}

	_, err := m.GetClientForEmail(t.Context(), email)
	if err == nil {
		t.Fatal("expected error from invalid_grant response, got nil")
	}
	if !errors.Is(err, ErrAuthExpired) {
		t.Errorf("expected ErrAuthExpired in error chain, got: %v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, email) {
		t.Errorf("expected account email in error message, got: %s", msg)
	}
	if !strings.Contains(msg, "gsuite-mcp auth") {
		t.Errorf("expected 'gsuite-mcp auth' remediation in error message, got: %s", msg)
	}
	if !strings.Contains(msg, "no MCP server restart") {
		t.Errorf("expected 'no MCP server restart' note in error message, got: %s", msg)
	}
	// Raw oauth2 error text must NOT appear in the user-facing message.
	if strings.Contains(msg, "invalid_grant") {
		t.Errorf("raw 'invalid_grant' text should not appear in user-facing message, got: %s", msg)
	}
}

func TestGetClientForEmail_PreRefreshWindowForcesRefresh(t *testing.T) {
	// A token that expires 20 minutes from now is within the 30-min tokenPreRefreshWindow.
	// GetClientForEmail must proactively refresh it — the returned client should carry
	// the new access token, and the mock token endpoint must have been called exactly once.

	var refreshCount int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCount, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"refreshed-access","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()

	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })

	m := &Manager{
		oauthConfig: &oauth2.Config{
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			Endpoint: oauth2.Endpoint{
				TokenURL:  tokenServer.URL,
				AuthStyle: oauth2.AuthStyleInParams,
			},
			Scopes: []string{"openid"},
		},
	}

	email := "prerefresh@example.com"

	// Write a token that expires in 20 minutes — within the 30-min window.
	nearExpiry := &oauth2.Token{
		AccessToken:  "soon-expiring-access",
		RefreshToken: "refresh-token",
		Expiry:       time.Now().Add(20 * time.Minute),
	}
	if err := m.saveTokenForEmail(email, nearExpiry); err != nil {
		t.Fatalf("initial save: %v", err)
	}

	client, err := m.GetClientForEmail(t.Context(), email)
	if err != nil {
		t.Fatalf("GetClientForEmail error: %v", err)
	}
	if client == nil {
		t.Fatal("expected non-nil client")
	}

	// Must have triggered exactly one proactive refresh.
	got := atomic.LoadInt32(&refreshCount)
	if got != 1 {
		t.Errorf("expected 1 proactive refresh for token expiring in 20min (within %s window), got %d", tokenPreRefreshWindow, got)
	}
}

func TestGetClientForEmail_ConcurrentCallsOnlyRefreshOnce(t *testing.T) {
	// N goroutines calling GetClientForEmail for the same email with an expired token
	// should result in exactly 1 refresh request reaching the token endpoint.
	// The per-email cachedTokenSource mutex serialises concurrent refresh calls.

	const goroutines = 10

	// refreshCount tracks how many times the mock token endpoint is called.
	var refreshCount int32
	// Serve a token endpoint that counts invocations.
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&refreshCount, 1)
		w.Header().Set("Content-Type", "application/json")
		// Return a fresh token valid for 1 hour.
		fmt.Fprintf(w, `{"access_token":"fresh-access","token_type":"Bearer","expires_in":3600}`)
	}))
	defer tokenServer.Close()

	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })

	m := &Manager{
		oauthConfig: &oauth2.Config{
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			Endpoint: oauth2.Endpoint{
				TokenURL:  tokenServer.URL,
				AuthStyle: oauth2.AuthStyleInParams,
			},
			Scopes: []string{"openid"},
		},
	}

	email := "concurrent@example.com"

	// Write a credential with an expired token so GetClientForEmail will refresh.
	expired := &oauth2.Token{
		AccessToken:  "old-access",
		RefreshToken: "refresh-token",
		Expiry:       time.Now().Add(-time.Hour), // already expired
	}
	if err := m.saveTokenForEmail(email, expired); err != nil {
		t.Fatalf("initial save failed: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(goroutines)
	errs := make([]error, goroutines)

	for i := range goroutines {
		go func(idx int) {
			defer wg.Done()
			ctx := t.Context()
			_, err := m.GetClientForEmail(ctx, email)
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: GetClientForEmail error: %v", i, err)
		}
	}

	// The per-email mutex means only the first goroutine issues a refresh; the rest
	// receive the already-refreshed token from the cached source. The count MUST be
	// exactly 1 — if it is > 1 the cache is not serialising correctly.
	got := atomic.LoadInt32(&refreshCount)
	if got != 1 {
		t.Errorf("expected exactly 1 refresh request to token endpoint, got %d", got)
	}
}

func TestSaveTokenForEmail_CorruptExistingFileReturnsError(t *testing.T) {
	// When the existing credential file is corrupt (malformed JSON) and the caller
	// supplies an empty refresh_token, saveTokenForEmail must return an error and
	// leave the original file unchanged. Silently overwriting would zero the
	// refresh_token — the exact failure mode fixed in #149/#150.
	dir := t.TempDir()
	m := newTestManager(t, dir)

	email := "corrupt@example.com"

	// Write a credential file with malformed JSON directly.
	credDir := config.CredentialsDir()
	if err := os.MkdirAll(credDir, 0700); err != nil {
		t.Fatalf("creating credentials dir: %v", err)
	}
	credPath := filepath.Join(credDir, email+".json")
	originalContent := []byte("{ this is NOT valid json }")
	if err := os.WriteFile(credPath, originalContent, 0600); err != nil {
		t.Fatalf("writing corrupt credential file: %v", err)
	}

	// Attempt to save a token with an empty refresh_token.
	token := &oauth2.Token{
		AccessToken:  "new-access",
		RefreshToken: "", // empty — triggers load of existing
		Expiry:       time.Now().Add(time.Hour),
	}

	err := m.saveTokenForEmail(email, token)
	if err == nil {
		t.Fatal("expected saveTokenForEmail to return an error for corrupt credential file, got nil")
	}

	// Original file must be unchanged.
	content, readErr := os.ReadFile(credPath)
	if readErr != nil {
		t.Fatalf("reading credential file after failed save: %v", readErr)
	}
	if string(content) != string(originalContent) {
		t.Errorf("credential file was modified despite load error: got %q, want %q", string(content), string(originalContent))
	}
}

func TestSaveTokenForEmail_CredentialFilePermissions(t *testing.T) {
	// Credential files must be 0600 — no group/world read.
	dir := t.TempDir()
	m := newTestManager(t, dir)

	email := "perm@example.com"
	token := &oauth2.Token{
		AccessToken:  "refresh",
		RefreshToken: "refresh",
		Expiry:       time.Now().Add(time.Hour),
	}
	if err := m.saveTokenForEmail(email, token); err != nil {
		t.Fatalf("save failed: %v", err)
	}

	path := filepath.Join(config.CredentialsDir(), email+".json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}
	// Hardcode the expected mode rather than referencing credentialFileMode: if the
	// constant were changed from 0o600 to a less restrictive value, comparing against
	// the constant itself would make this test vacuously pass (both sides move together).
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("expected file mode 0600, got %04o", perm)
	}
}

// === GSUITE_OAUTH_TOKEN_CMD hook tests ===

func TestLoadTokenViaCmd_SuppliesRefreshToken(t *testing.T) {
	// When GSUITE_OAUTH_TOKEN_CMD is set, loadTokenForEmail must execute the command
	// with the account email as the argument and use its stdout as the refresh token.
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() {
		config.SetConfigDir("")
		os.Unsetenv(oauthTokenCmdEnv)
	})

	email := "cmd@example.com"
	wantToken := "refresh-from-command"

	// Write a shell script that verifies it received the email as $1 and prints the token.
	// This validates both that stdout is used as the refresh token AND that the account
	// email is correctly passed as the first argument (per the GSUITE_OAUTH_TOKEN_CMD contract).
	scriptPath := filepath.Join(dir, "get-token.sh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"" + email + "\" ]; then\n" +
		"  echo " + wantToken + "\n" +
		"else\n" +
		"  echo \"unexpected account: $1\" >&2\n" +
		"  exit 2\n" +
		"fi\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0700); err != nil {
		t.Fatalf("writing test script: %v", err)
	}

	t.Setenv(oauthTokenCmdEnv, scriptPath)

	token, err := loadTokenForEmail(email)
	if err != nil {
		t.Fatalf("loadTokenForEmail with cmd hook failed: %v", err)
	}
	if token.RefreshToken != wantToken {
		t.Errorf("expected refresh token %q from command, got %q", wantToken, token.RefreshToken)
	}
}

func TestLoadTokenViaCmd_NonZeroExitReturnsError(t *testing.T) {
	// A non-zero exit from GSUITE_OAUTH_TOKEN_CMD must return a clear error
	// (not a silent failure / swallowed error).
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() {
		config.SetConfigDir("")
		os.Unsetenv(oauthTokenCmdEnv)
	})

	email := "fail@example.com"
	t.Setenv(oauthTokenCmdEnv, "false") // 'false' always exits 1

	_, err := loadTokenForEmail(email)
	if err == nil {
		t.Fatal("expected error from non-zero exit command, got nil")
	}
	if !strings.Contains(err.Error(), "GSUITE_OAUTH_TOKEN_CMD") {
		t.Errorf("expected GSUITE_OAUTH_TOKEN_CMD in error message, got: %v", err)
	}
}

func TestLoadTokenViaCmd_EmptyOutputReturnsError(t *testing.T) {
	// A command that exits 0 but prints nothing must return a clear error.
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() {
		config.SetConfigDir("")
		os.Unsetenv(oauthTokenCmdEnv)
	})

	email := "empty@example.com"
	t.Setenv(oauthTokenCmdEnv, "true") // 'true' exits 0 and prints nothing

	_, err := loadTokenForEmail(email)
	if err == nil {
		t.Fatal("expected error from empty-output command, got nil")
	}
	if !strings.Contains(err.Error(), "no output") {
		t.Errorf("expected 'no output' in error message, got: %v", err)
	}
}

func TestLoadTokenForEmail_UnsetCmd_ReadsLocalFile(t *testing.T) {
	// When GSUITE_OAUTH_TOKEN_CMD is not set, loadTokenForEmail must read from
	// the local JSON credential file (unchanged default behaviour).
	dir := t.TempDir()
	m := newTestManager(t, dir)

	email := "local@example.com"
	wantRefresh := "local-refresh-token"

	initial := &oauth2.Token{
		AccessToken:  "access",
		RefreshToken: wantRefresh,
		Expiry:       time.Now().Add(time.Hour),
	}
	if err := m.saveTokenForEmail(email, initial); err != nil {
		t.Fatalf("saving token: %v", err)
	}

	// Ensure env var is not set.
	os.Unsetenv(oauthTokenCmdEnv)

	token, err := loadTokenForEmail(email)
	if err != nil {
		t.Fatalf("loadTokenForEmail without cmd: %v", err)
	}
	if token.RefreshToken != wantRefresh {
		t.Errorf("expected refresh token %q from local file, got %q", wantRefresh, token.RefreshToken)
	}
}

// Using the returned client must not erase the cached token's pre-refresh window.
func TestGetClientForEmail_PreRefreshSurvivesReturnedClientUse(t *testing.T) {
	var refreshCount int32
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&refreshCount, 1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"access-%d","token_type":"Bearer","expires_in":1200}`, n) // 20m: inside window
	}))
	defer tokenServer.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer api.Close()

	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })
	m := &Manager{oauthConfig: &oauth2.Config{
		ClientID:     "test-client",
		ClientSecret: "test-secret",
		Endpoint:     oauth2.Endpoint{TokenURL: tokenServer.URL, AuthStyle: oauth2.AuthStyleInParams},
		Scopes:       []string{"openid"},
	}}
	email := "survive@example.com"
	if err := m.saveTokenForEmail(email, &oauth2.Token{AccessToken: "old", RefreshToken: "r", Expiry: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	client, err := m.GetClientForEmail(t.Context(), email)
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	resp, err := client.Get(api.URL)
	if err != nil {
		t.Fatalf("request through returned client: %v", err)
	}
	resp.Body.Close()

	if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
		t.Fatalf("second call: %v", err)
	}
	// Call 1: initial refresh. Call 2: the request through the client sees the
	// 20m token inside the window. Call 3: the second GetClientForEmail must still
	// pre-refresh; without the token copy the client erased the window (2 calls).
	if got := atomic.LoadInt32(&refreshCount); got != 3 {
		t.Errorf("token endpoint calls = %d, want 3 (pre-refresh must survive client use)", got)
	}
}

func TestOptionalFeatureScopeConstants(t *testing.T) {
	wantChat := []string{
		"https://www.googleapis.com/auth/chat.spaces.readonly",
		"https://www.googleapis.com/auth/chat.spaces.create",
		"https://www.googleapis.com/auth/chat.messages.readonly",
		"https://www.googleapis.com/auth/chat.messages.create",
		"https://www.googleapis.com/auth/chat.messages.reactions",
		"https://www.googleapis.com/auth/chat.memberships.readonly",
	}
	if !slices.Equal(ChatScopes, wantChat) {
		t.Fatalf("ChatScopes = %#v", ChatScopes)
	}
	wantMeet := []string{"https://www.googleapis.com/auth/meetings.space.readonly"}
	if !slices.Equal(MeetScopes, wantMeet) {
		t.Fatalf("MeetScopes = %#v", MeetScopes)
	}
	wantActivity := []string{"https://www.googleapis.com/auth/drive.activity.readonly"}
	if !slices.Equal(DriveActivityScopes, wantActivity) {
		t.Fatalf("DriveActivityScopes = %#v", DriveActivityScopes)
	}
	wantScript := []string{
		"https://www.googleapis.com/auth/script.projects",
		"https://www.googleapis.com/auth/script.processes",
	}
	if !slices.Equal(AppsScriptScopes, wantScript) {
		t.Fatalf("AppsScriptScopes = %#v", AppsScriptScopes)
	}
	wantAnalytics := []string{"https://www.googleapis.com/auth/analytics.readonly"}
	if ScopeAnalyticsReadonly != wantAnalytics[0] {
		t.Fatalf("ScopeAnalyticsReadonly = %q, want %q", ScopeAnalyticsReadonly, wantAnalytics[0])
	}
	if !slices.Equal(AnalyticsScopes, wantAnalytics) {
		t.Fatalf("AnalyticsScopes = %#v", AnalyticsScopes)
	}
	if !slices.Equal(ScopesByService["chat"], ChatScopes) ||
		!slices.Equal(ScopesByService["meet"], MeetScopes) ||
		!slices.Equal(ScopesByService["driveactivity"], DriveActivityScopes) ||
		!slices.Equal(ScopesByService["appsscript"], AppsScriptScopes) ||
		!slices.Equal(ScopesByService["analytics"], AnalyticsScopes) {
		t.Fatal("ScopesByService opt-in entries drifted from the consent slices")
	}
}

func TestScopesForConfig(t *testing.T) {
	before := slices.Clone(DefaultScopes)

	got := ScopesForConfig(config.Config{})
	if !slices.Equal(got, DefaultScopes) {
		t.Fatalf("empty config produced %d scopes, want %d", len(got), len(DefaultScopes))
	}
	got[0] = "mutated"
	if !slices.Equal(DefaultScopes, before) {
		t.Fatal("ScopesForConfig aliased DefaultScopes")
	}

	off := ScopesForConfig(config.Config{Features: &config.Features{}})
	if !slices.Equal(off, DefaultScopes) {
		t.Fatal("explicit false features changed the consent set")
	}
	for _, scope := range slices.Concat(ChatScopes, MeetScopes, DriveActivityScopes, AppsScriptScopes, AnalyticsScopes) {
		if slices.Contains(DefaultScopes, scope) {
			t.Errorf("DefaultScopes includes opt-in scope %s", scope)
		}
	}
	if !slices.Contains(DefaultScopes, searchconsole.WebmastersScope) {
		t.Fatal("DefaultScopes missing Search Console webmasters scope")
	}
	if slices.Contains(DefaultScopes, searchconsole.WebmastersReadonlyScope) {
		t.Fatal("DefaultScopes requested webmasters.readonly")
	}

	chatOnly := ScopesForConfig(config.Config{Features: &config.Features{Chat: true}})
	if !slices.Equal(chatOnly[:len(DefaultScopes)], DefaultScopes) {
		t.Fatal("chat consent prefix is not DefaultScopes")
	}
	if !slices.Equal(chatOnly[len(DefaultScopes):], ChatScopes) {
		t.Fatalf("chat consent suffix = %#v", chatOnly[len(DefaultScopes):])
	}
	if slices.Contains(chatOnly, MeetScopes[0]) || slices.Contains(chatOnly, DriveActivityScopes[0]) || slices.Contains(chatOnly, AppsScriptScopes[0]) {
		t.Fatal("chat flag pulled in an unrelated opt-in scope")
	}

	scriptOnly := ScopesForConfig(config.Config{Features: &config.Features{AppsScript: true}})
	if !slices.Equal(scriptOnly[:len(DefaultScopes)], DefaultScopes) {
		t.Fatal("apps script consent prefix is not DefaultScopes")
	}
	if !slices.Equal(scriptOnly[len(DefaultScopes):], AppsScriptScopes) {
		t.Fatalf("apps script consent suffix = %#v", scriptOnly[len(DefaultScopes):])
	}
	if slices.Contains(scriptOnly, ChatScopes[0]) || slices.Contains(scriptOnly, MeetScopes[0]) || slices.Contains(scriptOnly, DriveActivityScopes[0]) || slices.Contains(scriptOnly, AnalyticsScopes[0]) {
		t.Fatal("apps script flag pulled in an unrelated opt-in scope")
	}

	analyticsOnly := ScopesForConfig(config.Config{Features: &config.Features{Analytics: true}})
	if !slices.Equal(analyticsOnly[:len(DefaultScopes)], DefaultScopes) {
		t.Fatal("analytics consent prefix is not DefaultScopes")
	}
	if !slices.Equal(analyticsOnly[len(DefaultScopes):], AnalyticsScopes) {
		t.Fatalf("analytics consent suffix = %#v", analyticsOnly[len(DefaultScopes):])
	}
	if slices.Contains(analyticsOnly, ChatScopes[0]) || slices.Contains(analyticsOnly, MeetScopes[0]) || slices.Contains(analyticsOnly, DriveActivityScopes[0]) || slices.Contains(analyticsOnly, AppsScriptScopes[0]) {
		t.Fatal("analytics flag pulled in an unrelated opt-in scope")
	}

	allFeatures := config.Config{Features: &config.Features{Chat: true, Meet: true, DriveActivity: true}}
	all := ScopesForConfig(allFeatures)
	want := slices.Concat(DefaultScopes, ChatScopes, MeetScopes, DriveActivityScopes)
	if !slices.Equal(all, want) {
		t.Fatalf("ScopesForConfig = %#v, want %#v", all, want)
	}
	if slices.Contains(all, AppsScriptScopes[0]) || slices.Contains(all, AnalyticsScopes[0]) {
		t.Fatal("apps script or analytics scope included while disabled")
	}
	allFiveCfg := config.Config{Features: &config.Features{Chat: true, Meet: true, DriveActivity: true, AppsScript: true, Analytics: true}}
	allFive := ScopesForConfig(allFiveCfg)
	wantFive := slices.Concat(DefaultScopes, ChatScopes, MeetScopes, DriveActivityScopes, AppsScriptScopes, AnalyticsScopes)
	if !slices.Equal(allFive, wantFive) {
		t.Fatalf("ScopesForConfig with all five opt-in flags = %#v, want %#v", allFive, wantFive)
	}
	missing := MissingScopesForConfig(slices.Clone(DefaultScopes), allFeatures)
	if !slices.Equal(missing, OptionalScopes(allFeatures)) {
		t.Fatalf("missing opt-in scopes = %#v", missing)
	}
	if extra := MissingScopes(slices.Clone(DefaultScopes)); len(extra) != 0 {
		t.Fatalf("DefaultScopes reported missing %#v", extra)
	}
	if got := MissingOptionalScopes(nil, allFeatures); got != nil {
		t.Fatalf("unrecorded scopes = %#v, want nil", got)
	}
}

func TestLogMissingGrantedScopesIncludesEnabledFeatureScopes(t *testing.T) {
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"features":{"chat":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	const account = "optin@example.com"
	t.Cleanup(func() { loggedMissingScopes.Delete(account) })
	loggedMissingScopes.Delete(account)

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	logMissingGrantedScopes(account, slices.Clone(DefaultScopes), ScopeProvenanceGranted)
	logged := buf.String()
	if !strings.Contains(logged, ChatScopes[0]) {
		t.Fatalf("log omitted enabled chat scope: %s", logged)
	}
	if strings.Contains(logged, MeetScopes[0]) || strings.Contains(logged, DriveActivityScopes[0]) || strings.Contains(logged, AppsScriptScopes[0]) || strings.Contains(logged, AnalyticsScopes[0]) {
		t.Fatalf("log included a feature that is off: %s", logged)
	}
	if !strings.Contains(logged, "gsuite-mcp auth "+account) {
		t.Fatalf("log omitted re-auth command: %s", logged)
	}
}

func TestLoadOAuthConfigUsesFeatureFlags(t *testing.T) {
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })
	secret := []byte(`{"installed":{"client_id":"test-client","client_secret":"test-secret","auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token","redirect_uris":["http://localhost"]}}`)
	if err := os.WriteFile(filepath.Join(dir, "client_secret.json"), secret, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := loadOAuthConfig()
	if err != nil {
		t.Fatalf("load without config.json: %v", err)
	}
	if !slices.Equal(cfg.Scopes, DefaultScopes) {
		t.Fatalf("default consent = %#v", cfg.Scopes)
	}

	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"features":{"meet":true,"drive_activity":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadOAuthConfig()
	if err != nil {
		t.Fatalf("load with features: %v", err)
	}
	want := ScopesForConfig(config.Config{Features: &config.Features{Meet: true, DriveActivity: true}})
	if !slices.Equal(cfg.Scopes, want) {
		t.Fatalf("consent = %#v, want %#v", cfg.Scopes, want)
	}

	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOAuthConfig(); err == nil {
		t.Fatal("invalid config.json was ignored")
	}
}

func TestScopesForAccountAndServices(t *testing.T) {
	for _, svc := range config.KnownServices() {
		if _, ok := ScopesByService[svc]; !ok {
			t.Errorf("ScopesByService missing service %q", svc)
		}
	}
	if _, ok := ScopesByService["identity"]; !ok {
		t.Error("ScopesByService missing identity")
	}

	unrestricted, err := ScopesForAccount(config.Config{}, "alice@example.com")
	if err != nil {
		t.Fatalf("ScopesForAccount unrestricted: %v", err)
	}
	if !slices.Equal(unrestricted, DefaultScopes) {
		t.Fatalf("unrestricted scopes = %#v, want %#v", unrestricted, DefaultScopes)
	}
	if slices.Contains(unrestricted, ScopeGmailSettingsSharing) {
		t.Fatal("unrestricted interactive scopes must exclude gmail.settings.sharing")
	}

	withFeaturesCfg := config.Config{
		Features: &config.Features{Chat: true, AppsScript: true},
	}
	withFeatures, err := ScopesForAccount(withFeaturesCfg, "alice@example.com")
	if err != nil {
		t.Fatalf("ScopesForAccount withFeatures: %v", err)
	}
	if want := ScopesForConfig(withFeaturesCfg); !slices.Equal(withFeatures, want) {
		t.Fatalf("ScopesForAccount(withFeatures) = %#v, want %#v", withFeatures, want)
	}

	restrictedCfg := config.Config{
		Features: &config.Features{Chat: true, AppsScript: true},
		Accounts: map[string]config.AccountProfile{
			"student@university.example": {
				Services: []string{"calendar", "tasks"},
			},
			"team@workspace.example": {
				ExcludeServices: []string{"gmail", "chat"},
			},
		},
	}

	studentScopes, err := ScopesForAccount(restrictedCfg, "Student@University.Example")
	if err != nil {
		t.Fatalf("ScopesForAccount student: %v", err)
	}
	wantStudent := []string{
		"openid",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/calendar.events",
		"https://www.googleapis.com/auth/tasks",
	}
	if !slices.Equal(studentScopes, wantStudent) {
		t.Fatalf("student scopes = %#v, want %#v", studentScopes, wantStudent)
	}
	if opt := OptionalScopesForAccount(restrictedCfg, "student@university.example"); len(opt) != 0 {
		t.Fatalf("OptionalScopesForAccount(student) = %#v, want empty", opt)
	}

	teamScopes, err := ScopesForAccount(restrictedCfg, "team@workspace.example")
	if err != nil {
		t.Fatalf("ScopesForAccount team: %v", err)
	}
	if slices.Contains(teamScopes, gmailModifyScope) || slices.Contains(teamScopes, ChatScopes[0]) {
		t.Fatalf("excluded gmail/chat scopes remained: %#v", teamScopes)
	}
	if !slices.Contains(teamScopes, AppsScriptScopes[0]) || !slices.Contains(teamScopes, "https://www.googleapis.com/auth/calendar") {
		t.Fatalf("expected non-excluded default and feature scopes in %#v", teamScopes)
	}
}

func TestLogMissingGrantedScopesForAccount_SkipsBlockedAndRespectsSubset(t *testing.T) {
	dir := t.TempDir()
	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}

	cfgJSON := `{
  "features": {"apps_script": true},
  "accounts": {
    "student@university.example": {"status": "blocked", "reason": "Error 400: admin_policy_enforced"},
    "disabled@example.com": {"status": "disabled", "reason": "offboarded"},
    "calonly@example.com": {"services": ["calendar", "tasks"]}
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	writeCred := func(email string, scopes []string) {
		t.Helper()
		loggedMissingScopes.Delete(email)
		t.Cleanup(func() { loggedMissingScopes.Delete(email) })
		data, err := json.Marshal(map[string]any{
			"token":            "access-tok",
			"refresh_token":    "refresh-tok",
			"token_uri":        "https://oauth2.googleapis.com/token",
			"client_id":        "client-id",
			"client_secret":    "client-secret",
			"scopes":           scopes,
			"scope_provenance": ScopeProvenanceGranted,
			"expiry":           time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config.CredentialPathForEmail(email), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeCred("student@university.example", []string{"openid"})
	writeCred("disabled@example.com", []string{"openid"})
	writeCred("calonly@example.com", []string{
		"openid",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/calendar.events",
		"https://www.googleapis.com/auth/tasks",
	})
	writeCred("incomplete@example.com", []string{"openid"})

	var buf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	LogMissingScopesForActiveAccounts()
	LogMissingScopesForStoredAccounts()

	logged := buf.String()
	for _, suppressed := range []string{"student@university.example", "disabled@example.com", "calonly@example.com"} {
		if strings.Contains(logged, suppressed) {
			t.Fatalf("expected zero warnings for %s, got log:\n%s", suppressed, logged)
		}
	}
	if !strings.Contains(logged, `account="incomplete@example.com"`) || !strings.Contains(logged, "missing_scopes=") {
		t.Fatalf("expected missing_scopes warning for incomplete@example.com, got log:\n%s", logged)
	}
}

func TestFailFastPolicyChecksWithoutRefreshOrBrowser(t *testing.T) {
	dir := t.TempDir()
	var refreshCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"fresh-access","token_type":"Bearer","expires_in":3600}`)
	}))
	defer srv.Close()

	config.SetConfigDir(dir)
	t.Cleanup(func() { config.SetConfigDir("") })
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}

	m := &Manager{
		oauthConfig: &oauth2.Config{
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			Endpoint: oauth2.Endpoint{
				TokenURL: srv.URL,
			},
			Scopes: []string{"openid"},
		},
	}

	cfgJSON := `{
  "accounts": {
    "student@university.example": {"status": "blocked", "reason": "Error 400: admin_policy_enforced"},
    "nobrowsertoken@university.example": {"status": "blocked", "reason": "policy"},
    "retired@example.com": {"status": "disabled", "reason": "archived"},
    "cal@example.com": {"services": ["calendar", "tasks"]}
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	expiredTok := (&oauth2.Token{
		AccessToken:  "old-access",
		RefreshToken: "refresh-token",
		Expiry:       time.Now().Add(-time.Hour),
	}).WithExtra(map[string]any{"scope": "openid"})
	for _, email := range []string{"student@university.example", "retired@example.com", "cal@example.com"} {
		if err := m.saveTokenForEmail(email, expiredTok); err != nil {
			t.Fatalf("saveTokenForEmail(%s): %v", email, err)
		}
	}

	if _, err := m.GetClientForEmail(t.Context(), "student@university.example"); !errors.Is(err, ErrAccountBlocked) || !strings.Contains(err.Error(), "admin_policy_enforced") {
		t.Fatalf("GetClientForEmail(blocked) = %v, want ErrAccountBlocked with reason", err)
	}
	if _, err := m.GetClientOrAuthenticate(t.Context(), "student@university.example", false); !errors.Is(err, ErrAccountBlocked) {
		t.Fatalf("GetClientOrAuthenticate(blocked) = %v, want ErrAccountBlocked", err)
	}
	if _, err := m.GetClientOrAuthenticate(t.Context(), "nobrowsertoken@university.example", true); !errors.Is(err, ErrAccountBlocked) {
		t.Fatalf("GetClientOrAuthenticate(blocked without cred, interactive) = %v, want ErrAccountBlocked without launching OAuth", err)
	}
	if _, err := m.GetClientForEmail(t.Context(), "retired@example.com"); !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("GetClientForEmail(disabled) = %v, want ErrAccountDisabled", err)
	}
	if _, err := m.GetClientForService(t.Context(), "cal@example.com", "gmail"); !errors.Is(err, ErrServiceNotEnabledForAccount) || !strings.Contains(err.Error(), "calendar, tasks") {
		t.Fatalf("GetClientForService(disallowed gmail) = %v, want ErrServiceNotEnabledForAccount", err)
	}
	if _, err := m.GetClientOrAuthenticateForServices(t.Context(), "cal@example.com", []string{"drive"}, false); !errors.Is(err, ErrServiceNotEnabledForAccount) {
		t.Fatalf("GetClientOrAuthenticateForServices(disallowed drive) = %v, want ErrServiceNotEnabledForAccount", err)
	}

	if got := refreshCalls.Load(); got != 0 {
		t.Fatalf("refreshCalls = %d after blocked/disabled/disallowed checks, want 0", got)
	}

	// Allowed service succeeds and refreshes cleanly.
	if _, err := m.GetClientForService(t.Context(), "cal@example.com", "calendar"); err != nil {
		t.Fatalf("GetClientForService(allowed calendar) unexpected error: %v", err)
	}
	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("refreshCalls = %d after allowed service check, want 1", got)
	}
}

func TestGetClientOrAuthenticateDefaultSkipsBlockedAndReportsWhenAllUnavailable(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	if err := config.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}

	tok := (&oauth2.Token{
		AccessToken:  "valid-access",
		RefreshToken: "refresh-token",
		Expiry:       time.Now().Add(time.Hour),
	}).WithExtra(map[string]any{"scope": "openid"})
	if err := m.saveTokenForEmail("student@university.example", tok); err != nil {
		t.Fatal(err)
	}

	cfgJSON := `{"accounts":{"student@university.example":{"status":"blocked","reason":"admin_policy_enforced"}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := m.GetClientOrAuthenticate(t.Context(), "", false); !errors.Is(err, ErrAccountBlocked) || !strings.Contains(err.Error(), "admin_policy_enforced") {
		t.Fatalf("GetClientOrAuthenticate(default, all blocked) = %v, want ErrAccountBlocked", err)
	}
}

func TestSaveTokenForEmailWithScopes_FallbackPreservesRequestedScopes(t *testing.T) {
	dir := t.TempDir()
	m := newTestManager(t, dir)
	requested := []string{
		"openid",
		"https://www.googleapis.com/auth/userinfo.email",
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/tasks",
	}

	tok := &oauth2.Token{
		AccessToken:  "access-tok",
		RefreshToken: "refresh-tok",
		Expiry:       time.Now().Add(time.Hour),
	}
	saved, err := m.storeConsentedAccountWithScopes("student@university.example", "student@university.example", tok, requested)
	if err != nil {
		t.Fatalf("storeConsentedAccountWithScopes: %v", err)
	}
	if saved != "student@university.example" {
		t.Fatalf("saved = %q", saved)
	}
	stored, err := loadTokenFromFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(stored.Scopes, requested) {
		t.Fatalf("stored.Scopes = %#v, want %#v", stored.Scopes, requested)
	}
	if stored.ScopeProvenance != ScopeProvenanceRequestedAssumed {
		t.Fatalf("ScopeProvenance = %q, want %q", stored.ScopeProvenance, ScopeProvenanceRequestedAssumed)
	}
}

func TestAnalyticsScopePerAccount(t *testing.T) {
	cfg := config.Config{
		Features: &config.Features{Analytics: false},
		Accounts: map[string]config.AccountProfile{
			"analyst@example.com": {Services: []string{"analytics"}},
			"regular@example.com": {Services: []string{"calendar"}},
		},
	}

	if got := OptionalScopesForAccount(cfg, "analyst@example.com"); !slices.Equal(got, AnalyticsScopes) {
		t.Fatalf("OptionalScopesForAccount(analyst) = %#v, want %#v", got, AnalyticsScopes)
	}
	if missing := MissingScopesForAccount(slices.Clone(DefaultScopes), cfg, "analyst@example.com"); !slices.Equal(missing, AnalyticsScopes) {
		t.Fatalf("MissingScopesForAccount(analyst) = %#v, want %#v", missing, AnalyticsScopes)
	}
	if got := OptionalScopesForAccount(cfg, "regular@example.com"); len(got) != 0 {
		t.Fatalf("OptionalScopesForAccount(regular) = %#v, want empty", got)
	}
	if got := OptionalScopesForAccount(cfg, "unlisted@example.com"); len(got) != 0 {
		t.Fatalf("OptionalScopesForAccount(unlisted) = %#v, want empty", got)
	}
}
