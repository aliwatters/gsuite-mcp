package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

const (
	// stateExpiry is how long an OAuth state token remains valid.
	stateExpiry = 5 * time.Minute

	// cleanupInterval is how often expired states are purged.
	cleanupInterval = 1 * time.Minute
)

// pendingState tracks a single in-flight OAuth request.
// scopes is nil when /auth was opened without an account hint; the callback then
// records the manager's global scope list. A hinted account stores the scopes
// actually placed on the consent URL.
type pendingState struct {
	loginHint string
	scopes    []string
	expiresAt time.Time
}

// AuthServer is a persistent HTTP server that provides browser-based re-authentication
// alongside the stdio MCP server. Agents can direct users to /auth to trigger OAuth.
type AuthServer struct {
	manager      *Manager
	port         int
	server       *http.Server
	listener     net.Listener
	states       sync.Map
	stopCleanup  chan struct{}
	shutdownOnce sync.Once
}

// NewAuthServer creates an auth server bound to the given manager and port.
func NewAuthServer(manager *Manager, port int) *AuthServer {
	return &AuthServer{
		manager:     manager,
		port:        port,
		stopCleanup: make(chan struct{}),
	}
}

// Start binds the port and begins serving /auth and /oauth2callback.
// Returns an error if the port cannot be bound.
func (s *AuthServer) Start() error {
	listener, err := net.Listen("tcp", fmt.Sprintf("localhost:%d", s.port))
	if err != nil {
		return fmt.Errorf("binding port %d: %w", s.port, err)
	}
	s.listener = listener

	mux := http.NewServeMux()
	mux.HandleFunc("/auth", s.handleAuth)
	mux.HandleFunc("/oauth2callback", s.handleCallback)

	s.server = &http.Server{Handler: mux}

	go s.server.Serve(listener) //nolint:errcheck // logged by caller; ErrServerClosed expected on shutdown

	go s.cleanupExpiredStates()

	return nil
}

// Shutdown gracefully stops the auth server. Safe to call multiple times.
func (s *AuthServer) Shutdown(ctx context.Context) error {
	s.shutdownOnce.Do(func() { close(s.stopCleanup) })
	if s.server != nil {
		return s.server.Shutdown(ctx)
	}
	return nil
}

// handleAuth generates a CSRF state, stores it, and redirects to Google OAuth.
// A hinted account is refused when it is blocked or disabled, and the consent
// URL requests only that account's scopes.
func (s *AuthServer) handleAuth(w http.ResponseWriter, r *http.Request) {
	loginHint, requestedScopes, err := prepareAuthHint(r.URL.Query().Get("account"))
	if err != nil {
		log.Printf("[oauth] /auth refused account=%q: %v", strings.TrimSpace(r.URL.Query().Get("account")), err)
		sendOAuthError(w, authHintErrorTitle(err), err.Error())
		return
	}

	stateBytes := make([]byte, oauthStateTokenSize)
	if _, err := rand.Read(stateBytes); err != nil {
		log.Printf("[oauth] /auth failed to generate state: %v", err)
		sendOAuthError(w, "Server Error", "Failed to generate security token")
		return
	}
	state := hex.EncodeToString(stateBytes)

	s.states.Store(state, pendingState{
		loginHint: loginHint,
		scopes:    requestedScopes,
		expiresAt: time.Now().Add(stateExpiry),
	})

	oauthCfg := s.oauthConfigWithRedirect()
	if len(requestedScopes) > 0 {
		oauthCfg.Scopes = requestedScopes
	}

	opts := []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline,
		oauth2.ApprovalForce,
	}
	if loginHint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", loginHint))
	}

	authURL := oauthCfg.AuthCodeURL(state, opts...)
	http.Redirect(w, r, authURL, http.StatusFound)
}

// handleCallback validates the state, exchanges the code, saves the token, and renders the result.
func (s *AuthServer) handleCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	state := query.Get("state")
	if state == "" {
		sendOAuthError(w, "Authentication Error", "Missing state parameter")
		return
	}

	// LoadAndDelete ensures each state token is used exactly once
	val, ok := s.states.LoadAndDelete(state)
	if !ok {
		sendOAuthError(w, "Authentication Error", "Invalid or expired state token. Please start again from /auth")
		return
	}

	ps := val.(pendingState)
	if time.Now().After(ps.expiresAt) {
		sendOAuthError(w, "Authentication Error", "This authentication link has expired. Please start again from /auth")
		return
	}

	if errMsg := query.Get("error"); errMsg != "" {
		reportOAuthCallbackError(w, errMsg, query.Get("error_description"))
		return
	}

	code := query.Get("code")
	if code == "" {
		sendOAuthError(w, "Authentication Error", "No authorization code received from Google")
		return
	}

	oauthCfg := s.oauthConfigWithRedirect()

	token, err := oauthCfg.Exchange(r.Context(), code)
	if err != nil {
		sendOAuthError(w, "Authentication Error", fmt.Sprintf("Failed to exchange code: %v", err))
		return
	}

	client := oauthCfg.Client(r.Context(), token)
	email, err := getAuthenticatedEmail(r.Context(), client)
	if err != nil {
		sendOAuthError(w, "Authentication Error", fmt.Sprintf("Failed to get account email: %v", err))
		return
	}

	if err := refuseBlockedOrDisabledConsent(ps.loginHint, email); err != nil {
		log.Printf("[oauth] callback refused account=%s: %v", email, err)
		sendOAuthError(w, "Authentication Error", err.Error())
		return
	}

	var savedAs string
	if len(ps.scopes) == 0 {
		savedAs, err = s.manager.storeConsentedAccount(ps.loginHint, email, token)
	} else {
		savedAs, err = s.manager.storeConsentedAccountWithScopes(ps.loginHint, email, token, ps.scopes)
	}
	if err != nil {
		title := "Authentication Error"
		if errors.Is(err, ErrWrongAccountConsent) {
			title = "Wrong Account"
		}
		sendOAuthError(w, title, err.Error())
		return
	}

	otherAccounts := getOtherAuthenticatedEmails(savedAs)
	if len(otherAccounts) > 0 {
		log.Printf("[oauth] authenticated account=%s; default account was not changed", savedAs)
	}

	w.Header().Set("Content-Type", "text/html")
	if err := successTmpl.Execute(w, successPageData{
		Email:         savedAs,
		OtherAccounts: otherAccounts,
		KeptDefault:   len(otherAccounts) > 0,
	}); err != nil {
		http.Error(w, "Failed to render success page", http.StatusInternalServerError)
	}
}

// prepareAuthHint resolves a hinted account before any OAuth state is stored.
// An empty hint keeps the manager's global scopes. A hinted account must be a
// valid active mailbox; the returned scopes are the only ones placed on the
// consent URL and later recorded with the saved token.
func prepareAuthHint(raw string) (string, []string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, nil
	}
	hint := config.CanonicalEmail(raw)
	if err := config.ValidateAccount(hint); err != nil {
		return "", nil, err
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		return "", nil, fmt.Errorf("loading config: %w", err)
	}
	if err := CheckAccountStatus(cfg, hint); err != nil {
		return "", nil, err
	}
	scopes, err := ScopesForAccount(cfg, hint)
	if err != nil {
		return "", nil, fmt.Errorf("resolving scopes: %w", err)
	}
	return hint, scopes, nil
}

func authHintErrorTitle(err error) string {
	var statusErr *AccountStatusError
	if errors.As(err, &statusErr) {
		return "Authentication Error"
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "loading config:") || strings.HasPrefix(msg, "resolving scopes:") {
		return "Server Error"
	}
	return "Authentication Error"
}

// refuseBlockedOrDisabledConsent rejects a token save when the mailbox that
// would be stored is blocked or disabled. A mismatched consent is left to
// storeConsentedAccount so the operator sees the wrong-account error.
func refuseBlockedOrDisabledConsent(requested, actual string) error {
	requested = strings.TrimSpace(requested)
	actual = strings.TrimSpace(actual)
	if actual == "" || (requested != "" && !strings.EqualFold(requested, actual)) {
		return nil
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Printf("[oauth] callback could not load config for account=%s: %v", actual, err)
		return fmt.Errorf("loading config: %w", err)
	}
	return CheckAccountStatus(cfg, actual)
}

// oauthConfigWithRedirect returns a copy of the OAuth config with the redirect URL set to this server.
func (s *AuthServer) oauthConfigWithRedirect() oauth2.Config {
	cfg := *s.manager.oauthConfig
	cfg.RedirectURL = fmt.Sprintf("http://localhost:%d/oauth2callback", s.port)
	return cfg
}

// cleanupExpiredStates periodically removes expired state tokens.
func (s *AuthServer) cleanupExpiredStates() {
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			now := time.Now()
			s.states.Range(func(key, value any) bool {
				ps := value.(pendingState)
				if now.After(ps.expiresAt) {
					s.states.Delete(key)
				}
				return true
			})
		case <-s.stopCleanup:
			return
		}
	}
}
