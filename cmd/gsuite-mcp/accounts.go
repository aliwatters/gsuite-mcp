package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
	"github.com/aliwatters/gsuite-mcp/internal/config"
)

type authOptions struct {
	email           string
	services        []string
	excludeServices []string
	servicesSet     bool
	excludeSet      bool
	unblock         bool
}

// parseAuthArgs parses `gsuite-mcp auth [email] [--services s1,s2 | --exclude-services s1,s2] [--unblock]`,
// accepting flags either before or after the optional positional email.
func parseAuthArgs(args []string) (authOptions, error) {
	var opts authOptions
	usage := fmt.Sprintf("usage: %s auth [email] [--services s1,s2 | --exclude-services s1,s2] [--unblock]", serverName)

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--services":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--services requires a comma-separated list of service names\n%s", usage)
			}
			i++
			svcs, err := config.ParseServiceList(args[i])
			if err != nil {
				return opts, fmt.Errorf("--services: %w", err)
			}
			opts.services = svcs
			opts.servicesSet = true
		case strings.HasPrefix(arg, "--services="):
			val := strings.TrimPrefix(arg, "--services=")
			svcs, err := config.ParseServiceList(val)
			if err != nil {
				return opts, fmt.Errorf("--services: %w", err)
			}
			opts.services = svcs
			opts.servicesSet = true
		case arg == "--exclude-services":
			if i+1 >= len(args) {
				return opts, fmt.Errorf("--exclude-services requires a comma-separated list of service names\n%s", usage)
			}
			i++
			svcs, err := config.ParseServiceList(args[i])
			if err != nil {
				return opts, fmt.Errorf("--exclude-services: %w", err)
			}
			opts.excludeServices = svcs
			opts.excludeSet = true
		case strings.HasPrefix(arg, "--exclude-services="):
			val := strings.TrimPrefix(arg, "--exclude-services=")
			svcs, err := config.ParseServiceList(val)
			if err != nil {
				return opts, fmt.Errorf("--exclude-services: %w", err)
			}
			opts.excludeServices = svcs
			opts.excludeSet = true
		case arg == "--unblock":
			opts.unblock = true
		case strings.HasPrefix(arg, "-"):
			return opts, fmt.Errorf("unknown flag %q\n%s", arg, usage)
		default:
			if opts.email != "" {
				return opts, fmt.Errorf("unexpected extra argument %q\n%s", arg, usage)
			}
			if err := config.ValidateAccount(arg); err != nil {
				return opts, err
			}
			opts.email = arg
		}
	}

	if opts.servicesSet && opts.excludeSet {
		return opts, fmt.Errorf("cannot specify both --services and --exclude-services")
	}
	if opts.email == "" && (opts.servicesSet || opts.excludeSet || opts.unblock) {
		return opts, fmt.Errorf("account email is required when using --services, --exclude-services, or --unblock\n%s", usage)
	}
	return opts, nil
}

func resolveAuthPlan(opts authOptions, cfg config.Config) ([]string, error) {
	if opts.email != "" {
		status, reason := cfg.AccountStatus(opts.email)
		if (status == config.AccountStatusBlocked || status == config.AccountStatusDisabled) && !opts.unblock {
			if reason != "" {
				return nil, fmt.Errorf("account %s is %s (%s) — pass --unblock to re-authenticate or run '%s accounts unblock %s'", opts.email, status, reason, serverName, opts.email)
			}
			return nil, fmt.Errorf("account %s is %s — pass --unblock to re-authenticate or run '%s accounts unblock %s'", opts.email, status, serverName, opts.email)
		}
	}

	switch {
	case opts.servicesSet:
		return auth.ScopesForServices(opts.services)
	case opts.excludeSet:
		global := cfg.GlobalEnabledServices()
		filtered := make([]string, 0, len(global))
		for _, svc := range global {
			if !slices.Contains(opts.excludeServices, svc) {
				filtered = append(filtered, svc)
			}
		}
		return auth.ScopesForServices(filtered)
	case opts.email != "":
		if _, ok := cfg.AccountProfileFor(opts.email); ok {
			return auth.ScopesForAccount(cfg, opts.email)
		}
		return nil, nil
	default:
		return nil, nil
	}
}

func applyAuthConfigUpdate(savedEmail string, opts authOptions) error {
	if !opts.servicesSet && !opts.excludeSet && !opts.unblock {
		return nil
	}
	return config.SetAccountServices(savedEmail, opts.services, opts.excludeServices, opts.unblock)
}

// collectKnownAccounts returns the sorted union of credentialed accounts and
// configured accounts in cfg, deduplicated case-insensitively while preserving
// existing credential filename casing when present.
func collectKnownAccounts(cfg config.Config, tokenEmails []string) []string {
	seen := make(map[string]string)
	for _, email := range tokenEmails {
		canon := config.CanonicalEmail(email)
		if canon == "" {
			continue
		}
		if _, exists := seen[canon]; !exists {
			seen[canon] = email
		}
	}
	for _, canon := range cfg.ConfiguredAccounts() {
		if _, exists := seen[canon]; !exists {
			seen[canon] = canon
		}
	}
	out := make([]string, 0, len(seen))
	for _, canon := range slices.Sorted(maps.Keys(seen)) {
		out = append(out, seen[canon])
	}
	return out
}

// accountInfo holds per-account display information for the accounts command.
type accountInfo struct {
	Email    string   `json:"email"`
	Status   string   `json:"status"`
	Reason   string   `json:"reason,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Services []string `json:"services,omitempty"`
}

// accountTokenStatusFunc checks live token health for an active credentialed account.
type accountTokenStatusFunc func(ctx context.Context, mgr *auth.Manager, email string) error

func defaultAccountTokenStatus(ctx context.Context, mgr *auth.Manager, email string) error {
	_, err := mgr.GetClientForEmail(ctx, email)
	return err
}

func runAccountsWithIO(args []string, stdout, stderr io.Writer) int {
	return runAccountsWithDeps(args, stdout, stderr, auth.NewManager, defaultAccountTokenStatus)
}

func runAccountsWithDeps(
	args []string,
	stdout, stderr io.Writer,
	newMgr func() (*auth.Manager, error),
	checkToken accountTokenStatusFunc,
) int {
	if len(args) > 0 {
		switch args[0] {
		case "block":
			return runAccountsBlock(args[1:], stdout, stderr)
		case "unblock":
			return runAccountsUnblock(args[1:], stdout, stderr)
		}
	}

	jsonMode := false
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonMode = true
		default:
			fmt.Fprintf(stderr, "Error: unknown argument %q\nusage: %s accounts [--json] | accounts block <email> [--reason \"...\"] | accounts unblock <email>\n", arg, serverName)
			return 1
		}
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "Error loading config: %v\n", err)
		return 1
	}

	tokenEmails, err := config.GetAuthenticatedEmails()
	if err != nil {
		fmt.Fprintf(stderr, "Error reading credentials: %v\n", err)
		return 1
	}

	allEmails := collectKnownAccounts(cfg, tokenEmails)
	if len(allEmails) == 0 {
		if jsonMode {
			encodeJSON(stdout, stderr, []accountInfo{})
		} else {
			fmt.Fprintf(stdout, "No authenticated accounts found.\n")
			fmt.Fprintf(stdout, "\nRun '%s auth [email]' to authenticate a Google account.\n", serverName)
		}
		return 0
	}

	hasTokenSet := make(map[string]bool, len(tokenEmails))
	for _, e := range tokenEmails {
		hasTokenSet[config.CanonicalEmail(e)] = true
	}

	var mgr *auth.Manager
	var mgrErr error
	needsManager := false
	for _, email := range allEmails {
		if cfg.IsAccountActive(email) && hasTokenSet[config.CanonicalEmail(email)] {
			needsManager = true
			break
		}
	}
	if needsManager {
		mgr, mgrErr = newMgr()
	}

	ctx := context.Background()
	infos := make([]accountInfo, 0, len(allEmails))

	for _, email := range allEmails {
		acctStatus, reason := cfg.AccountStatus(email)
		info := accountInfo{
			Email:    email,
			Services: cfg.EnabledServicesForAccount(email),
		}
		if acctStatus == config.AccountStatusBlocked || acctStatus == config.AccountStatusDisabled {
			info.Status = acctStatus
			info.Reason = reason
			infos = append(infos, info)
			continue
		}

		if !hasTokenSet[config.CanonicalEmail(email)] {
			info.Status = "error"
			info.Detail = fmt.Sprintf("no credentials; run '%s auth %s'", serverName, email)
			infos = append(infos, info)
			continue
		}

		if mgrErr != nil {
			info.Status = "unknown"
			info.Detail = "cannot read client_secret.json"
			infos = append(infos, info)
			continue
		}

		clientErr := checkToken(ctx, mgr, email)
		switch {
		case clientErr == nil:
			info.Status = "valid"
		case errors.Is(clientErr, auth.ErrAuthExpired):
			info.Status = "expired"
			info.Detail = fmt.Sprintf("re-auth required: run '%s auth %s'", serverName, email)
		default:
			info.Status = "error"
			info.Detail = clientErr.Error()
		}
		infos = append(infos, info)
	}

	if jsonMode {
		encodeJSON(stdout, stderr, infos)
		return 0
	}

	fmt.Fprintf(stdout, "Accounts:\n\n")
	needsReauth := false
	for _, info := range infos {
		profileNote := formatAccountServiceSummary(cfg, info.Email)
		switch info.Status {
		case "valid":
			fmt.Fprintf(stdout, "  ✓  %s  [valid%s]\n", info.Email, profileNote)
		case "expired":
			fmt.Fprintf(stdout, "  ✗  %s  [expired — re-auth required%s]\n", info.Email, profileNote)
			needsReauth = true
		case config.AccountStatusBlocked, config.AccountStatusDisabled:
			if info.Reason != "" {
				fmt.Fprintf(stdout, "  ⊘  %s  [%s — %s%s]\n", info.Email, info.Status, info.Reason, profileNote)
			} else {
				fmt.Fprintf(stdout, "  ⊘  %s  [%s%s]\n", info.Email, info.Status, profileNote)
			}
		case "unknown":
			fmt.Fprintf(stdout, "  ?  %s  [status unknown — %s%s]\n", info.Email, info.Detail, profileNote)
		default:
			fmt.Fprintf(stdout, "  ?  %s  [error: %s%s]\n", info.Email, info.Detail, profileNote)
		}
	}

	fmt.Fprintf(stdout, "\nRun '%s auth <email>' to add another account.\n", serverName)
	if needsReauth {
		fmt.Fprintf(stdout, "Run '%s auth <email>' again for each expired account to re-authenticate.\n", serverName)
	}
	return 0
}

func formatAccountServiceSummary(cfg config.Config, email string) string {
	profile, ok := cfg.AccountProfileFor(email)
	if !ok {
		return ""
	}
	if len(profile.Services) > 0 {
		return fmt.Sprintf(" | services: %s", strings.Join(cfg.EnabledServicesForAccount(email), ", "))
	}
	if len(profile.ExcludeServices) > 0 {
		return fmt.Sprintf(" | exclude: %s", strings.Join(profile.ExcludeServices, ", "))
	}
	return ""
}

func runAccountsBlock(args []string, stdout, stderr io.Writer) int {
	usage := fmt.Sprintf("usage: %s accounts block <email> [--reason \"...\"]", serverName)
	var email, reason string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--reason":
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "Error: --reason requires a value\n%s\n", usage)
				return 1
			}
			i++
			reason = args[i]
		case strings.HasPrefix(arg, "--reason="):
			reason = strings.TrimPrefix(arg, "--reason=")
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(stderr, "Error: unknown flag %q\n%s\n", arg, usage)
			return 1
		default:
			if email != "" {
				fmt.Fprintf(stderr, "Error: unexpected argument %q\n%s\n", arg, usage)
				return 1
			}
			email = arg
		}
	}

	canon := config.CanonicalEmail(email)
	if err := config.ValidateAccount(canon); err != nil {
		fmt.Fprintf(stderr, "Error: %v\n%s\n", err, usage)
		return 1
	}

	if err := config.SetAccountBlocked(canon, reason); err != nil {
		fmt.Fprintf(stderr, "Error updating config.json: %v\n", err)
		return 1
	}
	if strings.TrimSpace(reason) != "" {
		fmt.Fprintf(stdout, "Marked %s as blocked (%s).\n", canon, strings.TrimSpace(reason))
	} else {
		fmt.Fprintf(stdout, "Marked %s as blocked.\n", canon)
	}
	return 0
}

func runAccountsUnblock(args []string, stdout, stderr io.Writer) int {
	usage := fmt.Sprintf("usage: %s accounts unblock <email>", serverName)
	var email string
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			fmt.Fprintf(stderr, "Error: unknown flag %q\n%s\n", arg, usage)
			return 1
		}
		if email != "" {
			fmt.Fprintf(stderr, "Error: unexpected argument %q\n%s\n", arg, usage)
			return 1
		}
		email = arg
	}

	canon := config.CanonicalEmail(email)
	if err := config.ValidateAccount(canon); err != nil {
		fmt.Fprintf(stderr, "Error: %v\n%s\n", err, usage)
		return 1
	}

	changed, err := config.SetAccountUnblocked(canon)
	if err != nil {
		fmt.Fprintf(stderr, "Error updating config.json: %v\n", err)
		return 1
	}
	if !changed {
		fmt.Fprintf(stdout, "%s is not blocked or disabled.\n", canon)
		return 0
	}
	fmt.Fprintf(stdout, "Unblocked %s (status reset to active).\n", canon)
	return 0
}

func encodeJSON(stdout, stderr io.Writer, v any) {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(stderr, "error encoding JSON: %v\n", err)
	}
}
