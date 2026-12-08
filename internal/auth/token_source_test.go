package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

// newRefreshManager returns a Manager whose token endpoint is handler, plus a
// counter of token-endpoint requests.
func newRefreshManager(t *testing.T, handler func(n int32, w http.ResponseWriter)) (*Manager, *int32) {
	t.Helper()
	var count int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler(atomic.AddInt32(&count, 1), w)
	}))
	t.Cleanup(srv.Close)

	config.SetConfigDir(t.TempDir())
	t.Cleanup(func() { config.SetConfigDir("") })

	return &Manager{
		oauthConfig: &oauth2.Config{
			ClientID:     "test-client",
			ClientSecret: "test-secret",
			Endpoint:     oauth2.Endpoint{TokenURL: srv.URL, AuthStyle: oauth2.AuthStyleInParams},
			Scopes:       []string{"openid"},
		},
	}, &count
}

func writeAccessToken(w http.ResponseWriter, access string, expiresIn int) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":%d}`, access, expiresIn)
}

func seedToken(t *testing.T, m *Manager, email, access string, expiry time.Time) {
	t.Helper()
	if err := m.saveTokenForEmail(email, &oauth2.Token{AccessToken: access, RefreshToken: "refresh-token", Expiry: expiry}); err != nil {
		t.Fatalf("seeding token: %v", err)
	}
}

func hasCachedSource(m *Manager, email string) bool {
	_, ok := m.sources.Load(email)
	return ok
}

// A cached source must not be bound to the request context that created it.
// The refreshed token expires inside the pre-refresh window, so the second
// call (after the first request context is cancelled) must refresh again.
func TestGetClientForEmail_RefreshSurvivesCanceledRequestContext(t *testing.T) {
	m, count := newRefreshManager(t, func(n int32, w http.ResponseWriter) {
		writeAccessToken(w, fmt.Sprintf("access-%d", n), 600)
	})
	email := "ctx@example.com"
	seedToken(t, m, email, "old", time.Now().Add(-time.Hour))

	ctx1, cancel1 := context.WithCancel(context.Background())
	if _, err := m.GetClientForEmail(ctx1, email); err != nil {
		t.Fatalf("first call: %v", err)
	}
	cancel1()

	if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
		t.Fatalf("second call after first request context cancelled: %v", err)
	}
	if got := atomic.LoadInt32(count); got != 2 {
		t.Errorf("token endpoint calls = %d, want 2", got)
	}
	if !hasCachedSource(m, email) {
		t.Error("cached source evicted by a successful refresh persist")
	}
	disk, err := loadTokenFromFile(email)
	if err != nil {
		t.Fatalf("loading persisted token: %v", err)
	}
	if disk.Token != "access-2" {
		t.Errorf("persisted access token = %q, want access-2", disk.Token)
	}
}

// The 30-minute pre-refresh window must apply on cache hits, and a token that
// is outside the window must not be refreshed.
func TestGetClientForEmail_PreRefreshAppliesOnCacheHit(t *testing.T) {
	t.Run("inside window refreshes", func(t *testing.T) {
		m, count := newRefreshManager(t, func(n int32, w http.ResponseWriter) {
			writeAccessToken(w, fmt.Sprintf("access-%d", n), 1200) // 20m: inside window
		})
		email := "inside@example.com"
		seedToken(t, m, email, "old", time.Now().Add(-time.Hour))
		for i := range 2 {
			if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
				t.Fatalf("call %d: %v", i, err)
			}
		}
		if got := atomic.LoadInt32(count); got != 2 {
			t.Errorf("token endpoint calls = %d, want 2 (pre-refresh on cache hit)", got)
		}
	})
	t.Run("outside window reuses", func(t *testing.T) {
		m, count := newRefreshManager(t, func(n int32, w http.ResponseWriter) {
			writeAccessToken(w, fmt.Sprintf("access-%d", n), 7200)
		})
		email := "outside@example.com"
		seedToken(t, m, email, "old", time.Now().Add(-time.Hour))
		for i := range 3 {
			if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
				t.Fatalf("call %d: %v", i, err)
			}
		}
		if got := atomic.LoadInt32(count); got != 1 {
			t.Errorf("token endpoint calls = %d, want 1", got)
		}
	})
}

// A transient refresh failure evicts the failed source and the next call recovers.
func TestGetClientForEmail_TransientErrorEvictsAndRecovers(t *testing.T) {
	m, count := newRefreshManager(t, func(n int32, w http.ResponseWriter) {
		if n == 1 {
			http.Error(w, "backend unavailable", http.StatusServiceUnavailable)
			return
		}
		writeAccessToken(w, "recovered", 3600)
	})
	email := "transient@example.com"
	seedToken(t, m, email, "old", time.Now().Add(-time.Hour))

	_, err := m.GetClientForEmail(t.Context(), email)
	if err == nil {
		t.Fatal("expected transient refresh error")
	}
	if errors.Is(err, ErrAuthExpired) {
		t.Errorf("transient error classified as ErrAuthExpired: %v", err)
	}
	if hasCachedSource(m, email) {
		t.Error("failed cached source was not evicted")
	}
	if _, err := m.GetClientForEmail(t.Context(), email); err != nil {
		t.Fatalf("recovery call: %v", err)
	}
	if got := atomic.LoadInt32(count); got != 2 {
		t.Errorf("token endpoint calls = %d, want 2", got)
	}
}

func TestGetClientForEmail_InvalidGrantEvictsCachedSource(t *testing.T) {
	m, _ := newRefreshManager(t, func(n int32, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
	})
	email := "revoked@example.com"
	seedToken(t, m, email, "old", time.Now().Add(-time.Hour))

	_, err := m.GetClientForEmail(t.Context(), email)
	if !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("err = %v, want ErrAuthExpired", err)
	}
	if hasCachedSource(m, email) {
		t.Error("cached source not evicted after invalid_grant")
	}
}

// Saving a new grant must drop the cached source so the new grant is used
// without a restart.
func TestSaveTokenForEmail_InvalidatesCachedSource(t *testing.T) {
	m, _ := newRefreshManager(t, func(n int32, w http.ResponseWriter) {
		t.Errorf("unexpected token endpoint call %d", n)
		http.Error(w, "unexpected", http.StatusInternalServerError)
	})
	email := "grant@example.com"
	seedToken(t, m, email, "grant-one", time.Now().Add(2*time.Hour))

	var gotAuth atomic.Value
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
	}))
	defer api.Close()

	do := func() string {
		client, err := m.GetClientForEmail(t.Context(), email)
		if err != nil {
			t.Fatalf("GetClientForEmail: %v", err)
		}
		resp, err := client.Get(api.URL)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		resp.Body.Close()
		return gotAuth.Load().(string)
	}

	if got := do(); got != "Bearer grant-one" {
		t.Fatalf("first Authorization = %q", got)
	}
	if !hasCachedSource(m, email) {
		t.Fatal("expected cached source after first call")
	}
	seedToken(t, m, email, "grant-two", time.Now().Add(2*time.Hour))
	if hasCachedSource(m, email) {
		t.Fatal("saveTokenForEmail did not evict cached source")
	}
	if got := do(); got != "Bearer grant-two" {
		t.Errorf("Authorization after new grant = %q, want Bearer grant-two", got)
	}
}
