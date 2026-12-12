// Package auth provides OAuth2 authentication for Google APIs.
// Uses dynamic account discovery - no pre-configuration required.
package auth

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	chatapi "google.golang.org/api/chat/v1"
	"google.golang.org/api/driveactivity/v2"
	meetapi "google.golang.org/api/meet/v2"
	scriptapi "google.golang.org/api/script/v1"
	searchconsole "google.golang.org/api/searchconsole/v1"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

//go:embed templates/error.html
var errorTemplateFS embed.FS

//go:embed templates/success.html
var successTemplateFS embed.FS

var (
	errorTmpl   = template.Must(template.ParseFS(errorTemplateFS, "templates/error.html"))
	successTmpl = template.Must(template.ParseFS(successTemplateFS, "templates/success.html"))
)

// ErrNoCredentials indicates that credentials are missing for an account.
var ErrNoCredentials = errors.New("no credentials")

// ErrAuthExpired indicates the OAuth token has expired or been revoked and the user
// must re-authenticate. MCP clients can detect this sentinel and surface a clean
// re-auth instruction rather than the raw oauth2 error string.
var ErrAuthExpired = errors.New("auth_expired")

const (
	// oauthStateTokenSize is the number of random bytes used for CSRF state tokens.
	oauthStateTokenSize = 16

	// oauthCallbackTimeout is the maximum time to wait for OAuth flow completion.
	oauthCallbackTimeout = 5 * time.Minute

	// oauthResultTimeout is the maximum time to wait for the main loop to process the result.
	oauthResultTimeout = 10 * time.Second

	// oauthServerShutdownTimeout is the maximum time to wait for the HTTP server to shut down.
	oauthServerShutdownTimeout = 5 * time.Second

	// credentialFileMode is the file permission for saved credential files.
	credentialFileMode = 0600

	// tokenPreRefreshWindow is how far before token expiry the token is proactively refreshed.
	// Refreshing early avoids token-expired errors mid-task.
	tokenPreRefreshWindow = 30 * time.Minute
)

// googleUserInfoURL is the Google OAuth2 userinfo endpoint.
const googleUserInfoURL = "https://www.googleapis.com/oauth2/v2/userinfo"

// authResult carries the result of an authentication attempt to be displayed to the user.
type authResult struct {
	email         string
	otherAccounts []string
	err           error
}

// errorPageData holds the template data for the error page.
type errorPageData struct {
	Title   string
	Message string
}

// successPageData holds the template data for the success page.
type successPageData struct {
	Email         string
	OtherAccounts []string
	// KeptDefault is true when other accounts already existed, so this consent
	// did not become the account used when a call omits account.
	KeptDefault bool
}

// ChatScopes is the least-privilege user OAuth set for the registered Chat tools.
// App, admin, and bot scopes are not requested.
//
//	spaces.list, spaces.get              chat.spaces.readonly
//	spaces.create                        chat.spaces.create
//	messages.list, messages.get          chat.messages.readonly
//	messages.create                       chat.messages.create
//	reactions.create, reactions.delete   chat.messages.reactions
//	members.list                         chat.memberships.readonly
var ChatScopes = []string{
	chatapi.ChatSpacesReadonlyScope,
	chatapi.ChatSpacesCreateScope,
	chatapi.ChatMessagesReadonlyScope,
	chatapi.ChatMessagesCreateScope,
	chatapi.ChatMessagesReactionsScope,
	chatapi.ChatMembershipsReadonlyScope,
}

// MeetScopes authorizes the read-only Meet tools: conference records,
// participants, transcripts, and transcript entries. meetings.space.created
// only covers conferences the app created, so it does not satisfy listing the
// user's records.
var MeetScopes = []string{
	meetapi.MeetingsSpaceReadonlyScope,
}

// DriveActivityScopes authorizes the read-only Drive Activity query tool.
var DriveActivityScopes = []string{
	driveactivity.DriveActivityReadonlyScope,
}

// AppsScriptScopes authorizes opt-in Apps Script provisioning and execution inspection.
// script.projects creates, reads, and updates a standalone project and verifies
// the uploaded source. script.processes lists executions, including time-driven
// runs, and does not execute a script.
var AppsScriptScopes = []string{
	scriptapi.ScriptProjectsScope,
	scriptapi.ScriptProcessesScope,
}

// ScopeAnalyticsReadonly grants read-only access to Google Analytics Data and Admin APIs.
const ScopeAnalyticsReadonly = "https://www.googleapis.com/auth/analytics.readonly"

// AnalyticsScopes authorizes opt-in read-only Google Analytics 4 tools.
var AnalyticsScopes = []string{
	ScopeAnalyticsReadonly,
}

// ScopesByService documents the OAuth scopes required per Google service.
// DefaultScopes are requested on every consent. The chat, meet,
// driveactivity, appsscript, and analytics entries are requested only when the
// matching feature flag is enabled (see ScopesForConfig). gmail.settings.sharing is
// documented here and is not part of either consent set. Search Console uses
// the full webmasters scope, not webmasters.readonly, because sitemap submit
// is a write.
//
// | Service        | Scope(s)                                  | Why                                      |
// |----------------|-------------------------------------------|------------------------------------------|
// | Identity       | openid, userinfo.email                    | Determine the authenticated email        |
// | Gmail          | gmail.modify, gmail.compose, gmail.labels | Read/write messages, manage labels       |
// |                | gmail.settings.basic                      | Filters, vacation, list/get/patch send-as |
// |                | gmail.settings.sharing                    | Send-as create/delete/verify via delegation |
// | Calendar       | calendar, calendar.events                 | Full calendar and event access           |
// | Drive          | drive                                     | Read/write files and metadata            |
// | Docs           | documents                                 | Read/write Google Docs                   |
// | Sheets         | spreadsheets                              | Read/write Google Sheets                 |
// | Slides         | presentations                             | Read/write Google Slides                 |
// | Forms          | forms.body, forms.responses.readonly      | Manage forms and read responses          |
// | Tasks          | tasks                                     | Read/write task lists and tasks          |
// | Contacts       | contacts                                  | Read/write Google Contacts               |
// | Search Console | webmasters                                | Sites, sitemaps, analytics, URL inspection |
// | Chat (opt-in)  | ChatScopes                                | Spaces, messages, reactions, members     |
// | Meet (opt-in)  | meetings.space.readonly                   | Read conference records and transcripts  |
// | Drive Activity | drive.activity.readonly                   | Read the Drive activity record           |
// | (opt-in)       |                                           |                                          |
// | Apps Script    | script.projects, script.processes         | Provision a project and list executions  |
// | (opt-in)       |                                           |                                          |
// | Analytics      | analytics.readonly                        | Read-only GA4 properties and reports     |
// | (opt-in)       |                                           |                                          |
var ScopesByService = map[string][]string{
	"identity": {
		"openid",
		"https://www.googleapis.com/auth/userinfo.email",
	},
	"gmail": {
		"https://www.googleapis.com/auth/gmail.modify",
		"https://www.googleapis.com/auth/gmail.compose",
		"https://www.googleapis.com/auth/gmail.labels",
		ScopeGmailSettingsBasic,
		ScopeGmailSettingsSharing,
	},
	"calendar": {
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/calendar.events",
	},
	"drive": {
		"https://www.googleapis.com/auth/drive",
	},
	"docs": {
		"https://www.googleapis.com/auth/documents",
	},
	"sheets": {
		"https://www.googleapis.com/auth/spreadsheets",
	},
	"slides": {
		"https://www.googleapis.com/auth/presentations",
	},
	"forms": {
		"https://www.googleapis.com/auth/forms.body",
		"https://www.googleapis.com/auth/forms.responses.readonly",
	},
	"tasks": {
		"https://www.googleapis.com/auth/tasks",
	},
	"contacts": {
		"https://www.googleapis.com/auth/contacts",
	},
	"searchconsole": {
		searchconsole.WebmastersScope,
	},
	"chat":          ChatScopes,
	"meet":          MeetScopes,
	"driveactivity": DriveActivityScopes,
	"appsscript":    AppsScriptScopes,
	"analytics":     AnalyticsScopes,
}

// DefaultScopes is the OAuth consent set when no optional feature is enabled.
// Chat, Meet, Drive Activity, Apps Script, and Analytics scopes are intentionally absent
// so existing tokens keep working. ScopesForConfig appends those scopes only
// when the matching feature flag is set. webmasters is included because Search Console
// tools are registered by default; sitemap submit needs the full scope.
// Tokens granted before webmasters was added keep working for other services.
// Startup logs the missing scope until the user re-runs gsuite-mcp auth.
var DefaultScopes = []string{
	// OpenID Connect scopes (required for getting authenticated user email)
	"openid",
	"https://www.googleapis.com/auth/userinfo.email",
	// Gmail scopes
	"https://www.googleapis.com/auth/gmail.modify",
	"https://www.googleapis.com/auth/gmail.compose",
	"https://www.googleapis.com/auth/gmail.labels",
	ScopeGmailSettingsBasic,
	// Calendar scopes
	"https://www.googleapis.com/auth/calendar",
	"https://www.googleapis.com/auth/calendar.events",
	// Docs scopes
	"https://www.googleapis.com/auth/documents",
	// Tasks scopes
	"https://www.googleapis.com/auth/tasks",
	// Drive scopes (broad access needed for citation feature and file operations)
	"https://www.googleapis.com/auth/drive",
	// Sheets scopes
	"https://www.googleapis.com/auth/spreadsheets",
	// Slides scopes
	"https://www.googleapis.com/auth/presentations",
	// Forms scopes
	"https://www.googleapis.com/auth/forms.body",
	"https://www.googleapis.com/auth/forms.responses.readonly",
	// Contacts scopes (People API)
	"https://www.googleapis.com/auth/contacts",
	// Search Console. Full webmasters scope: sitemaps.submit is a write.
	// webmasters.readonly cannot submit sitemaps.
	searchconsole.WebmastersScope,
}

// OptionalScopes returns the OAuth scopes for feature flags that are enabled.
// The order is Chat, then Meet, then Drive Activity, then Apps Script, then Analytics.
// Nil or all-false features return nil.
func OptionalScopes(cfg config.Config) []string {
	if cfg.Features == nil {
		return nil
	}
	var scopes []string
	if cfg.Features.Chat {
		scopes = append(scopes, ChatScopes...)
	}
	if cfg.Features.Meet {
		scopes = append(scopes, MeetScopes...)
	}
	if cfg.Features.DriveActivity {
		scopes = append(scopes, DriveActivityScopes...)
	}
	if cfg.Features.AppsScript {
		scopes = append(scopes, AppsScriptScopes...)
	}
	if cfg.Features.Analytics {
		scopes = append(scopes, AnalyticsScopes...)
	}
	return scopes
}

// ScopesForConfig returns DefaultScopes plus OptionalScopes(cfg).
// DefaultScopes is not modified.
func ScopesForConfig(cfg config.Config) []string {
	scopes := slices.Clone(DefaultScopes)
	return append(scopes, OptionalScopes(cfg)...)
}

// Token represents a stored OAuth token with metadata.
type Token struct {
	Token        string   `json:"token"`
	RefreshToken string   `json:"refresh_token"`
	TokenURI     string   `json:"token_uri"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	Scopes       []string `json:"scopes"`
	// ScopeProvenance records where Scopes came from: ScopeProvenanceGranted,
	// ScopeProvenanceRequestedAssumed or ScopeProvenanceUnknown. Credentials
	// written before this field existed have it empty and are treated as unknown.
	ScopeProvenance string    `json:"scope_provenance,omitempty"`
	Expiry          time.Time `json:"expiry"`
}

// cachedTokenSource wraps an oauth2.TokenSource with a per-email mutex so that
// concurrent callers for the same email serialise through a single refresh rather
// than issuing redundant token-refresh requests to Google.
type cachedTokenSource struct {
	mu     sync.Mutex
	source oauth2.TokenSource
}

// Token acquires the per-email lock, delegates to the underlying source, and
// returns the (potentially refreshed) token. Only one goroutine per email can
// be in a refresh at a time.
func (c *cachedTokenSource) Token() (*oauth2.Token, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tok, err := c.source.Token()
	if err != nil {
		return nil, err
	}
	// Return a shallow copy: oauth2.NewClient wraps this source in a
	// ReuseTokenSource with a zero expiry delta, which writes that delta onto the
	// token it receives. Handing out the cached pointer would let a returned
	// client erase the pre-refresh window. The copy keeps AccessToken, Expiry and
	// the raw Extra payload (an interface value, copied by reference).
	cp := *tok
	return &cp, nil
}

// refreshTimeout bounds a single token-refresh HTTP round trip so that
// cachedTokenSource.mu is never held indefinitely by a hung token endpoint.
const refreshTimeout = 30 * time.Second

// refreshContext returns the context used by cached token sources to talk to the
// token endpoint. It is deliberately NOT derived from any request context: a
// cached source outlives the request that created it, and a request-bound
// context would make every later refresh fail with "context canceled".
func refreshContext() context.Context {
	return context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: refreshTimeout})
}

// refresher is a non-caching oauth2.TokenSource that exchanges the refresh token
// for a new access token on every call. Caching (and the proactive pre-refresh
// window) is layered on top via oauth2.ReuseTokenSourceWithExpiry. It tracks a
// rotated refresh token so later refreshes use the newest one.
type refresher struct {
	cfg *oauth2.Config
	ctx context.Context

	mu           sync.Mutex
	refreshToken string
}

func (r *refresher) Token() (*oauth2.Token, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, err := r.cfg.TokenSource(r.ctx, &oauth2.Token{RefreshToken: r.refreshToken}).Token()
	if err != nil {
		return nil, err
	}
	if t.RefreshToken != "" {
		r.refreshToken = t.RefreshToken
	}
	return t, nil
}

// Manager handles OAuth2 authentication and token management.
type Manager struct {
	oauthConfig *oauth2.Config
	// authMu prevents concurrent authentication attempts
	authMu sync.Mutex
	// sources caches one cachedTokenSource per email so that concurrent callers
	// for the same account share a single underlying TokenSource and its refresh
	// state instead of each constructing a new one.
	sources sync.Map // key: email (string) → value: *cachedTokenSource
	// AuthServerURL is set when the HTTP auth server is running (e.g. "http://localhost:38917/auth").
	AuthServerURL string
}

// OAuthConfig returns the OAuth2 configuration (needed for reading ClientID).
func (m *Manager) OAuthConfig() *oauth2.Config {
	return m.oauthConfig
}

// NewManager creates a new auth manager.
func NewManager() (*Manager, error) {
	oauthCfg, err := loadOAuthConfig()
	if err != nil {
		return nil, fmt.Errorf("loading OAuth config: %w", err)
	}

	return &Manager{
		oauthConfig: oauthCfg,
	}, nil
}

// getAuthenticatedEmail fetches the email address of the authenticated user.
func getAuthenticatedEmail(ctx context.Context, client *http.Client) (string, error) {
	resp, err := client.Get(googleUserInfoURL)
	if err != nil {
		return "", fmt.Errorf("fetching userinfo: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return "", fmt.Errorf("reading userinfo response: %w", readErr)
		}
		return "", fmt.Errorf("userinfo API error: %s - %s", resp.Status, string(body))
	}

	var userinfo struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&userinfo); err != nil {
		return "", fmt.Errorf("parsing userinfo: %w", err)
	}

	return userinfo.Email, nil
}

// loadOAuthConfig loads the OAuth2 configuration from client_secret.json.
func loadOAuthConfig() (*oauth2.Config, error) {
	path := config.ClientSecretPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("client_secret.json not found at %s - download from Google Cloud Console", path)
		}
		return nil, fmt.Errorf("reading client secret: %w", err)
	}

	appCfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}

	cfg, err := google.ConfigFromJSON(data, ScopesForConfig(appCfg)...)
	if err != nil {
		return nil, fmt.Errorf("parsing client secret: %w", err)
	}

	return cfg, nil
}

// resolveOAuthPort determines the OAuth callback port.
// Resolution order: GSUITE_MCP_OAUTH_PORT env var → config.json → default (38917).
func resolveOAuthPort() (int, error) {
	if portStr := os.Getenv("GSUITE_MCP_OAUTH_PORT"); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return 0, fmt.Errorf("invalid GSUITE_MCP_OAUTH_PORT value %q: must be 1-65535", portStr)
		}
		return port, nil
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		return 0, err
	}

	if cfg.OAuthPort < 1 || cfg.OAuthPort > 65535 {
		return 0, fmt.Errorf("invalid oauth_port %d in %s: must be 1-65535", cfg.OAuthPort, config.ConfigPath())
	}

	return cfg.OAuthPort, nil
}

// ResolveOAuthPort returns the resolved OAuth callback port and whether it was overridden by env var.
func ResolveOAuthPort() (port int, envOverride bool, err error) {
	if os.Getenv("GSUITE_MCP_OAUTH_PORT") != "" {
		p, err := resolveOAuthPort()
		return p, true, err
	}
	p, err := resolveOAuthPort()
	return p, false, err
}

// bindOAuthPort tries to bind localhost:port for the OAuth callback. If the
// port is already in use, attempts a one-shot takeover from a stale
// gsuite-mcp daemon (#158) before reporting failure. The error returned to
// the user names the foreign-process holder if takeover refuses to proceed.
func bindOAuthPort(port int) (net.Listener, error) {
	listener, err := net.Listen("tcp", fmt.Sprintf("localhost:%d", port))
	if err == nil {
		return listener, nil
	}
	// Try to identify-and-replace a stale gsuite-mcp daemon holding the port.
	if takeoverErr := TakeOverPort(port); takeoverErr != nil {
		return nil, fmt.Errorf("port %d is in use — %w. To override, set oauth_port in %s or GSUITE_MCP_OAUTH_PORT env var",
			port, takeoverErr, config.ConfigPath())
	}
	// Retry once; if it still fails, something raced us to rebind.
	listener, retryErr := net.Listen("tcp", fmt.Sprintf("localhost:%d", port))
	if retryErr != nil {
		return nil, fmt.Errorf("port %d freed by takeover but rebind failed (race?): %w (original bind error: %v)",
			port, retryErr, err)
	}
	return listener, nil
}

// AuthenticateDynamic performs OAuth2 flow without requiring a pre-configured account.
// It opens the browser, lets the user choose any Google account, and saves the credential
// using the authenticated email as the identifier. Returns the authenticated email.
func (m *Manager) AuthenticateDynamic(ctx context.Context) (string, error) {
	return m.AuthenticateAccount(ctx, "")
}

// AuthenticateAccount runs the local OAuth callback flow.
// expectedEmail preselects that account with login_hint. After consent, the
// connected email must match. A different account is not saved and does not
// change the default account. An empty expectedEmail accepts whichever account
// the user consents, still without switching the default when other accounts exist.
// When expectedEmail has a capability profile in config.json, only its enabled scopes
// are requested.
func (m *Manager) AuthenticateAccount(ctx context.Context, expectedEmail string) (string, error) {
	expectedEmail = strings.TrimSpace(expectedEmail)
	var scopes []string
	if expectedEmail != "" {
		if err := config.ValidateAccount(expectedEmail); err != nil {
			return "", err
		}
		cfg, err := config.LoadConfig()
		if err != nil {
			return "", fmt.Errorf("loading config: %w", err)
		}
		if _, ok := cfg.AccountProfileFor(expectedEmail); ok {
			scopes, err = ScopesForAccount(cfg, expectedEmail)
			if err != nil {
				return "", fmt.Errorf("resolving scopes for %s: %w", expectedEmail, err)
			}
		}
	}
	return m.AuthenticateAccountWithScopes(ctx, expectedEmail, scopes)
}

// AuthenticateAccountWithScopes runs the local OAuth callback flow requesting
// the provided scope list (or m.oauthConfig.Scopes when scopes is empty).
func (m *Manager) AuthenticateAccountWithScopes(ctx context.Context, expectedEmail string, scopes []string) (string, error) {
	expectedEmail = strings.TrimSpace(expectedEmail)
	if expectedEmail != "" {
		if err := config.ValidateAccount(expectedEmail); err != nil {
			return "", err
		}
	}

	oauthPort, err := resolveOAuthPort()
	if err != nil {
		return "", err
	}

	listener, err := bindOAuthPort(oauthPort)
	if err != nil {
		return "", err
	}
	defer listener.Close()

	oauthCfg := *m.oauthConfig
	oauthCfg.RedirectURL = fmt.Sprintf("http://localhost:%d/oauth2callback", oauthPort)
	requestedScopes := oauthCfg.Scopes
	if len(scopes) > 0 {
		requestedScopes = slices.Clone(scopes)
		oauthCfg.Scopes = requestedScopes
	}

	stateBytes := make([]byte, oauthStateTokenSize)
	if _, err := rand.Read(stateBytes); err != nil {
		return "", fmt.Errorf("failed to generate state token: %w", err)
	}
	state := hex.EncodeToString(stateBytes)

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	resultCh := make(chan authResult, 1)

	server := startOAuthServer(listener, state, codeCh, errCh, resultCh)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), oauthServerShutdownTimeout)
		defer cancel()
		server.Shutdown(shutdownCtx)
	}()

	authURL := oauthCfg.AuthCodeURL(state, authCodeOptions(expectedEmail)...)
	if isWorkspaceDomain(expectedEmail) {
		printWorkspaceDomainWarning(expectedEmail)
	}
	printAuthInstructions(authURL, expectedEmail)

	if err := openBrowser(authURL); err != nil {
		fmt.Fprintf(os.Stderr, "warning: couldn't open browser automatically: %v\n", err)
	}

	return m.waitForAuthResultWithScopes(ctx, codeCh, errCh, &oauthCfg, resultCh, expectedEmail, requestedScopes)
}

// authCodeOptions builds the OAuth authorize parameters.
// With an expected email, login_hint preselects it and the account chooser is shown
// so a browser already signed in as the Cloud project owner can switch.
// prompt is set once: "consent select_account" must not be overwritten by ApprovalForce.
func authCodeOptions(expectedEmail string) []oauth2.AuthCodeOption {
	if expectedEmail == "" {
		return []oauth2.AuthCodeOption{oauth2.AccessTypeOffline, oauth2.ApprovalForce}
	}
	return []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("login_hint", expectedEmail),
		oauth2.SetAuthURLParam("prompt", "consent select_account"),
	}
}

// saveTokenForEmail saves a new authorization grant. If the exchange response
// omits scope, the granted scopes are the scopes requested for this exchange.
//
// A new grant replaces whatever credentials the cached token source was built
// from, so the cached source is evicted after a successful save; the next
// GetClientForEmail rebuilds it from the new grant without a restart. Refresh
// persistence goes through saveTokenWithScopeFallback and must not evict.
func (m *Manager) saveTokenForEmail(email string, oauth2Token *oauth2.Token) error {
	return m.saveTokenForEmailWithScopes(email, oauth2Token, m.oauthConfig.Scopes)
}

func (m *Manager) saveTokenForEmailWithScopes(email string, oauth2Token *oauth2.Token, requestedScopes []string) error {
	fallback := requestedScopes
	if len(fallback) == 0 {
		fallback = m.oauthConfig.Scopes
	}
	if err := m.saveTokenWithScopeFallback(email, oauth2Token, fallback, ScopeProvenanceRequestedAssumed); err != nil {
		return err
	}
	m.sources.Delete(email)
	return nil
}

// saveTokenWithScopeFallback saves an OAuth token and retains the existing
// refresh token when the response omits it. Refresh callers provide the
// recorded grant and its provenance, which can be unknown for an older
// credential. When the response lists scopes the provenance is "granted";
// otherwise fallbackProvenance is kept and never upgraded to "granted".
func (m *Manager) saveTokenWithScopeFallback(email string, oauth2Token *oauth2.Token, fallbackScopes []string, fallbackProvenance string) error {
	if err := config.ValidateAccount(email); err != nil {
		return fmt.Errorf("invalid account %q: %w", email, err)
	}
	if err := config.EnsureConfigDir(); err != nil {
		return fmt.Errorf("ensuring config dir: %w", err)
	}

	// Preserve the existing refresh token when the caller does not supply one.
	// This happens on every silent access-token refresh: Google returns a new
	// access_token but does NOT include a new refresh_token, leaving
	// oauth2Token.RefreshToken empty. Overwriting the credential file with an
	// empty RefreshToken would permanently destroy the user's offline access.
	refreshToken := oauth2Token.RefreshToken

	var existing *Token
	if refreshToken == "" {
		// Always read from the local file for preservation — the token-command
		// hook is for loading, not for persisting OAuth state.
		loaded, loadErr := loadTokenFromFile(email)
		if loadErr != nil {
			log.Printf("[oauth] save: load existing creds for %s failed: %v — refusing to overwrite with empty refresh_token", email, loadErr)
			return fmt.Errorf("loading existing credentials for %s before save: %w", email, loadErr)
		}
		existing = loaded
	}

	if refreshToken == "" {
		if existing == nil || existing.RefreshToken == "" {
			log.Printf("[oauth] save: account=%s has no refresh_token to preserve — saving access token without offline refresh", email)
		} else {
			refreshToken = existing.RefreshToken
			log.Printf("[oauth] refresh token preserved for %s (response did not include a new one)", email)
		}
	}

	scopes := grantedScopes(oauth2Token)
	provenance := ScopeProvenanceGranted
	if len(scopes) == 0 {
		scopes = fallbackScopes
		provenance = normalizeScopeProvenance(fallbackProvenance)
		if len(scopes) == 0 {
			provenance = ScopeProvenanceUnknown
		}
	}

	token := &Token{
		Token:           oauth2Token.AccessToken,
		RefreshToken:    refreshToken,
		TokenURI:        m.oauthConfig.Endpoint.TokenURL,
		ClientID:        m.oauthConfig.ClientID,
		ClientSecret:    m.oauthConfig.ClientSecret,
		Scopes:          scopes,
		ScopeProvenance: provenance,
		Expiry:          oauth2Token.Expiry,
	}

	data, err := json.MarshalIndent(token, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling token: %w", err)
	}

	path := config.CredentialPathForEmail(email)
	if err := writeFileAtomic(path, data, credentialFileMode); err != nil {
		return fmt.Errorf("writing token: %w", err)
	}

	return nil
}

// GetClientForEmail returns an authenticated HTTP client for the given email.
// It logs every refresh attempt and preserves the refresh token across silent refreshes.
// When the token is within tokenPreRefreshWindow of expiry (or already expired), a
// proactive refresh is forced so callers never receive a stale access token.
//
// A per-email TokenSource is cached in m.sources. Concurrent callers for the same
// email serialise through a single underlying refresh (via cachedTokenSource.mu) so
// only one token-rotation request reaches Google at a time per account.
func (m *Manager) GetClientForEmail(ctx context.Context, email string) (*http.Client, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	if err := CheckAccountStatus(cfg, email); err != nil {
		return nil, err
	}

	token, err := loadTokenForEmail(email)
	if err != nil {
		return nil, fmt.Errorf("loading token for %s: %w", email, err)
	}

	now := time.Now()

	// Retrieve (or create) the per-email cached token source. On a cache hit the
	// cached source keeps its own expiry tracking, so the proactive pre-refresh
	// window applies on every call, not only the first one per process.
	var cached *cachedTokenSource
	if v, ok := m.sources.Load(email); ok {
		cached = v.(*cachedTokenSource)
	} else {
		expiresIn := token.Expiry.Sub(now)
		if !token.Expiry.IsZero() && expiresIn <= tokenPreRefreshWindow {
			tokenAge := now.Sub(token.Expiry.Add(-time.Hour)) // access tokens are 1h; age since issued
			if expiresIn <= 0 {
				log.Printf("[oauth] refresh: account=%s token_age=%s expires_in=expired — forcing refresh", email, tokenAge.Round(time.Second))
			} else {
				log.Printf("[oauth] refresh: account=%s token_age=%s expires_in=%s — pre-refresh (within %s window)", email, tokenAge.Round(time.Second), expiresIn.Round(time.Second), tokenPreRefreshWindow)
			}
		}
		oauth2Token := &oauth2.Token{
			AccessToken:  token.Token,
			RefreshToken: token.RefreshToken,
			Expiry:       token.Expiry,
			TokenType:    "Bearer",
		}
		// The refresh context is manager-lifetime, not request-scoped (see
		// refreshContext). ReuseTokenSourceWithExpiry refreshes once the token is
		// within tokenPreRefreshWindow of expiry.
		base := &refresher{cfg: m.oauthConfig, ctx: refreshContext(), refreshToken: token.RefreshToken}
		newCached := &cachedTokenSource{source: oauth2.ReuseTokenSourceWithExpiry(oauth2Token, base, tokenPreRefreshWindow)}
		// LoadOrStore avoids a TOCTOU race: if two goroutines miss simultaneously,
		// only one source is stored and the loser adopts it.
		actual, _ := m.sources.LoadOrStore(email, newCached)
		cached = actual.(*cachedTokenSource)
	}

	newToken, err := cached.Token()
	if err != nil {
		// Evict only the source that failed so a newer concurrently-stored entry
		// is never clobbered; the next call rebuilds from the credential file.
		evicted := m.sources.CompareAndDelete(email, cached)
		// Classify invalid_grant / token expired errors so callers can surface
		// a clean re-auth instruction instead of a raw oauth2 error string.
		if isAuthExpiredError(err) {
			log.Printf("[oauth] refresh: account=%s result=failure(invalid_grant) evicted_cached_source=%t — re-auth required: %v", email, evicted, err)
			return nil, m.authExpiredError(email, err)
		}
		log.Printf("[oauth] refresh: account=%s result=failure evicted_cached_source=%t: %v", email, evicted, err)
		return nil, fmt.Errorf("refreshing token for %s: %w", email, err)
	}

	// Persist only a token newer than what is on disk, so a stale cached token
	// never overwrites a fresher credential written by another process.
	if newToken.AccessToken != token.Token && (newToken.Expiry.IsZero() || newToken.Expiry.After(token.Expiry)) {
		newExpiresIn := newToken.Expiry.Sub(now)
		log.Printf("[oauth] refresh: account=%s result=success new_expires_in=%s", email, newExpiresIn.Round(time.Second))
		if err := m.saveTokenWithScopeFallback(email, newToken, token.Scopes, token.ScopeProvenance); err != nil {
			log.Printf("[oauth] warning: failed to save refreshed token for %s: %v", email, err)
		}
	}

	return oauth2.NewClient(ctx, cached), nil
}

// isAuthExpiredError reports whether err represents an expired or revoked OAuth token.
// Google returns "invalid_grant" when the refresh token has expired or been revoked.
func isAuthExpiredError(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "invalid_grant") ||
		strings.Contains(s, "Token has been expired or revoked") ||
		strings.Contains(s, "token has been expired or revoked")
}

// authExpiredErr is a custom error type for expired/revoked OAuth tokens.
// Its Error() returns the clean, actionable user-facing message without the raw oauth2
// error text. Unwrap returns both ErrAuthExpired and the underlying cause so that
// errors.Is(err, ErrAuthExpired) and errors.Is(err, cause) both work correctly.
type authExpiredErr struct {
	msg   string
	cause error
}

func (e *authExpiredErr) Error() string { return e.msg }

// Unwrap returns both sentinel errors so errors.Is covers both ErrAuthExpired and the cause.
func (e *authExpiredErr) Unwrap() []error { return []error{ErrAuthExpired, e.cause} }

// authExpiredError builds a structured, actionable error for an expired or revoked OAuth token.
// The user-facing Error() string includes:
//   - the affected account email
//   - the exact re-auth command or browser URL needed
//   - a note that no MCP server restart is required after re-authentication
//
// The original oauth2 cause is accessible via errors.Is/errors.As but is NOT included in
// the user-facing string — callers (MCP clients) see only the actionable instruction.
func (m *Manager) authExpiredError(email string, cause error) error {
	var reAuthInstr string
	if m.AuthServerURL != "" {
		// The persistent HTTP auth server is running; surface the browser URL directly.
		reAuthInstr = fmt.Sprintf("open %s?account=%s in your browser", m.AuthServerURL, url.QueryEscape(email))
	} else {
		reAuthInstr = fmt.Sprintf("run: gsuite-mcp auth %s", email)
	}
	msg := fmt.Sprintf("OAuth token for %s has expired or been revoked — to re-authenticate: %s (no MCP server restart needed)",
		email, reAuthInstr)
	return &authExpiredErr{msg: msg, cause: cause}
}

// oauthTokenCmdEnv is the environment variable that, when set, enables the
// vendor-neutral OAuth token command hook. The named command is executed with
// the account identifier (email) as its first argument; it must print the
// OAuth refresh token to stdout and exit 0 on success, or exit non-zero on
// failure.
const oauthTokenCmdEnv = "GSUITE_OAUTH_TOKEN_CMD"

// loadTokenViaCmd executes the command specified by oauthTokenCmdEnv with
// email as the first argument and returns a Token whose RefreshToken field is
// populated from the command's stdout.
//
// The Manager's oauthConfig (loaded from client_secret.json) is the authoritative
// source for client credentials during token exchange — the Token.ClientID,
// ClientSecret, TokenURI, and Scopes fields are best-effort seeds from the local
// credential file (if it exists) and are used only if the file is written back to
// disk. They do not affect how GetClientForEmail exchanges the refresh token.
//
// Returns an explicit, logged error when:
//   - the command exits non-zero (non-zero exit = handled error, not swallowed)
//   - the command produces no output
func loadTokenViaCmd(email, cmd string) (*Token, error) {
	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return nil, fmt.Errorf("GSUITE_OAUTH_TOKEN_CMD is set but empty")
	}

	// Append the account identifier as the first positional argument.
	args := append(parts[1:], email)
	c := exec.Command(parts[0], args...)
	out, err := c.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			log.Printf("[oauth] token-cmd: account=%s cmd=%q exit_code=%d stderr=%q",
				email, cmd, exitErr.ExitCode(), strings.TrimSpace(string(exitErr.Stderr)))
			return nil, fmt.Errorf("GSUITE_OAUTH_TOKEN_CMD exited %d for account %s: %w",
				exitErr.ExitCode(), email, err)
		}
		log.Printf("[oauth] token-cmd: account=%s cmd=%q error=%v", email, cmd, err)
		return nil, fmt.Errorf("running GSUITE_OAUTH_TOKEN_CMD for account %s: %w", email, err)
	}

	refreshToken := strings.TrimSpace(string(out))
	if refreshToken == "" {
		log.Printf("[oauth] token-cmd: account=%s cmd=%q result=empty-output", email, cmd)
		return nil, fmt.Errorf("GSUITE_OAUTH_TOKEN_CMD produced no output for account %s", email)
	}

	log.Printf("[oauth] token-cmd: account=%s result=ok", email)

	// Best-effort: seed ClientID/ClientSecret/TokenURI/Scopes from the local file
	// so they are preserved if saveTokenForEmail writes the credential to disk later.
	// These fields are NOT used for token exchange — the Manager's oauthConfig is.
	token := &Token{RefreshToken: refreshToken}
	if existing, loadErr := loadTokenFromFile(email); loadErr == nil {
		token.TokenURI = existing.TokenURI
		token.ClientID = existing.ClientID
		token.ClientSecret = existing.ClientSecret
		if existing.RefreshToken == refreshToken {
			token.Scopes = existing.Scopes
			token.ScopeProvenance = existing.ScopeProvenance
		}
	}

	return token, nil
}

// loadTokenFromFile loads the stored token for an email address directly from
// the local credential file, bypassing any token-command hook.
func loadTokenFromFile(email string) (*Token, error) {
	path := config.CredentialPathForEmail(email)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w for %s", ErrNoCredentials, email)
		}
		return nil, fmt.Errorf("reading credentials for %s: %w", email, err)
	}

	var token Token
	if err := json.Unmarshal(data, &token); err != nil {
		// The decoder error can echo credential text (for example a malformed
		// expiry), so only a sanitized category and field name leave this function.
		return nil, newCredentialParseError(email, data)
	}

	logMissingGrantedScopesForAccount(email, token.Scopes, token.ScopeProvenance)
	return &token, nil
}

// loadTokenForEmail loads the stored OAuth token for an email address.
//
// Resolution order:
//  1. If GSUITE_OAUTH_TOKEN_CMD is set, execute it with email as the argument
//     and use the refresh token it prints to stdout. The local credential file
//     is used only to seed the client-credential fields (ClientID, ClientSecret,
//     TokenURI, Scopes) if it exists.
//  2. Otherwise, read the token directly from the local JSON credential file
//     (default and offline-fallback behaviour — unchanged from before).
func loadTokenForEmail(email string) (*Token, error) {
	if cmd := os.Getenv(oauthTokenCmdEnv); cmd != "" {
		return loadTokenViaCmd(email, cmd)
	}
	return loadTokenFromFile(email)
}

// GetClientOrAuthenticate returns an authenticated HTTP client for the given email.
// If no email is specified, uses the first available active authenticated account.
// If the account is blocked or disabled, fails fast without refreshing or prompting.
// If no credentials exist and we're in interactive mode, triggers OAuth flow.
// If no credentials exist and we're in MCP server mode, returns an error with instructions.
// When the refresh token has expired (ErrAuthExpired), a structured error is returned
// with a clear re-auth instruction so MCP clients can surface it directly.
func (m *Manager) GetClientOrAuthenticate(ctx context.Context, email string, interactive bool) (*http.Client, error) {
	return m.GetClientOrAuthenticateForServices(ctx, email, nil, interactive)
}

// GetClientOrAuthenticateForServices verifies account status and service capabilities
// before returning or authenticating a client for the requested services.
func (m *Manager) GetClientOrAuthenticateForServices(ctx context.Context, email string, services []string, interactive bool) (*http.Client, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}

	// If email specified, check policy before touching credential files or network
	if email != "" {
		if err := CheckAccountServices(cfg, email, services...); err != nil {
			return nil, err
		}
		client, err := m.GetClientForEmail(ctx, email)
		if err == nil {
			return client, nil
		}
		// Surface structured auth/policy errors unwrapped so callers can detect them with errors.Is.
		if errors.Is(err, ErrAuthExpired) || errors.Is(err, ErrAccountBlocked) || errors.Is(err, ErrAccountDisabled) || errors.Is(err, ErrServiceNotEnabledForAccount) {
			return nil, err
		}
		if !errors.Is(err, ErrNoCredentials) {
			return nil, fmt.Errorf("getting client for %s: %w", email, err)
		}
		// No credentials for specified email
		if !interactive {
			if m.AuthServerURL != "" {
				return nil, fmt.Errorf("no credentials for %s; open %s?account=%s to authenticate", email, m.AuthServerURL, url.QueryEscape(email))
			}
			return nil, fmt.Errorf("no credentials for %s; run 'gsuite-mcp auth %s'", email, email)
		}
		// Trigger authentication with per-account scopes
		m.authMu.Lock()
		defer m.authMu.Unlock()
		scopes, scopeErr := ScopesForAccount(cfg, email)
		if scopeErr != nil {
			return nil, fmt.Errorf("resolving scopes for %s: %w", email, scopeErr)
		}
		saved, err := m.AuthenticateAccountWithScopes(ctx, email, scopes)
		if err != nil {
			return nil, fmt.Errorf("authentication failed: %w", err)
		}
		// saved is the on-disk spelling. A mismatched consent returns before any write.
		return m.GetClientForEmail(ctx, saved)
	}

	// No email specified - try to use first active authenticated account
	defaultEmail := config.GetDefaultEmail()
	if defaultEmail != "" {
		if err := CheckAccountServices(cfg, defaultEmail, services...); err != nil {
			return nil, err
		}
		return m.GetClientForEmail(ctx, defaultEmail)
	}

	if statusErr := CheckStoredAccountsUnavailable(cfg); statusErr != nil {
		return nil, statusErr
	}

	// No authenticated accounts
	if !interactive {
		if m.AuthServerURL != "" {
			return nil, fmt.Errorf("no authenticated accounts; open %s to authenticate", m.AuthServerURL)
		}
		return nil, fmt.Errorf("no authenticated accounts; run 'gsuite-mcp auth' to authenticate")
	}

	// Trigger authentication
	m.authMu.Lock()
	defer m.authMu.Unlock()
	authenticatedEmail, err := m.AuthenticateDynamic(ctx)
	if err != nil {
		return nil, fmt.Errorf("authentication failed: %w", err)
	}
	return m.GetClientForEmail(ctx, authenticatedEmail)
}

// getOtherAuthenticatedEmails returns a list of all authenticated email accounts except the given one.
func getOtherAuthenticatedEmails(excludeEmail string) []string {
	emails, err := config.GetAuthenticatedEmails()
	if err != nil {
		return nil
	}

	var others []string
	for _, email := range emails {
		if email != excludeEmail {
			others = append(others, email)
		}
	}
	return others
}

// openBrowser opens a URL in the default browser.
func openBrowser(url string) error {
	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	default:
		return errors.New("unsupported platform")
	}

	return cmd.Start()
}

// sendOAuthError sends a formatted HTML error page to the user's browser.
func sendOAuthError(w http.ResponseWriter, title, message string) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusBadRequest)
	errorTmpl.Execute(w, errorPageData{Title: title, Message: message})
}

// isWorkspaceDomain returns true when the email is not a personal Google account.
// This is a heuristic: gmail.com and googlemail.com are consumer domains; everything
// else is assumed to be a Google Workspace (formerly G Suite) domain.
func isWorkspaceDomain(email string) bool {
	if email == "" {
		return false
	}
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	domain := strings.ToLower(email[at+1:])
	return domain != "gmail.com" && domain != "googlemail.com"
}

// printWorkspaceDomainWarning prints a pre-flight warning when the user is attempting
// to authenticate with a Google Workspace account. Workspace admins may have restricted
// OAuth access to verified apps only, which would cause access_denied.
func printWorkspaceDomainWarning(email string) {
	fmt.Fprintf(os.Stderr, "\n⚠  Workspace domain detected (%s)\n", email)
	fmt.Fprintf(os.Stderr, "   Google Workspace admins can restrict OAuth to verified apps only.\n")
	fmt.Fprintf(os.Stderr, "   If authentication fails with 'access denied', see the options below.\n\n")
}

// handleOAuthCallback returns a handler function for the OAuth2 callback.
func handleOAuthCallback(state string, codeCh chan<- string, errCh chan<- error, resultCh <-chan authResult) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != state {
			errCh <- errors.New("invalid state parameter - possible CSRF attack")
			sendOAuthError(w, "Authentication Error", "Invalid or expired OAuth state parameter")
			return
		}

		if errMsg := r.URL.Query().Get("error"); errMsg != "" {
			// Classify from error and error_description only. Do not read the
			// authorization code or the rest of the query into logs or the page.
			errCh <- reportOAuthCallbackError(w, errMsg, r.URL.Query().Get("error_description"))
			return
		}

		code := r.URL.Query().Get("code")
		if code == "" {
			errCh <- errors.New("no authorization code received")
			sendOAuthError(w, "Authentication Error", "No authorization code received from Google")
			return
		}

		codeCh <- code

		select {
		case result := <-resultCh:
			if result.err != nil {
				sendOAuthError(w, "Authentication Error", result.err.Error())
				return
			}
			w.Header().Set("Content-Type", "text/html")
			successTmpl.Execute(w, successPageData{
				Email:         result.email,
				OtherAccounts: result.otherAccounts,
				KeptDefault:   len(result.otherAccounts) > 0,
			})

		case <-time.After(oauthResultTimeout):
			sendOAuthError(w, "Timeout", "Token exchange took too long")
		}
	}
}

// startOAuthServer starts a temporary HTTP server to handle the OAuth2 callback.
func startOAuthServer(listener net.Listener, state string, codeCh chan<- string, errCh chan<- error, resultCh <-chan authResult) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth2callback", handleOAuthCallback(state, codeCh, errCh, resultCh))

	server := &http.Server{Handler: mux}

	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("callback server error: %w", err)
		}
	}()

	return server
}

// consentSaveEmail decides which credential file a completed consent may write.
// A requested address that does not match the consented account writes nothing.
// Matching accounts reuse an existing credential filename so a case-only difference
// cannot create a second file and change the alphabetical default.
func consentSaveEmail(requested, actual string) (string, error) {
	actual = strings.TrimSpace(actual)
	requested = strings.TrimSpace(requested)
	if actual == "" {
		return "", fmt.Errorf("authenticated email is empty; no credentials were saved and the default account was not changed")
	}
	if requested != "" && !strings.EqualFold(requested, actual) {
		return "", fmt.Errorf("%w: requested %s but Google consented as %s; no credentials were saved and the default account was not changed", ErrWrongAccountConsent, requested, actual)
	}
	if existing := existingAccountEmail(actual); existing != "" {
		return existing, nil
	}
	if requested != "" {
		return requested, nil
	}
	return actual, nil
}

// existingAccountEmail returns the on-disk account spelling that matches actual,
// or empty when that mailbox has no credential file yet.
func existingAccountEmail(actual string) string {
	emails, err := config.GetAuthenticatedEmails()
	if err != nil {
		return ""
	}
	for _, email := range emails {
		if strings.EqualFold(email, actual) {
			return email
		}
	}
	return ""
}

// storeConsentedAccount writes the token for the consented mailbox.
// A mismatch returns ErrWrongAccountConsent and writes no credential file.
// Adding a new mailbox pins the previous default account first so omitting
// account on later calls keeps using that mailbox.
func (m *Manager) storeConsentedAccount(requested, actual string, oauth2Token *oauth2.Token) (string, error) {
	return m.storeConsentedAccountWithScopes(requested, actual, oauth2Token, m.oauthConfig.Scopes)
}

func (m *Manager) storeConsentedAccountWithScopes(requested, actual string, oauth2Token *oauth2.Token, requestedScopes []string) (string, error) {
	saveAs, err := consentSaveEmail(requested, actual)
	if err != nil {
		log.Printf("[oauth] wrong-account consent: %s", err.Error())
		return "", err
	}
	if err := config.ValidateAccount(saveAs); err != nil {
		return "", fmt.Errorf("refusing to save consented account: %w", err)
	}
	if !config.HasCredentialsForEmail(saveAs) {
		if current := config.GetDefaultEmail(); current != "" && !strings.EqualFold(current, saveAs) {
			if pinErr := config.PinDefaultAccount(current); pinErr != nil {
				return "", fmt.Errorf("preserving default account %s: %w", current, pinErr)
			}
		}
	}
	if err := m.saveTokenForEmailWithScopes(saveAs, oauth2Token, requestedScopes); err != nil {
		return "", fmt.Errorf("failed to save token: %w", err)
	}
	return saveAs, nil
}

// oauthCallbackTimeoutError is returned when the local callback never arrives.
// A Google 403 page that does not redirect is indistinguishable from the user
// still sitting on the consent screen, so this does not claim that block was detected.
func oauthCallbackTimeoutError() error {
	return fmt.Errorf("authentication timed out after %v — no OAuth callback arrived. If Google showed Error 403: access_denied and stayed on the consent screen, that block is not visible here; add the exact account as a test user or check Internal vs External audience, then try again", oauthCallbackTimeout)
}

// waitForAuthResult waits for the OAuth2 code and exchanges it for a token.
func (m *Manager) waitForAuthResult(ctx context.Context, codeCh <-chan string, errCh <-chan error, oauthCfg *oauth2.Config, resultCh chan<- authResult, requestedEmail string) (string, error) {
	return m.waitForAuthResultWithScopes(ctx, codeCh, errCh, oauthCfg, resultCh, requestedEmail, m.oauthConfig.Scopes)
}

func (m *Manager) waitForAuthResultWithScopes(ctx context.Context, codeCh <-chan string, errCh <-chan error, oauthCfg *oauth2.Config, resultCh chan<- authResult, requestedEmail string, requestedScopes []string) (string, error) {
	select {
	case code := <-codeCh:
		token, err := oauthCfg.Exchange(ctx, code)
		if err != nil {
			exchangeErr := fmt.Errorf("failed to exchange code for token: %w", err)
			resultCh <- authResult{err: exchangeErr}
			return "", exchangeErr
		}

		client := oauthCfg.Client(ctx, token)
		actualEmail, err := getAuthenticatedEmail(ctx, client)
		if err != nil {
			emailErr := fmt.Errorf("failed to get authenticated email: %w", err)
			resultCh <- authResult{err: emailErr}
			return "", emailErr
		}

		savedAs, err := m.storeConsentedAccountWithScopes(requestedEmail, actualEmail, token, requestedScopes)
		if err != nil {
			resultCh <- authResult{err: err}
			return "", err
		}

		otherAccounts := getOtherAuthenticatedEmails(savedAs)
		resultCh <- authResult{email: savedAs, otherAccounts: otherAccounts}

		fmt.Fprintf(os.Stderr, "✓ Successfully authenticated: %s\n", savedAs)
		if len(otherAccounts) > 0 {
			fmt.Fprintf(os.Stderr, "Default account was not changed. Pass account=%s to use this mailbox.\n", savedAs)
		}
		return savedAs, nil

	case err := <-errCh:
		return "", err

	case <-time.After(oauthCallbackTimeout):
		return "", oauthCallbackTimeoutError()

	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// printAuthInstructions prints the authentication URL and instructions to stderr.
func printAuthInstructions(authURL, expectedEmail string) {
	fmt.Fprintf(os.Stderr, "\nAuthentication required — opening browser...\n")
	if expectedEmail != "" {
		fmt.Fprintf(os.Stderr, "Sign in as %s.\n", expectedEmail)
		fmt.Fprintf(os.Stderr, "If you consent with a different account, no credentials are saved and the default account is left unchanged.\n")
	} else {
		fmt.Fprintf(os.Stderr, "Choose any Google account to authenticate.\n")
	}
	fmt.Fprintf(os.Stderr, "If the browser does not open, visit:\n  %s\n\n", authURL)
}
