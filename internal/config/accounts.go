package config

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Account status constants for AccountProfile.Status.
const (
	AccountStatusActive   = "active"
	AccountStatusBlocked  = "blocked"
	AccountStatusDisabled = "disabled"
)

// AccountProfile configures per-account status and service capability restrictions.
// Either Services (allowlist) or ExcludeServices (denylist) may be set, not both.
type AccountProfile struct {
	Status          string   `json:"status,omitempty"`
	Reason          string   `json:"reason,omitempty"`
	Services        []string `json:"services,omitzero"`
	ExcludeServices []string `json:"exclude_services,omitzero"`
}

// IsEmpty reports whether all fields on the profile are unset.
func (p AccountProfile) IsEmpty() bool {
	return p.Status == "" && p.Reason == "" && len(p.Services) == 0 && len(p.ExcludeServices) == 0
}

// defaultServiceKeys lists the default-enabled service keys in DefaultScopes order.
var defaultServiceKeys = []string{
	"gmail",
	"calendar",
	"docs",
	"tasks",
	"drive",
	"sheets",
	"slides",
	"forms",
	"contacts",
	"searchconsole",
}

// optionalServiceKeys lists opt-in service keys in OptionalScopes order.
var optionalServiceKeys = []string{
	"chat",
	"meet",
	"driveactivity",
	"appsscript",
	"analytics",
}

// KnownServices returns a copy of all valid per-account service keys.
// "identity" is always implicit and is not a selectable service key.
func KnownServices() []string {
	return slices.Concat(defaultServiceKeys, optionalServiceKeys)
}

// IsKnownService reports whether service is a recognized per-account service key.
func IsKnownService(service string) bool {
	return slices.Contains(defaultServiceKeys, service) || slices.Contains(optionalServiceKeys, service)
}

// CanonicalEmail returns the trimmed, lowercased form of an account email.
func CanonicalEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// ValidateServiceList validates a slice of service keys against KnownServices.
func ValidateServiceList(services []string) error {
	for _, svc := range services {
		if svc == "" {
			return fmt.Errorf("service name cannot be empty")
		}
		if svc == "identity" {
			return fmt.Errorf("%q is always implicit and cannot be listed in services or exclude_services", svc)
		}
		if !IsKnownService(svc) {
			return fmt.Errorf("unknown service %q (valid services: %s)", svc, strings.Join(KnownServices(), ", "))
		}
	}
	return nil
}

// ParseServiceList parses a comma-separated list of service keys from CLI input,
// trimming whitespace, lowercasing, deduplicating, and validating against KnownServices.
func ParseServiceList(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("service list cannot be empty (valid services: %s)", strings.Join(KnownServices(), ", "))
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		svc := strings.ToLower(strings.TrimSpace(part))
		if svc == "" {
			return nil, fmt.Errorf("service list contains an empty entry in %q", raw)
		}
		if !slices.Contains(out, svc) {
			out = append(out, svc)
		}
	}
	if err := ValidateServiceList(out); err != nil {
		return nil, err
	}
	return out, nil
}

func canonicalizeAccounts(accounts map[string]AccountProfile) (map[string]AccountProfile, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	out := make(map[string]AccountProfile, len(accounts))
	for _, origKey := range slices.Sorted(maps.Keys(accounts)) {
		canon := CanonicalEmail(origKey)
		if canon == "" {
			return nil, fmt.Errorf("accounts: account key cannot be empty")
		}
		if _, exists := out[canon]; exists {
			return nil, fmt.Errorf("accounts: duplicate entry for %q after canonicalization (collides with %q)", canon, origKey)
		}
		if canon != origKey {
			log.Printf("config: canonicalized account key %q to %q", origKey, canon)
		}
		out[canon] = accounts[origKey]
	}
	return out, nil
}

func (c Config) validateAccounts() error {
	if len(c.Accounts) == 0 {
		return nil
	}
	seen := make(map[string]string, len(c.Accounts))
	for _, origKey := range slices.Sorted(maps.Keys(c.Accounts)) {
		canon := CanonicalEmail(origKey)
		if err := ValidateAccount(canon); err != nil {
			return fmt.Errorf("accounts[%q]: %w", origKey, err)
		}
		if prev, exists := seen[canon]; exists {
			return fmt.Errorf("accounts: duplicate entry for %q (keys %q and %q)", canon, prev, origKey)
		}
		seen[canon] = origKey

		profile := c.Accounts[origKey]
		switch profile.Status {
		case "", AccountStatusActive, AccountStatusBlocked, AccountStatusDisabled:
		default:
			return fmt.Errorf("accounts[%q]: invalid status %q (must be %q, %q, or %q)", origKey, profile.Status, AccountStatusActive, AccountStatusBlocked, AccountStatusDisabled)
		}
		if len(profile.Services) > 0 && len(profile.ExcludeServices) > 0 {
			return fmt.Errorf("accounts[%q]: cannot set both 'services' and 'exclude_services' — choose one mode", origKey)
		}
		if err := ValidateServiceList(profile.Services); err != nil {
			return fmt.Errorf("accounts[%q].services: %w", origKey, err)
		}
		if err := ValidateServiceList(profile.ExcludeServices); err != nil {
			return fmt.Errorf("accounts[%q].exclude_services: %w", origKey, err)
		}
	}
	return nil
}

// AccountProfileFor returns the configured profile for email using case-insensitive matching.
func (c Config) AccountProfileFor(email string) (AccountProfile, bool) {
	canon := CanonicalEmail(email)
	if canon == "" || len(c.Accounts) == 0 {
		return AccountProfile{}, false
	}
	if p, ok := c.Accounts[canon]; ok {
		return p, true
	}
	for _, k := range slices.Sorted(maps.Keys(c.Accounts)) {
		if CanonicalEmail(k) == canon {
			return c.Accounts[k], true
		}
	}
	return AccountProfile{}, false
}

// AccountStatus returns the effective status ("active", "blocked", or "disabled")
// and reason for email. Accounts omitted from config.json default to "active".
func (c Config) AccountStatus(email string) (status, reason string) {
	profile, ok := c.AccountProfileFor(email)
	if !ok || profile.Status == "" {
		return AccountStatusActive, ""
	}
	return profile.Status, profile.Reason
}

// IsAccountActive reports whether email is active (not blocked or disabled).
func (c Config) IsAccountActive(email string) bool {
	status, _ := c.AccountStatus(email)
	return status == AccountStatusActive
}

// GlobalEnabledServices returns the default services plus any feature-flagged
// services enabled in c.Features.
func (c Config) GlobalEnabledServices() []string {
	services := slices.Clone(defaultServiceKeys)
	if c.Features == nil {
		return services
	}
	if c.Features.Chat {
		services = append(services, "chat")
	}
	if c.Features.Meet {
		services = append(services, "meet")
	}
	if c.Features.DriveActivity {
		services = append(services, "driveactivity")
	}
	if c.Features.AppsScript {
		services = append(services, "appsscript")
	}
	if c.Features.Analytics {
		services = append(services, "analytics")
	}
	return services
}

// EnabledServicesForAccount returns the effective enabled service keys for email,
// respecting the account's Services allowlist or ExcludeServices denylist and c.Features.
func (c Config) EnabledServicesForAccount(email string) []string {
	profile, ok := c.AccountProfileFor(email)
	if ok && len(profile.Services) > 0 {
		return canonicalServiceOrder(profile.Services)
	}
	services := c.GlobalEnabledServices()
	if ok && len(profile.ExcludeServices) > 0 {
		filtered := make([]string, 0, len(services))
		for _, svc := range services {
			if !slices.Contains(profile.ExcludeServices, svc) {
				filtered = append(filtered, svc)
			}
		}
		return filtered
	}
	return services
}

func canonicalServiceOrder(services []string) []string {
	known := KnownServices()
	out := make([]string, 0, len(services))
	for _, svc := range known {
		if slices.Contains(services, svc) {
			out = append(out, svc)
		}
	}
	return out
}

// AccountAllowsService reports whether email is active and permitted to access service.
// When disallowed, it returns a clear non-empty reason.
func (c Config) AccountAllowsService(email, service string) (bool, string) {
	status, reason := c.AccountStatus(email)
	if status != AccountStatusActive {
		if reason != "" {
			return false, fmt.Sprintf("account %s is %s (%s)", email, status, reason)
		}
		return false, fmt.Sprintf("account %s is %s", email, status)
	}
	enabled := c.EnabledServicesForAccount(email)
	if slices.Contains(enabled, service) {
		return true, ""
	}
	return false, fmt.Sprintf("service %q is disabled for account %s; enabled services: [%s]", service, email, strings.Join(enabled, ", "))
}

// ConfiguredAccounts returns the sorted list of canonical emails in c.Accounts.
func (c Config) ConfiguredAccounts() []string {
	if len(c.Accounts) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(c.Accounts))
	for k := range c.Accounts {
		if canon := CanonicalEmail(k); canon != "" {
			seen[canon] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// SaveConfig validates and atomically writes cfg to ConfigPath() with mode 0600.
func SaveConfig(cfg Config) error {
	return saveConfigToPath(ConfigPath(), cfg)
}

func saveConfigToPath(path string, cfg Config) error {
	if cfg.Accounts != nil {
		canon, err := canonicalizeAccounts(cfg.Accounts)
		if err != nil {
			return fmt.Errorf("invalid config: %w", err)
		}
		cfg.Accounts = canon
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling config.json: %w", err)
	}
	data = append(data, '\n')
	return writeConfigAtomic(path, data)
}

// UpdateAccountProfile loads config.json, mutates the profile for email, validates,
// and atomically persists config.json (mode 0600) while preserving unrelated JSON keys.
func UpdateAccountProfile(email string, updateFn func(*AccountProfile)) error {
	return updateAccountProfileAt(ConfigPath(), email, updateFn)
}

func updateAccountProfileAt(path, email string, updateFn func(*AccountProfile)) error {
	canon := CanonicalEmail(email)
	if err := ValidateAccount(canon); err != nil {
		return err
	}

	existingCfg, err := loadConfigFromPath(path)
	if err != nil {
		return err
	}

	rawData, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reading config: %w", err)
	}

	root := map[string]json.RawMessage{}
	if trimmed := strings.TrimSpace(string(rawData)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(rawData, &root); err != nil {
			return fmt.Errorf("parsing config.json: %w", err)
		}
	}
	if root == nil {
		root = make(map[string]json.RawMessage)
	}

	accounts := maps.Clone(existingCfg.Accounts)
	if accounts == nil {
		accounts = make(map[string]AccountProfile)
	}
	profile := accounts[canon]
	updateFn(&profile)
	if profile.IsEmpty() {
		delete(accounts, canon)
	} else {
		accounts[canon] = profile
	}

	existingCfg.Accounts = accounts
	if err := existingCfg.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	if len(accounts) == 0 {
		delete(root, "accounts")
	} else {
		encoded, err := json.Marshal(accounts)
		if err != nil {
			return fmt.Errorf("marshaling accounts: %w", err)
		}
		root["accounts"] = encoded
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling config.json: %w", err)
	}
	out = append(out, '\n')
	return writeConfigAtomic(path, out)
}

// SetAccountBlocked marks email as blocked with an optional reason in config.json.
func SetAccountBlocked(email, reason string) error {
	return setAccountBlockedAt(ConfigPath(), email, reason)
}

func setAccountBlockedAt(path, email, reason string) error {
	return updateAccountProfileAt(path, email, func(p *AccountProfile) {
		p.Status = AccountStatusBlocked
		p.Reason = strings.TrimSpace(reason)
	})
}

// SetAccountUnblocked clears blocked/disabled status and reason for email in config.json,
// preserving any configured service allowlist or denylist.
// Returns true if the account previously had a non-active status.
func SetAccountUnblocked(email string) (bool, error) {
	return setAccountUnblockedAt(ConfigPath(), email)
}

func setAccountUnblockedAt(path, email string) (bool, error) {
	canon := CanonicalEmail(email)
	if err := ValidateAccount(canon); err != nil {
		return false, err
	}
	existingCfg, err := loadConfigFromPath(path)
	if err != nil {
		return false, err
	}
	existingProfile, ok := existingCfg.AccountProfileFor(canon)
	if !ok || (existingProfile.Status != AccountStatusBlocked && existingProfile.Status != AccountStatusDisabled && existingProfile.Reason == "") {
		return false, nil
	}

	var changed bool
	err = updateAccountProfileAt(path, canon, func(p *AccountProfile) {
		if p.Status == AccountStatusBlocked || p.Status == AccountStatusDisabled {
			changed = true
		}
		p.Status = ""
		p.Reason = ""
	})
	return changed, err
}

// SetAccountServices updates the per-account service allowlist or denylist in config.json,
// optionally unblocking the account at the same time.
func SetAccountServices(email string, services, excludeServices []string, unblock bool) error {
	return setAccountServicesAt(ConfigPath(), email, services, excludeServices, unblock)
}

func setAccountServicesAt(path, email string, services, excludeServices []string, unblock bool) error {
	if len(services) > 0 && len(excludeServices) > 0 {
		return fmt.Errorf("cannot specify both 'services' and 'exclude_services' — choose one mode")
	}
	return updateAccountProfileAt(path, email, func(p *AccountProfile) {
		if len(services) > 0 {
			p.Services = slices.Clone(services)
			p.ExcludeServices = nil
		} else if len(excludeServices) > 0 {
			p.ExcludeServices = slices.Clone(excludeServices)
			p.Services = nil
		}
		if unblock {
			p.Status = ""
			p.Reason = ""
		}
	})
}
