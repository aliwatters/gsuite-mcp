package auth

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

// ErrAccountBlocked indicates an account is marked blocked in config.json.
var ErrAccountBlocked = errors.New("account_blocked")

// ErrAccountDisabled indicates an account is marked disabled in config.json.
var ErrAccountDisabled = errors.New("account_disabled")

// ErrServiceNotEnabledForAccount indicates a requested Google service is excluded
// by the target account's capability profile.
var ErrServiceNotEnabledForAccount = errors.New("service_not_enabled_for_account")

// AccountStatusError describes an account policy rejection due to blocked or disabled status.
type AccountStatusError struct {
	Email   string
	Status  string
	Reason  string
	Message string // Optional override for multi-account unavailability summaries.
}

// Error formats an actionable status error naming the account, status, reason, and recovery step.
func (e *AccountStatusError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	switch e.Status {
	case config.AccountStatusBlocked:
		if e.Reason != "" {
			return fmt.Sprintf("account %s is blocked (%s) — use 'gsuite-mcp accounts unblock %s' or choose another account", e.Email, e.Reason, e.Email)
		}
		return fmt.Sprintf("account %s is blocked — use 'gsuite-mcp accounts unblock %s' or choose another account", e.Email, e.Email)
	case config.AccountStatusDisabled:
		if e.Reason != "" {
			return fmt.Sprintf("account %s is disabled (%s) — choose another account or update config.json", e.Email, e.Reason)
		}
		return fmt.Sprintf("account %s is disabled — choose another account or update config.json", e.Email)
	default:
		return fmt.Sprintf("account %s has unavailable status %q", e.Email, e.Status)
	}
}

// Unwrap returns ErrAccountBlocked or ErrAccountDisabled so callers can use errors.Is.
func (e *AccountStatusError) Unwrap() error {
	switch e.Status {
	case config.AccountStatusBlocked:
		return ErrAccountBlocked
	case config.AccountStatusDisabled:
		return ErrAccountDisabled
	default:
		return nil
	}
}

// ServiceNotEnabledError describes an account capability rejection for a disallowed service.
type ServiceNotEnabledError struct {
	Email   string
	Service string
	Enabled []string
}

// Error formats the disallowed service and lists enabled services for the account.
func (e *ServiceNotEnabledError) Error() string {
	return fmt.Sprintf("service %q is disabled for account %s (service_not_enabled_for_account); enabled services: [%s]",
		e.Service, e.Email, strings.Join(e.Enabled, ", "))
}

// Unwrap returns ErrServiceNotEnabledForAccount so callers can use errors.Is.
func (e *ServiceNotEnabledError) Unwrap() error {
	return ErrServiceNotEnabledForAccount
}

// CheckAccountStatus returns an AccountStatusError if email is marked blocked or disabled in cfg.
func CheckAccountStatus(cfg config.Config, email string) error {
	if strings.TrimSpace(email) == "" {
		return nil
	}
	canon := config.CanonicalEmail(email)
	status, reason := cfg.AccountStatus(canon)
	if status == config.AccountStatusBlocked || status == config.AccountStatusDisabled {
		log.Printf("[auth] rejected account=%s status=%s reason=%q", canon, status, reason)
		return &AccountStatusError{
			Email:  canon,
			Status: status,
			Reason: reason,
		}
	}
	return nil
}

// CheckAccountServices verifies that email is active and permitted to access every service in services.
func CheckAccountServices(cfg config.Config, email string, services ...string) error {
	if err := CheckAccountStatus(cfg, email); err != nil {
		return err
	}
	if strings.TrimSpace(email) == "" || len(services) == 0 {
		return nil
	}
	canon := config.CanonicalEmail(email)
	enabled := cfg.EnabledServicesForAccount(canon)
	for _, svc := range services {
		if svc == "" {
			continue
		}
		if !slices.Contains(enabled, svc) {
			log.Printf("[auth] rejected account=%s service=%s enabled=%v", canon, svc, enabled)
			return &ServiceNotEnabledError{
				Email:   canon,
				Service: svc,
				Enabled: enabled,
			}
		}
	}
	return nil
}

// ScopesForService returns the interactive OAuth scopes for a single known service key.
// For "gmail", delegated-only gmail.settings.sharing is omitted to match DefaultScopes.
func ScopesForService(service string) ([]string, error) {
	if service == "" || service == "identity" {
		return nil, fmt.Errorf("unknown or non-selectable service %q", service)
	}
	if !config.IsKnownService(service) {
		return nil, fmt.Errorf("unknown service %q", service)
	}
	raw, ok := ScopesByService[service]
	if !ok {
		return nil, fmt.Errorf("missing scope definition for service %q", service)
	}
	if service != "gmail" {
		return slices.Clone(raw), nil
	}
	out := make([]string, 0, len(raw))
	for _, scope := range raw {
		if scope != ScopeGmailSettingsSharing {
			out = append(out, scope)
		}
	}
	return out, nil
}

// ScopesForServices returns the deduplicated interactive OAuth scope slice for
// identity plus the specified services in canonical service order.
func ScopesForServices(services []string) ([]string, error) {
	if err := config.ValidateServiceList(services); err != nil {
		return nil, err
	}
	var scopes []string
	seen := make(map[string]struct{})
	addScope := func(scope string) {
		if _, exists := seen[scope]; exists {
			return
		}
		seen[scope] = struct{}{}
		scopes = append(scopes, scope)
	}

	for _, scope := range ScopesByService["identity"] {
		addScope(scope)
	}
	for _, svc := range config.KnownServices() {
		if !slices.Contains(services, svc) {
			continue
		}
		svcScopes, err := ScopesForService(svc)
		if err != nil {
			return nil, err
		}
		for _, scope := range svcScopes {
			addScope(scope)
		}
	}
	return scopes, nil
}

// ScopesForAccount returns the deduplicated interactive OAuth scopes required for email
// based on cfg.Features and the account's capability profile in cfg.Accounts.
// Unrestricted accounts produce the exact same slice as ScopesForConfig(cfg).
func ScopesForAccount(cfg config.Config, email string) ([]string, error) {
	return ScopesForServices(cfg.EnabledServicesForAccount(email))
}

// OptionalScopesForAccount returns the opt-in scopes (Chat, Meet, Drive Activity, Apps Script, Analytics)
// that apply to email under cfg.Features and the account's capability profile.
func OptionalScopesForAccount(cfg config.Config, email string) []string {
	enabled := cfg.EnabledServicesForAccount(email)
	var scopes []string
	for _, optSvc := range []string{"chat", "meet", "driveactivity", "appsscript", "analytics"} {
		if !slices.Contains(enabled, optSvc) {
			continue
		}
		scopes = append(scopes, ScopesByService[optSvc]...)
	}
	return scopes
}

// MissingScopesForAccount returns scopes required for email under cfg that granted does not include.
// An empty granted list returns nil, matching MissingScopes.
func MissingScopesForAccount(granted []string, cfg config.Config, email string) []string {
	required, err := ScopesForAccount(cfg, email)
	if err != nil {
		log.Printf("[oauth] missing-scope check: account=%q resolving scopes: %v", email, err)
		required = ScopesForConfig(cfg)
	}
	return missingFrom(granted, required)
}

// MissingOptionalScopesForAccount returns enabled opt-in scopes for email under cfg
// that granted does not include. An empty granted list returns nil.
func MissingOptionalScopesForAccount(granted []string, cfg config.Config, email string) []string {
	return missingFrom(granted, OptionalScopesForAccount(cfg, email))
}

// LogMissingScopesForActiveAccounts compares granted scopes against per-account required
// scopes for active stored accounts, skipping blocked and disabled accounts completely.
func LogMissingScopesForActiveAccounts() {
	emails, err := config.GetAuthenticatedEmails()
	if err != nil {
		log.Printf("[oauth] missing-scope check: listing accounts failed: %v", err)
		return
	}
	cfg, cfgErr := config.LoadConfig()
	if cfgErr != nil {
		log.Printf("[oauth] missing-scope check: loading config: %v", cfgErr)
	}
	for _, email := range emails {
		if cfgErr == nil && !cfg.IsAccountActive(email) {
			loggedMissingScopes.Delete(email)
			continue
		}
		if _, loadErr := loadTokenFromFile(email); loadErr != nil {
			log.Printf("[oauth] missing-scope check: account=%q load failed: %s", email, credentialLoadFailureSummary(loadErr))
		}
	}
}

// logMissingGrantedScopesForAccount checks missing scopes using per-account policy.
// Blocked and disabled accounts emit no missing-scope warnings.
func logMissingGrantedScopesForAccount(account string, granted []string, provenance string) {
	if account == "" {
		log.Printf("[oauth] missing-scope check: account label empty — skipped")
		return
	}

	cfg, cfgErr := config.LoadConfig()
	if cfgErr != nil {
		log.Printf("[oauth] missing-scope check: loading config: %v", cfgErr)
	} else if !cfg.IsAccountActive(account) {
		loggedMissingScopes.Delete(account)
		return
	}

	if len(granted) == 0 {
		if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == scopesNotRecorded {
			return
		}
		loggedMissingScopes.Store(account, scopesNotRecorded)
		log.Printf("[oauth] account=%q granted scopes not recorded — cannot compare with requested scopes", account)
		return
	}

	var required []string
	if cfgErr != nil {
		required = ScopesForConfig(config.Config{})
	} else {
		var err error
		required, err = ScopesForAccount(cfg, account)
		if err != nil {
			log.Printf("[oauth] missing-scope check: account=%q resolving scopes: %v", account, err)
			required = ScopesForConfig(cfg)
		}
	}

	provenance = normalizeScopeProvenance(provenance)
	missing := missingFrom(granted, required)
	if len(missing) == 0 {
		if provenance == ScopeProvenanceGranted {
			loggedMissingScopes.Delete(account)
			return
		}
		key := "unconfirmed:" + provenance
		if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == key {
			return
		}
		loggedMissingScopes.Store(account, key)
		log.Printf("[oauth] account=%q scope_provenance=%s recorded scopes are not confirmed as granted by Google — cannot verify they are complete", account, provenance)
		return
	}

	joined := strings.Join(missing, ",")
	key := joined + "|" + provenance
	if prev, ok := loggedMissingScopes.Load(account); ok && prev.(string) == key {
		return
	}
	loggedMissingScopes.Store(account, key)
	log.Printf("[oauth] account=%q scope_provenance=%s missing_scopes=%s — %s", account, provenance, joined, reauthGuidance(account))
}

// GetClientForService verifies that email is active and permits service before returning
// an authenticated HTTP client without refreshing blocked or disallowed accounts.
func (m *Manager) GetClientForService(ctx context.Context, email, service string) (*http.Client, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	target := strings.TrimSpace(email)
	if target == "" {
		target = config.GetDefaultEmail()
		if target == "" {
			if statusErr := CheckStoredAccountsUnavailable(cfg); statusErr != nil {
				return nil, statusErr
			}
			return nil, fmt.Errorf("no authenticated accounts; run 'gsuite-mcp auth' to authenticate")
		}
	}
	if service != "" {
		if err := CheckAccountServices(cfg, target, service); err != nil {
			return nil, err
		}
	} else {
		if err := CheckAccountStatus(cfg, target); err != nil {
			return nil, err
		}
	}
	return m.GetClientForEmail(ctx, target)
}

// CheckStoredAccountsUnavailable returns an AccountStatusError when stored credential
// files exist on disk but every one of them is blocked or disabled in cfg.
func CheckStoredAccountsUnavailable(cfg config.Config) error {
	emails, err := config.GetAuthenticatedEmails()
	if err != nil || len(emails) == 0 {
		return nil
	}
	for _, email := range emails {
		if cfg.IsAccountActive(email) {
			return nil
		}
	}
	if len(emails) == 1 {
		return CheckAccountStatus(cfg, emails[0])
	}
	firstStatus, firstReason := cfg.AccountStatus(emails[0])
	var parts []string
	for _, email := range emails {
		st, rsn := cfg.AccountStatus(email)
		if rsn != "" {
			parts = append(parts, fmt.Sprintf("%s (%s: %s)", email, st, rsn))
		} else {
			parts = append(parts, fmt.Sprintf("%s (%s)", email, st))
		}
	}
	log.Printf("[auth] rejected request: all authenticated accounts unavailable: %s", strings.Join(parts, "; "))
	return &AccountStatusError{
		Email:   emails[0],
		Status:  firstStatus,
		Reason:  firstReason,
		Message: fmt.Sprintf("all authenticated accounts are blocked or disabled (%s) — unblock an account or authenticate a new one", strings.Join(parts, "; ")),
	}
}
