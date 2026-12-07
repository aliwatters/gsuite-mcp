package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// newTestAuthServer creates an AuthServer with a fake oauth2 config for testing.
func newTestAuthServer() *AuthServer {
	mgr := &Manager{
		oauthConfig: &oauth2.Config{
			ClientID:     "test-client-id",
			ClientSecret: "test-client-secret",
			Endpoint: oauth2.Endpoint{
				AuthURL:  "https://accounts.google.com/o/oauth2/auth",
				TokenURL: "https://oauth2.googleapis.com/token",
			},
			Scopes: []string{"openid", "email"},
		},
	}
	return NewAuthServer(mgr, 38917)
}

func TestHandleAuth_RedirectsToGoogle(t *testing.T) {
	s := newTestAuthServer()

	req := httptest.NewRequest(http.MethodGet, "/auth", nil)
	w := httptest.NewRecorder()

	s.handleAuth(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 redirect, got %d", resp.StatusCode)
	}

	location := resp.Header.Get("Location")
	if location == "" {
		t.Fatal("expected Location header")
	}

	u, err := url.Parse(location)
	if err != nil {
		t.Fatalf("invalid redirect URL: %v", err)
	}

	if u.Host != "accounts.google.com" {
		t.Errorf("expected redirect to accounts.google.com, got %s", u.Host)
	}

	state := u.Query().Get("state")
	if state == "" {
		t.Error("expected state parameter in redirect URL")
	}

	// Verify state was stored
	if _, ok := s.states.Load(state); !ok {
		t.Error("state was not stored in map")
	}

	// Should not have login_hint
	if u.Query().Get("login_hint") != "" {
		t.Error("did not expect login_hint without account param")
	}
}

func TestHandleAuth_WithAccountParam(t *testing.T) {
	s := newTestAuthServer()

	req := httptest.NewRequest(http.MethodGet, "/auth?account=user@gmail.com", nil)
	w := httptest.NewRecorder()

	s.handleAuth(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302, got %d", resp.StatusCode)
	}

	location := resp.Header.Get("Location")
	u, err := url.Parse(location)
	if err != nil {
		t.Fatalf("invalid redirect URL: %v", err)
	}

	if hint := u.Query().Get("login_hint"); hint != "user@gmail.com" {
		t.Errorf("expected login_hint=user@gmail.com, got %q", hint)
	}
}

func TestHandleCallback_UnknownState(t *testing.T) {
	s := newTestAuthServer()

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=bogus&code=abc", nil)
	w := httptest.NewRecorder()

	s.handleCallback(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}

	body := w.Body.String()
	if !strings.Contains(body, "Invalid or expired state token") {
		t.Errorf("expected error about invalid state, got: %s", body)
	}
}

func TestHandleCallback_ExpiredState(t *testing.T) {
	s := newTestAuthServer()

	// Store a state that already expired
	s.states.Store("expired-state", pendingState{
		expiresAt: time.Now().Add(-1 * time.Minute),
	})

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=expired-state&code=abc", nil)
	w := httptest.NewRecorder()

	s.handleCallback(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}

	body := w.Body.String()
	if !strings.Contains(body, "expired") {
		t.Errorf("expected error about expiry, got: %s", body)
	}
}

func TestHandleCallback_MissingCode(t *testing.T) {
	s := newTestAuthServer()

	s.states.Store("valid-state", pendingState{
		expiresAt: time.Now().Add(5 * time.Minute),
	})

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=valid-state", nil)
	w := httptest.NewRecorder()

	s.handleCallback(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}

	body := w.Body.String()
	if !strings.Contains(body, "No authorization code") {
		t.Errorf("expected error about missing code, got: %s", body)
	}
}

func newTestAuthServerWithPendingCallback() *AuthServer {
	s := newTestAuthServer()
	s.states.Store("test-state", pendingState{expiresAt: time.Now().Add(time.Minute)})
	return s
}

func TestHandleCallback_CancelledConsentConsumesState(t *testing.T) {
	s := newTestAuthServerWithPendingCallback()
	makeRequest := func() *http.Request {
		return httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&error=access_denied&error_description=User+denied+access", nil)
	}

	w := httptest.NewRecorder()
	s.handleCallback(w, makeRequest())
	if !strings.Contains(w.Body.String(), "Consent Cancelled") {
		t.Fatalf("first response = %s", w.Body.String())
	}

	w = httptest.NewRecorder()
	s.handleCallback(w, makeRequest())
	if !strings.Contains(w.Body.String(), "Invalid or expired state") {
		t.Fatal("refreshing the cancellation page processed a completed attempt again")
	}
}

func TestHandleCallback_GoogleError(t *testing.T) {
	s := newTestAuthServerWithPendingCallback()

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&error=access_denied&error_description=User+denied+access", nil)
	w := httptest.NewRecorder()

	s.handleCallback(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}

	body := w.Body.String()
	if !strings.Contains(body, "User denied access") {
		t.Errorf("expected Google error description, got: %s", body)
	}
	if strings.Contains(body, "Workspace Admin Policy") {
		t.Errorf("cancelled consent was labeled an admin block: %s", body)
	}
}

func TestHandleCallback_AccessDeniedEmptyIsUnclassified(t *testing.T) {
	s := newTestAuthServerWithPendingCallback()

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&error=access_denied&code=authcode-should-not-leak", nil)
	w := httptest.NewRecorder()
	s.handleCallback(w, req)

	body := w.Body.String()
	if w.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Result().StatusCode)
	}
	if strings.Contains(body, "Workspace Admin Policy") {
		t.Errorf("empty description was labeled an admin block: %s", body)
	}
	if !strings.Contains(body, "error=access_denied") || !strings.Contains(body, "not detected automatically") {
		t.Errorf("expected verbatim unclassified denial, got: %s", body)
	}
	if strings.Contains(body, "authcode-should-not-leak") {
		t.Errorf("authorization code leaked into page: %s", body)
	}
}

func TestHandleCallback_TestingAudiencePreservesDescription(t *testing.T) {
	s := newTestAuthServerWithPendingCallback()
	desc := "The app is currently being tested, and can only be accessed by developer-approved testers."
	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&error=access_denied&error_description="+url.QueryEscape(desc), nil)
	w := httptest.NewRecorder()
	s.handleCallback(w, req)

	body := w.Body.String()
	if !strings.Contains(body, "Testing or Audience") || !strings.Contains(body, desc) {
		t.Errorf("expected testing diagnosis with original description, got: %s", body)
	}
	if strings.Contains(body, "Workspace Admin Policy") {
		t.Errorf("testing block was labeled an admin block: %s", body)
	}
}

func TestHandleCallback_PersonalAudience(t *testing.T) {
	s := newTestAuthServerWithPendingCallback()
	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&error=client_user_mismatch", nil)
	w := httptest.NewRecorder()
	s.handleCallback(w, req)
	body := w.Body.String()
	if !strings.Contains(body, "Personal Audience") || !strings.Contains(body, "error=client_user_mismatch") {
		t.Fatalf("expected Personal audience diagnosis and original error, got %s", body)
	}
}

func TestHandleCallback_RedactsClientSecret(t *testing.T) {
	s := newTestAuthServerWithPendingCallback()
	secret := "super-secret-value"
	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=test-state&error=access_denied&error_description="+url.QueryEscape("client_secret="+secret), nil)
	w := httptest.NewRecorder()
	s.handleCallback(w, req)

	body := w.Body.String()
	if strings.Contains(body, secret) {
		t.Fatal("client secret leaked into the callback page")
	}
	if !strings.Contains(body, "client_secret=[redacted]") || !strings.Contains(body, "error=access_denied") {
		t.Fatalf("expected redacted original error, got: %s", body)
	}
}

func TestHandleCallback_MissingState(t *testing.T) {
	s := newTestAuthServer()

	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?code=abc", nil)
	w := httptest.NewRecorder()

	s.handleCallback(w, req)

	resp := w.Result()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}

	body := w.Body.String()
	if !strings.Contains(body, "Missing state") {
		t.Errorf("expected error about missing state, got: %s", body)
	}
}

func TestCleanupExpiredStates(t *testing.T) {
	s := newTestAuthServer()

	// Add an expired state and a valid state
	s.states.Store("expired", pendingState{
		expiresAt: time.Now().Add(-1 * time.Minute),
	})
	s.states.Store("valid", pendingState{
		expiresAt: time.Now().Add(5 * time.Minute),
	})

	// Run cleanup manually (simulate one tick)
	now := time.Now()
	s.states.Range(func(key, value any) bool {
		ps := value.(pendingState)
		if now.After(ps.expiresAt) {
			s.states.Delete(key)
		}
		return true
	})

	// Expired should be gone
	if _, ok := s.states.Load("expired"); ok {
		t.Error("expected expired state to be cleaned up")
	}

	// Valid should remain
	if _, ok := s.states.Load("valid"); !ok {
		t.Error("expected valid state to still exist")
	}
}

func TestHandleCallback_StateUsedOnce(t *testing.T) {
	s := newTestAuthServer()

	s.states.Store("one-time", pendingState{
		expiresAt: time.Now().Add(5 * time.Minute),
	})

	// First call consumes the state (will fail at code exchange, but state is consumed)
	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=one-time&code=fake", nil)
	w := httptest.NewRecorder()
	s.handleCallback(w, req)

	// Second call with same state should fail with invalid state
	req2 := httptest.NewRequest(http.MethodGet, "/oauth2callback?state=one-time&code=fake", nil)
	w2 := httptest.NewRecorder()
	s.handleCallback(w2, req2)

	if w2.Result().StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on reuse, got %d", w2.Result().StatusCode)
	}
	if !strings.Contains(w2.Body.String(), "Invalid or expired state token") {
		t.Error("expected invalid state error on reuse")
	}
}
