package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	analyticsadmin "google.golang.org/api/analyticsadmin/v1beta"
	"google.golang.org/api/calendar/v3"
	chatapi "google.golang.org/api/chat/v1"
	"google.golang.org/api/docs/v1"
	"google.golang.org/api/drive/v3"
	daapi "google.golang.org/api/driveactivity/v2"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
	meetapi "google.golang.org/api/meet/v2"
	"google.golang.org/api/option"
	"google.golang.org/api/people/v1"
	scriptapi "google.golang.org/api/script/v1"
	searchconsole "google.golang.org/api/searchconsole/v1"
	"google.golang.org/api/sheets/v4"
	"google.golang.org/api/tasks/v1"

	"github.com/aliwatters/gsuite-mcp/internal/analytics"
	"github.com/aliwatters/gsuite-mcp/internal/appsscript"
	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/config"
)

// checkExitCode defines exit code semantics for the check command.
// These are stable for use in cron jobs and automation scripts.
const (
	checkExitOK          = 0 // all checks passed
	checkExitStale       = 1 // one or more tokens are stale / need re-auth
	checkExitConfigError = 2 // configuration error (missing client_secret.json, etc.)

	searchConsoleAPIID  = "searchconsole.googleapis.com"
	appsScriptAPIID     = "script.googleapis.com"
	analyticsAdminAPIID = "analyticsadmin.googleapis.com"
)

const (
	probeKindAuthExpired  = "auth_expired"
	probeKindAPIDisabled  = "api_disabled"
	probeKindMissingScope = "missing_scope"
	probeKindOther        = "other"
)

// apiCheck defines a single API check to perform.
type apiCheck struct {
	name      string
	service   string
	apiID     string
	checkFunc func(ctx context.Context, client *http.Client) error
}

// checkAccountResult holds the per-account result of a check run.
type checkAccountResult struct {
	Email        string           `json:"email"`
	PolicyStatus string           `json:"policy_status,omitempty"`
	Reason       string           `json:"reason,omitempty"`
	Skipped      bool             `json:"skipped,omitempty"`
	Services     []string         `json:"services,omitempty"`
	TokenValid   bool             `json:"token_valid"`
	TokenError   string           `json:"token_error,omitempty"`
	APIs         []checkAPIResult `json:"apis,omitempty"`
}

// checkAPIResult holds the per-API result for a single account.
type checkAPIResult struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	HelpURL string `json:"help_url,omitempty"`
}

// checkReport is the full structured output of a check run.
type checkReport struct {
	OK            bool                 `json:"ok"`
	ConfigOK      bool                 `json:"config_ok"`
	ConfigError   string               `json:"config_error,omitempty"`
	OAuthPort     int                  `json:"oauth_port,omitempty"`
	ProjectNumber string               `json:"project_number,omitempty"`
	Accounts      []checkAccountResult `json:"accounts"`
	Issues        int                  `json:"issues"`
}

type checkRunnerDeps struct {
	checkConfig func() (*auth.Manager, string, error)
	resolvePort func() (int, bool, error)
	getClient   func(ctx context.Context, mgr *auth.Manager, email string) (*http.Client, error)
	buildAPIs   func(cfg config.Config, email string) []apiCheck
}

func defaultCheckRunnerDeps() checkRunnerDeps {
	return checkRunnerDeps{
		checkConfig: checkConfiguration,
		resolvePort: auth.ResolveOAuthPort,
		getClient: func(ctx context.Context, mgr *auth.Manager, email string) (*http.Client, error) {
			return mgr.GetClientForEmail(ctx, email)
		},
		buildAPIs: buildAPIChecksForAccount,
	}
}

// runCheck performs preflight validation of configuration, accounts, and API access.
// It checks for --json in os.Args to select output mode.
func runCheck() {
	os.Exit(runCheckWithIO(os.Args[2:], os.Stdout, os.Stderr))
}

func runCheckWithIO(args []string, stdout, stderr io.Writer) int {
	return runCheckWithDeps(args, stdout, stderr, defaultCheckRunnerDeps())
}

func runCheckWithDeps(args []string, stdout, stderr io.Writer, deps checkRunnerDeps) int {
	jsonMode := false
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonMode = true
		default:
			fmt.Fprintf(stderr, "Error: unknown argument %q\nusage: %s check [--json]\n", arg, serverName)
			return checkExitConfigError
		}
	}

	report := checkReport{
		Accounts: []checkAccountResult{},
	}

	// Stage 1: Configuration
	mgr, projectNumber, configErr := deps.checkConfig()
	if configErr != nil {
		report.ConfigOK = false
		report.ConfigError = configErr.Error()
		if jsonMode {
			outputJSONTo(stdout, stderr, report)
		} else {
			fmt.Fprintf(stderr, "Configuration error: %v\n", configErr)
		}
		return checkExitConfigError
	}
	report.ConfigOK = true
	report.ProjectNumber = projectNumber

	port, _, portErr := deps.resolvePort()
	if portErr != nil {
		report.ConfigOK = false
		report.ConfigError = fmt.Sprintf("OAuth port: %v", portErr)
		if jsonMode {
			outputJSONTo(stdout, stderr, report)
		} else {
			fmt.Fprintln(stdout, "Checking configuration...")
			fmt.Fprintf(stdout, "  ✓ client_secret.json found\n")
			if projectNumber != "" {
				fmt.Fprintf(stdout, "  ✓ OAuth client ID (project: %s)\n", projectNumber)
			}
			fmt.Fprintf(stdout, "  ✗ OAuth port: %v\n", portErr)
		}
		return checkExitConfigError
	}
	report.OAuthPort = port

	cfg, cfgErr := config.LoadConfig()
	if cfgErr != nil {
		report.ConfigOK = false
		report.ConfigError = cfgErr.Error()
		if jsonMode {
			outputJSONTo(stdout, stderr, report)
		} else {
			fmt.Fprintf(stderr, "Configuration error: %v\n", cfgErr)
		}
		return checkExitConfigError
	}

	if !jsonMode {
		fmt.Fprintln(stdout, "Checking configuration...")
		fmt.Fprintf(stdout, "  ✓ client_secret.json found\n")
		if projectNumber != "" {
			fmt.Fprintf(stdout, "  ✓ OAuth client ID (project: %s)\n", projectNumber)
		}
		fmt.Fprintf(stdout, "  ✓ OAuth port: %d\n", port)
	}

	// Stage 2: Accounts
	tokenEmails, err := config.GetAuthenticatedEmails()
	if err != nil {
		if jsonMode {
			report.ConfigError = fmt.Sprintf("reading credentials: %v", err)
			outputJSONTo(stdout, stderr, report)
		} else {
			fmt.Fprintf(stderr, "Error reading credentials: %v\n", err)
		}
		return checkExitConfigError
	}
	allEmails := collectKnownAccounts(cfg, tokenEmails)
	if len(allEmails) == 0 {
		if jsonMode {
			report.ConfigError = "no authenticated accounts found"
			outputJSONTo(stdout, stderr, report)
		} else {
			fmt.Fprintf(stderr, "No authenticated accounts found.\n")
			fmt.Fprintf(stderr, "Run '%s auth' to authenticate a Google account.\n", serverName)
		}
		return checkExitStale
	}

	if !jsonMode {
		fmt.Fprintln(stdout, "\nChecking accounts...")
	}

	ctx := context.Background()
	var validEmails []string
	validClients := make(map[string]*http.Client, len(allEmails))
	staleCount := 0
	// accountIndex maps email → index in report.Accounts for API result attachment.
	accountIndex := make(map[string]int, len(allEmails))

	for _, email := range allEmails {
		acctStatus, acctReason := cfg.AccountStatus(email)
		acct := checkAccountResult{
			Email:        email,
			PolicyStatus: acctStatus,
			Reason:       acctReason,
			Services:     cfg.EnabledServicesForAccount(email),
		}

		if acctStatus == config.AccountStatusBlocked || acctStatus == config.AccountStatusDisabled {
			acct.Skipped = true
			if !jsonMode {
				if acctReason != "" {
					fmt.Fprintf(stdout, "  - %s — [%s — %s] (skipped)\n", email, acctStatus, acctReason)
				} else {
					fmt.Fprintf(stdout, "  - %s — [%s] (skipped)\n", email, acctStatus)
				}
			}
			accountIndex[email] = len(report.Accounts)
			report.Accounts = append(report.Accounts, acct)
			continue
		}

		client, tokenErr := deps.getClient(ctx, mgr, email)
		if tokenErr != nil {
			acct.TokenValid = false
			acct.TokenError = tokenErr.Error()
			staleCount++
			if !jsonMode {
				status, guidance := describeTokenCheckError(tokenErr)
				fmt.Fprintf(stdout, "  ✗ %s — %s\n", email, status)
				fmt.Fprintf(stdout, "    %s\n", guidance)
			}
		} else {
			acct.TokenValid = true
			validEmails = append(validEmails, email)
			validClients[email] = client
			if !jsonMode {
				fmt.Fprintf(stdout, "  ✓ %s — token valid\n", email)
			}
		}
		accountIndex[email] = len(report.Accounts)
		report.Accounts = append(report.Accounts, acct)
	}

	// Stage 3: API access (per-account enabled services only)
	apiIssues := 0

	for _, email := range validEmails {
		if !jsonMode {
			fmt.Fprintf(stdout, "\nChecking API access for %s...\n", email)
		}

		idx := accountIndex[email]
		apiChecks := deps.buildAPIs(cfg, email)

		if res, applicable := optionalScopeCheck(email, cfg); applicable {
			report.Accounts[idx].APIs = append(report.Accounts[idx].APIs, res)
			if !res.OK {
				apiIssues++
				if !jsonMode {
					fmt.Fprintf(stdout, "  ✗ %s — %s\n", res.Name, res.Error)
				}
			} else if !jsonMode {
				fmt.Fprintf(stdout, "  ✓ %s\n", res.Name)
			}
		}

		client := validClients[email]
		if client == nil {
			var clientErr error
			client, clientErr = deps.getClient(ctx, mgr, email)
			if clientErr != nil {
				if !jsonMode {
					fmt.Fprintf(stdout, "  ✗ %s — failed to get client: %v\n", email, clientErr)
				}
				for _, check := range apiChecks {
					report.Accounts[idx].APIs = append(report.Accounts[idx].APIs, checkAPIResult{
						Name:  check.name,
						OK:    false,
						Error: clientErr.Error(),
					})
				}
				apiIssues++
				continue
			}
		}

		for _, check := range apiChecks {
			apiErr := check.checkFunc(ctx, client)
			res := checkAPIResult{Name: check.name, OK: apiErr == nil}

			if apiErr != nil {
				apiIssues++
				if check.apiID == searchConsoleAPIID {
					message, kind := classifySearchConsoleProbeError(email, apiErr)
					res.Error = message
					if kind == probeKindAPIDisabled && projectNumber != "" {
						res.HelpURL = apiEnableURL(check.apiID, projectNumber)
					}
					if !jsonMode {
						switch kind {
						case probeKindAPIDisabled:
							fmt.Fprintf(stdout, "  ✗ %s — not enabled\n", check.name)
							if res.HelpURL != "" {
								fmt.Fprintf(stdout, "    Enable at: %s\n", res.HelpURL)
							}
						case probeKindMissingScope:
							fmt.Fprintf(stdout, "  ✗ %s — missing webmasters scope\n", check.name)
							fmt.Fprintf(stdout, "    %s\n", message)
						case probeKindAuthExpired:
							fmt.Fprintf(stdout, "  ✗ %s — authentication expired\n", check.name)
							fmt.Fprintf(stdout, "    %s\n", message)
						default:
							fmt.Fprintf(stdout, "  ✗ %s — %v\n", check.name, apiErr)
						}
					}
				} else if guidance, handled := guidanceForAccessProbe(check.apiID, email); handled && (isProbeAuthExpired(apiErr) || isAPIDisabled(apiErr) || isForbidden(apiErr)) {
					if isProbeAuthExpired(apiErr) {
						res.Error = fmt.Sprintf("authentication expired or revoked — run '%s auth %s'", serverName, email)
					} else {
						res.Error = guidance
						if isAPIDisabled(apiErr) && projectNumber != "" {
							res.HelpURL = apiEnableURL(check.apiID, projectNumber)
						}
					}
					if !jsonMode {
						fmt.Fprintf(stdout, "  ✗ %s — %s\n", check.name, res.Error)
						if res.HelpURL != "" {
							fmt.Fprintf(stdout, "    Enable at: %s\n", res.HelpURL)
						}
					}
				} else if isAPIDisabled(apiErr) {
					res.Error = "API not enabled"
					if projectNumber != "" {
						res.HelpURL = apiEnableURL(check.apiID, projectNumber)
					}
					if !jsonMode {
						fmt.Fprintf(stdout, "  ✗ %s — not enabled\n", check.name)
						if res.HelpURL != "" {
							fmt.Fprintf(stdout, "    Enable at: %s\n", res.HelpURL)
						}
					}
				} else {
					res.Error = apiErr.Error()
					if !jsonMode {
						fmt.Fprintf(stdout, "  ✗ %s — %v\n", check.name, apiErr)
					}
				}
			} else if !jsonMode {
				fmt.Fprintf(stdout, "  ✓ %s\n", check.name)
			}

			report.Accounts[idx].APIs = append(report.Accounts[idx].APIs, res)
		}
	}

	totalIssues := staleCount + apiIssues
	report.Issues = totalIssues
	report.OK = totalIssues == 0

	if jsonMode {
		outputJSONTo(stdout, stderr, report)
	} else {
		fmt.Fprintln(stdout)
		if totalIssues == 0 {
			fmt.Fprintln(stdout, "All checks passed!")
		} else {
			fmt.Fprintf(stdout, "%d issue(s) found.\n", totalIssues)
		}
	}

	if totalIssues > 0 {
		return checkExitStale
	}
	return checkExitOK
}

// describeTokenCheckError classifies a GetClientForEmail failure for the check command.
//
// Expired or revoked refresh tokens (auth.ErrAuthExpired) tell the operator to
// re-authenticate. Every other failure is a transient credential or network error:
// the underlying error text is preserved, and re-authentication is mentioned only
// as a follow-up if retrying does not clear it. Returned strings add no token or
// secret material of their own.
func describeTokenCheckError(tokenErr error) (status, guidance string) {
	if errors.Is(tokenErr, auth.ErrAuthExpired) {
		return fmt.Sprintf("refresh token expired or revoked: %v", tokenErr),
			fmt.Sprintf("Run '%s auth' and sign in with this account to re-authenticate.", serverName)
	}
	return fmt.Sprintf("transient credential or network error: %v", tokenErr),
		fmt.Sprintf("Retry the check and verify network connectivity first. Run '%s auth' only if this error persists.", serverName)
}

func outputJSONTo(stdout, stderr io.Writer, report checkReport) {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		fmt.Fprintf(stderr, "error encoding JSON: %v\n", err)
	}
}

// checkConfiguration validates client_secret.json and extracts the GCP project number.
func checkConfiguration() (*auth.Manager, string, error) {
	mgr, err := auth.NewManager()
	if err != nil {
		return nil, "", err
	}

	projectNumber := extractProjectNumber(mgr.OAuthConfig().ClientID)
	return mgr, projectNumber, nil
}

// extractProjectNumber extracts the GCP project number from a client ID.
// Client IDs have the format: <project-number>-<random>.apps.googleusercontent.com
func extractProjectNumber(clientID string) string {
	if idx := strings.Index(clientID, "-"); idx > 0 {
		candidate := clientID[:idx]
		// Verify it looks like a number
		for _, c := range candidate {
			if c < '0' || c > '9' {
				return ""
			}
		}
		return candidate
	}
	return ""
}

// apiEnableURL is the Cloud Console page that enables apiID for projectNumber.
func apiEnableURL(apiID, projectNumber string) string {
	return fmt.Sprintf("https://console.developers.google.com/apis/api/%s/overview?project=%s", apiID, projectNumber)
}

// classifySearchConsoleProbeError separates three Search Console probe failures:
// an expired or revoked token, a disabled API, and a token that lacks the
// webmasters scope. Auth expiry is decided first so a 401 is never reported as
// a missing scope or a disabled API.
func classifySearchConsoleProbeError(email string, err error) (message, kind string) {
	if err == nil {
		return "", ""
	}
	if isProbeAuthExpired(err) {
		return fmt.Sprintf("authentication expired or revoked — run '%s auth %s'", serverName, email), probeKindAuthExpired
	}
	if isAPIDisabled(err) {
		return "API not enabled", probeKindAPIDisabled
	}
	if msg, ok := auth.InsufficientScopeMessage(email, searchconsole.WebmastersScope, err); ok {
		return msg, probeKindMissingScope
	}
	return err.Error(), probeKindOther
}

func guidanceForAccessProbe(apiID, email string) (string, bool) {
	switch apiID {
	case appsScriptAPIID:
		return appsscript.AccessGuidance(email), true
	case analyticsAdminAPIID:
		return analytics.AccessGuidance(email), true
	default:
		return "", false
	}
}

// isProbeAuthExpired reports token expiry or revocation seen while probing an API.
// A 403 for a missing scope or a disabled API is not expiry.
func isProbeAuthExpired(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, auth.ErrAuthExpired) {
		return true
	}
	apiErr, ok := errors.AsType[*googleapi.Error](err)
	if ok {
		return apiErr.Code == http.StatusUnauthorized
	}
	return strings.Contains(err.Error(), "invalid_grant")
}

// isAPIDisabled checks if an error indicates that a Google API is not enabled.
func isAPIDisabled(err error) bool {
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Code != 403 {
		return false
	}
	msg := apiErr.Message
	return strings.Contains(msg, "has not been used") ||
		strings.Contains(msg, "is disabled") ||
		strings.Contains(msg, "it is disabled")
}

// apiCheckFunc is a function that performs an API health check.
type apiCheckFunc[S any] func(ctx context.Context, client *http.Client) (S, error)

// makeAPICheck creates an apiCheck using a service constructor and a probe function.
// The probe returns an error if the API is unavailable or the call fails.
// If allowNotFound is true, a 404 response is treated as success (API is enabled,
// the resource simply doesn't exist).
func makeAPICheck[S any](name, service, apiID string, newSrv apiCheckFunc[S], probe func(ctx context.Context, srv S) error, allowNotFound bool) apiCheck {
	return apiCheck{
		name:    name,
		service: service,
		apiID:   apiID,
		checkFunc: func(ctx context.Context, client *http.Client) error {
			srv, err := newSrv(ctx, client)
			if err != nil {
				return fmt.Errorf("creating %s service: %w", name, err)
			}
			err = probe(ctx, srv)
			if allowNotFound && isNotFound(err) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("%s probe: %w", name, err)
			}
			return nil
		},
	}
}

// optionalScopeCheck reports whether an enabled opt-in feature's scopes for email
// are present on the stored token. applicable is false when no opt-in service is
// enabled for email. Token values are not included in the result.
func optionalScopeCheck(email string, cfg config.Config) (checkAPIResult, bool) {
	if len(auth.OptionalScopesForAccount(cfg, email)) == 0 {
		return checkAPIResult{}, false
	}
	const name = "Optional feature scopes"
	scopes, recorded, err := auth.CredentialScopes(email)
	if err != nil {
		return checkAPIResult{Name: name, Error: fmt.Sprintf("reading stored scopes: %v", err)}, true
	}
	if !recorded {
		return checkAPIResult{
			Name:  name,
			Error: fmt.Sprintf("granted scopes are not recorded, so optional feature scopes cannot be verified — run '%s auth %s'", serverName, email),
		}, true
	}
	missing := auth.MissingOptionalScopesForAccount(scopes, cfg, email)
	if len(missing) == 0 {
		return checkAPIResult{Name: name, OK: true}, true
	}
	return checkAPIResult{
		Name:  name,
		Error: fmt.Sprintf("missing %s — run '%s auth %s'", strings.Join(missing, ", "), serverName, email),
	}, true
}

// buildAPIChecks returns the global list of API checks for cfg.
func buildAPIChecks(cfg config.Config) []apiCheck {
	return filterAPIChecksByService(cfg.GlobalEnabledServices())
}

// buildAPIChecksForAccount returns the API checks applicable to email based on
// cfg.Features and the account's capability profile.
func buildAPIChecksForAccount(cfg config.Config, email string) []apiCheck {
	return filterAPIChecksByService(cfg.EnabledServicesForAccount(email))
}

func filterAPIChecksByService(enabledServices []string) []apiCheck {
	all := buildAllAPIChecks()
	out := make([]apiCheck, 0, len(all))
	for _, check := range all {
		if slices.Contains(enabledServices, check.service) {
			out = append(out, check)
		}
	}
	return out
}

func buildAllAPIChecks() []apiCheck {
	return []apiCheck{
		makeAPICheck("Gmail API", "gmail", "gmail.googleapis.com",
			func(ctx context.Context, client *http.Client) (*gmail.Service, error) {
				return gmail.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *gmail.Service) error {
				_, err := srv.Users.GetProfile("me").Fields("emailAddress").Do()
				return err
			}, false),

		makeAPICheck("Google Calendar API", "calendar", "calendar-json.googleapis.com",
			func(ctx context.Context, client *http.Client) (*calendar.Service, error) {
				return calendar.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *calendar.Service) error {
				_, err := srv.CalendarList.List().MaxResults(1).Fields("items(id)").Do()
				return err
			}, false),

		makeAPICheck("Google Drive API", "drive", "drive.googleapis.com",
			func(ctx context.Context, client *http.Client) (*drive.Service, error) {
				return drive.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *drive.Service) error {
				_, err := srv.Files.List().PageSize(1).Fields("files(id)").Do()
				return err
			}, false),

		// 404 means the API is enabled (document doesn't exist, which is expected)
		makeAPICheck("Google Docs API", "docs", "docs.googleapis.com",
			func(ctx context.Context, client *http.Client) (*docs.Service, error) {
				return docs.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *docs.Service) error {
				_, err := srv.Documents.Get("_check").Fields("title").Do()
				return err
			}, true),

		// 404 means the API is enabled (spreadsheet doesn't exist, which is expected)
		makeAPICheck("Google Sheets API", "sheets", "sheets.googleapis.com",
			func(ctx context.Context, client *http.Client) (*sheets.Service, error) {
				return sheets.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *sheets.Service) error {
				_, err := srv.Spreadsheets.Get("_check").Fields("spreadsheetId").Do()
				return err
			}, true),

		makeAPICheck("Google Tasks API", "tasks", "tasks.googleapis.com",
			func(ctx context.Context, client *http.Client) (*tasks.Service, error) {
				return tasks.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *tasks.Service) error {
				_, err := srv.Tasklists.List().MaxResults(1).Do()
				return err
			}, false),

		makeAPICheck("People API (Contacts)", "contacts", "people.googleapis.com",
			func(ctx context.Context, client *http.Client) (*people.Service, error) {
				return people.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *people.Service) error {
				_, err := srv.People.Connections.List("people/me").PageSize(1).PersonFields("names").Do()
				return err
			}, false),

		makeAPICheck("Google Search Console API", "searchconsole", searchConsoleAPIID,
			func(ctx context.Context, client *http.Client) (*searchconsole.Service, error) {
				return searchconsole.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *searchconsole.Service) error {
				_, err := srv.Sites.List().Context(ctx).Do()
				return err
			}, false),

		makeAPICheck("Google Chat API", "chat", "chat.googleapis.com",
			func(ctx context.Context, client *http.Client) (*chatapi.Service, error) {
				return chatapi.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *chatapi.Service) error {
				_, err := srv.Spaces.List().PageSize(1).Context(ctx).Do()
				return err
			}, false),

		makeAPICheck("Google Meet API", "meet", "meet.googleapis.com",
			func(ctx context.Context, client *http.Client) (*meetapi.Service, error) {
				return meetapi.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *meetapi.Service) error {
				_, err := srv.ConferenceRecords.List().PageSize(1).Context(ctx).Do()
				return err
			}, false),

		makeAPICheck("Google Drive Activity API", "driveactivity", "driveactivity.googleapis.com",
			func(ctx context.Context, client *http.Client) (*daapi.Service, error) {
				return daapi.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *daapi.Service) error {
				_, err := srv.Activity.Query(&daapi.QueryDriveActivityRequest{PageSize: 1}).Context(ctx).Do()
				return err
			}, false),

		{
			name:      "Google Apps Script API",
			service:   "appsscript",
			apiID:     appsScriptAPIID,
			checkFunc: appsScriptProbe,
		},

		makeAPICheck("Google Analytics Admin API", "analytics", analyticsAdminAPIID,
			func(ctx context.Context, client *http.Client) (*analyticsadmin.Service, error) {
				return analyticsadmin.NewService(ctx, option.WithHTTPClient(client))
			},
			func(ctx context.Context, srv *analyticsadmin.Service) error {
				_, err := srv.AccountSummaries.List().PageSize(1).Context(ctx).Do()
				return err
			}, false),
	}
}

// appsScriptProbe treats a 404 or 400 for a synthetic project id as success:
// the API answered, and the id is not a real project. A disabled API or a
// missing per-account toggle returns 403.
func appsScriptProbe(ctx context.Context, client *http.Client) error {
	srv, err := scriptapi.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return fmt.Errorf("creating Google Apps Script API service: %w", err)
	}
	_, err = srv.Projects.Get("gsuitemcpapicheck000000000000000").Context(ctx).Do()
	if err == nil || isNotFound(err) || isBadRequest(err) {
		return nil
	}
	return fmt.Errorf("Google Apps Script API probe: %w", err)
}

func isForbidden(err error) bool {
	apiErr, ok := errors.AsType[*googleapi.Error](err)
	return ok && apiErr.Code == http.StatusForbidden
}

func isBadRequest(err error) bool {
	apiErr, ok := errors.AsType[*googleapi.Error](err)
	return ok && apiErr.Code == http.StatusBadRequest
}

// isNotFound checks if an error is a 404 Not Found response.
func isNotFound(err error) bool {
	var apiErr *googleapi.Error
	return errors.As(err, &apiErr) && apiErr.Code == 404
}
