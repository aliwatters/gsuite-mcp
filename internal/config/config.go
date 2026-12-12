// Package config provides configuration management for gsuite-mcp.
// Uses dynamic account discovery - no pre-configuration required.
package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// DefaultOAuthPort is the default port used for the OAuth callback server.
const DefaultOAuthPort = 38917

// configFileMode restricts config.json to owner-only access (matches credential files).
// Config may contain organizational metadata (drive access rules, sheet IDs, feature flags).
const configFileMode = 0600

var accountEmailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9](?:[A-Za-z0-9\-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9\-]{0,61}[A-Za-z0-9])?)+$`)

// DriveAccess configures which shared drives are accessible via MCP tools.
// Set either Allowed (allowlist) or Blocked (blocklist), not both.
// My Drive is always accessible. If neither is set, all drives are accessible.
type DriveAccess struct {
	Allowed []string `json:"allowed,omitempty"` // Only these shared drives + My Drive
	Blocked []string `json:"blocked,omitempty"` // Everything except these shared drives
}

// CitationIndex maps an index name to its backing Sheet ID.
type CitationIndex struct {
	SheetID string `json:"sheet_id"`
}

// CitationConfig holds citation/large-doc-indexing settings.
type CitationConfig struct {
	Indexes map[string]CitationIndex `json:"indexes,omitempty"`
}

// Features holds feature flags. Chat, Meet, Drive Activity, Apps Script, and
// Analytics default to off so existing tokens keep working without a new consent screen.
type Features struct {
	LargeDocIndexing bool `json:"large_doc_indexing,omitempty"`
	Chat             bool `json:"chat,omitempty"`
	Meet             bool `json:"meet,omitempty"`
	DriveActivity    bool `json:"drive_activity,omitempty"`
	AppsScript       bool `json:"apps_script,omitempty"`
	Analytics        bool `json:"analytics,omitempty"`
}

// Config holds the application configuration loaded from config.json.
type Config struct {
	OAuthPort int `json:"oauth_port"`
	// DefaultAccount is the mailbox used when a call omits account.
	// Empty means the alphabetically first authenticated account.
	// auth sets it only to keep that mailbox when a new account is added.
	DefaultAccount string                    `json:"default_account,omitempty"`
	DriveAccess    *DriveAccess              `json:"drive_access,omitempty"`
	Features       *Features                 `json:"features,omitempty"`
	Citation       *CitationConfig           `json:"citation,omitempty"`
	Accounts       map[string]AccountProfile `json:"accounts,omitzero"`
}

// Validate checks the configuration for errors.
func (c Config) Validate() error {
	if c.DriveAccess != nil && len(c.DriveAccess.Allowed) > 0 && len(c.DriveAccess.Blocked) > 0 {
		return fmt.Errorf("drive_access: cannot set both 'allowed' and 'blocked' — choose one mode")
	}
	if err := c.validateAccounts(); err != nil {
		return err
	}
	return nil
}

// ConfigPath returns the path to config.json.
func ConfigPath() string {
	return filepath.Join(DefaultConfigDir(), "config.json")
}

// LoadConfig loads config from the default config.json path.
func LoadConfig() (Config, error) {
	return loadConfigFromPath(ConfigPath())
}

// loadConfigFromPath loads config from the given path.
// Returns default Config if the file doesn't exist (config.json is optional).
func loadConfigFromPath(path string) (Config, error) {
	cfg := Config{OAuthPort: DefaultOAuthPort}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("reading config: %w", err)
	}

	var fileCfg Config
	if err := json.Unmarshal(data, &fileCfg); err != nil {
		return cfg, fmt.Errorf("parsing config.json: %w", err)
	}

	if fileCfg.OAuthPort == 0 {
		fileCfg.OAuthPort = DefaultOAuthPort
	}

	if fileCfg.Accounts != nil {
		canon, err := canonicalizeAccounts(fileCfg.Accounts)
		if err != nil {
			return cfg, fmt.Errorf("invalid config: %w", err)
		}
		fileCfg.Accounts = canon
	}

	if err := fileCfg.Validate(); err != nil {
		return cfg, fmt.Errorf("invalid config: %w", err)
	}

	return fileCfg, nil
}

// WriteDefaultConfig creates config.json with defaults if it doesn't already exist.
// Returns true if the file was created, false if it already existed.
func WriteDefaultConfig() (bool, error) {
	return writeDefaultConfigTo(ConfigPath())
}

// writeDefaultConfigTo creates config.json at the given path with defaults.
// Returns true if the file was created, false if it already existed.
// If the file exists with broader permissions than configFileMode, they are tightened.
func writeDefaultConfigTo(path string) (bool, error) {
	if info, err := os.Stat(path); err == nil {
		// File exists — tighten permissions if broader than configFileMode.
		if mode := info.Mode().Perm(); mode&^configFileMode != 0 {
			log.Printf("config: tightening %s permissions from %04o to %04o", path, mode, configFileMode)
			if chmodErr := os.Chmod(path, configFileMode); chmodErr != nil {
				return false, fmt.Errorf("tightening config.json permissions: %w", chmodErr)
			}
		}
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("checking config.json: %w", err)
	}

	cfg := Config{OAuthPort: DefaultOAuthPort}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return false, fmt.Errorf("marshaling default config: %w", err)
	}
	data = append(data, '\n')

	if err := os.WriteFile(path, data, configFileMode); err != nil {
		return false, fmt.Errorf("writing config.json: %w", err)
	}

	return true, nil
}

// configDirOverride is set by SetConfigDir to use a custom config directory.
var configDirOverride string

// SetConfigDir overrides the default config directory.
// All path functions (ConfigPath, ClientSecretPath, CredentialsDir, etc.)
// derive from DefaultConfigDir, so they automatically respect this override.
func SetConfigDir(dir string) {
	configDirOverride = dir
}

// DefaultConfigDir returns the default configuration directory.
func DefaultConfigDir() string {
	if configDirOverride != "" {
		return configDirOverride
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gsuite-mcp")
}

// CredentialsDir returns the credentials directory path.
func CredentialsDir() string {
	return filepath.Join(DefaultConfigDir(), "credentials")
}

// ClientSecretPath returns the OAuth client secret file path.
func ClientSecretPath() string {
	return filepath.Join(DefaultConfigDir(), "client_secret.json")
}

// CredentialPathForEmail returns the credential file path for an email address.
func CredentialPathForEmail(email string) string {
	path, err := credentialPathForEmail(email)
	if err != nil {
		return ""
	}
	return path
}

// ValidateAccount checks that an account identifier is a plausible email address,
// not a filesystem path.
func ValidateAccount(email string) error {
	if email == "" {
		return fmt.Errorf("account is required")
	}
	if strings.ContainsRune(email, 0) {
		return fmt.Errorf("account must not contain NUL bytes")
	}
	if filepath.IsAbs(email) {
		return fmt.Errorf("account must be an email address, not an absolute path")
	}
	if filepath.Base(email) != email || strings.Contains(email, `\`) {
		return fmt.Errorf("account must not contain path separators")
	}
	if !accountEmailPattern.MatchString(email) {
		return fmt.Errorf("account must be a valid email address")
	}
	if _, err := credentialPathForEmail(email); err != nil {
		return err
	}
	return nil
}

func credentialPathForEmail(email string) (string, error) {
	base := filepath.Base(email)
	if base == "." || base == string(filepath.Separator) || strings.ContainsRune(base, 0) {
		return "", fmt.Errorf("invalid account credential path")
	}

	credentialsDir, err := filepath.Abs(filepath.Clean(CredentialsDir()))
	if err != nil {
		return "", fmt.Errorf("resolving credentials dir: %w", err)
	}
	path, err := filepath.Abs(filepath.Clean(filepath.Join(credentialsDir, base+".json")))
	if err != nil {
		return "", fmt.Errorf("resolving credential path: %w", err)
	}
	rel, err := filepath.Rel(credentialsDir, path)
	if err != nil {
		return "", fmt.Errorf("checking credential path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("credential path escapes credentials dir")
	}
	return path, nil
}

// EnsureConfigDir creates the configuration directory if it doesn't exist.
func EnsureConfigDir() error {
	if err := os.MkdirAll(CredentialsDir(), 0700); err != nil {
		return fmt.Errorf("creating config dir %s: %w", CredentialsDir(), err)
	}
	return nil
}

// GetAuthenticatedEmails returns a list of all emails with saved credentials.
// Returns emails sorted alphabetically.
func GetAuthenticatedEmails() ([]string, error) {
	entries, err := os.ReadDir(CredentialsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading credentials dir: %w", err)
	}

	var emails []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if filepath.Ext(name) != ".json" {
			continue
		}
		// Extract email from filename (format: email.json)
		email := name[:len(name)-5]
		if email != "" {
			emails = append(emails, email)
		}
	}
	sort.Strings(emails)
	return emails, nil
}

// HasCredentialsForEmail checks if credentials exist for an email.
func HasCredentialsForEmail(email string) bool {
	path := CredentialPathForEmail(email)
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// GetDefaultEmail returns the account used when a call omits account.
// Blocked and disabled accounts are skipped. A default_account value in config.json
// wins when that mailbox is active and has credentials. Otherwise the alphabetically
// first active authenticated email is used.
func GetDefaultEmail() string {
	emails, err := GetAuthenticatedEmails()
	if err != nil || len(emails) == 0 {
		return ""
	}
	cfg, err := LoadConfig()
	if err != nil {
		log.Printf("config: GetDefaultEmail: loading config: %v", err)
		return ""
	}
	activeEmails := make([]string, 0, len(emails))
	for _, email := range emails {
		if cfg.IsAccountActive(email) {
			activeEmails = append(activeEmails, email)
		}
	}
	if len(activeEmails) == 0 {
		return ""
	}
	if pinned := matchAuthenticatedEmail(cfg.DefaultAccount, activeEmails); pinned != "" {
		return pinned
	}
	return activeEmails[0]
}

// matchAuthenticatedEmail returns the on-disk spelling of want when it matches
// an authenticated account, ignoring surrounding space and case.
func matchAuthenticatedEmail(want string, emails []string) string {
	want = strings.TrimSpace(want)
	if want == "" {
		return ""
	}
	for _, email := range emails {
		if strings.EqualFold(email, want) {
			return email
		}
	}
	return ""
}

// PinDefaultAccount records email as default_account when no configured pin
// resolves to a saved mailbox. Other config.json keys are preserved. Auth calls
// this before it writes a new mailbox so the effective default stays the same.
func PinDefaultAccount(email string) error {
	if err := ValidateAccount(email); err != nil {
		return err
	}
	if err := EnsureConfigDir(); err != nil {
		return err
	}

	path := ConfigPath()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reading config: %w", err)
	}

	root := map[string]json.RawMessage{}
	if strings.TrimSpace(string(data)) != "" {
		if err := json.Unmarshal(data, &root); err != nil {
			return fmt.Errorf("parsing config.json: %w", err)
		}
	}

	if raw, present := root["default_account"]; present {
		var existing string
		if err := json.Unmarshal(raw, &existing); err != nil {
			return fmt.Errorf("decoding config.json default_account: %w", err)
		}
		if strings.TrimSpace(existing) != "" {
			emails, err := GetAuthenticatedEmails()
			if err != nil {
				return err
			}
			if matchAuthenticatedEmail(existing, emails) != "" {
				return nil
			}
		}
	}

	if root == nil {
		root = make(map[string]json.RawMessage)
	}
	pin, err := json.Marshal(email)
	if err != nil {
		return fmt.Errorf("marshaling default account: %w", err)
	}
	root["default_account"] = pin
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling config.json: %w", err)
	}
	out = append(out, '\n')
	return writeConfigAtomic(path, out)
}

// writeConfigAtomic replaces path with data, mode 0600, via a temp file in the same directory.
func writeConfigAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.json")
	if err != nil {
		return fmt.Errorf("creating config temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(configFileMode); err != nil {
		tmp.Close()
		return fmt.Errorf("setting config permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing config temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing config temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replacing config.json: %w", err)
	}
	return nil
}
