package config

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCredentialPathForEmail(t *testing.T) {
	tests := []struct {
		email      string
		wantSuffix string
	}{
		{"test@example.com", "test@example.com.json"},
		{"user@gmail.com", "user@gmail.com.json"},
		{"work@company.org", "work@company.org.json"},
	}

	for _, tt := range tests {
		t.Run(tt.email, func(t *testing.T) {
			path := CredentialPathForEmail(tt.email)
			if !filepath.IsAbs(path) {
				t.Errorf("CredentialPathForEmail() returned non-absolute path: %s", path)
			}
			if filepath.Base(path) != tt.wantSuffix {
				t.Errorf("CredentialPathForEmail() = %s, want suffix %s", filepath.Base(path), tt.wantSuffix)
			}
		})
	}
}

func TestValidateAccount(t *testing.T) {
	tests := []struct {
		name    string
		account string
		wantErr bool
	}{
		{name: "traversal", account: "../user@example.com", wantErr: true},
		{name: "absolute path", account: filepath.Join(string(filepath.Separator), "tmp", "user@example.com"), wantErr: true},
		{name: "null byte", account: "user\x00@example.com", wantErr: true},
		{name: "empty", account: "", wantErr: true},
		{name: "valid email", account: "user.name+tag@example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateAccount(tt.account)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateAccount(%q) error = %v, wantErr %v", tt.account, err, tt.wantErr)
			}
		})
	}
}

func TestCredentialPathForEmailFailsClosed(t *testing.T) {
	origOverride := configDirOverride
	SetConfigDir(t.TempDir())
	t.Cleanup(func() { configDirOverride = origOverride })

	tests := []struct {
		name     string
		account  string
		wantBase string
		wantPath bool
	}{
		{
			name:     "traversal collapses to basename",
			account:  "../user@example.com",
			wantBase: "user@example.com.json",
			wantPath: true,
		},
		{
			name:     "absolute path collapses to basename",
			account:  filepath.Join(string(filepath.Separator), "tmp", "user@example.com"),
			wantBase: "user@example.com.json",
			wantPath: true,
		},
		{
			name:    "null byte rejected",
			account: "user\x00@example.com",
		},
		{
			name:    "empty rejected",
			account: "",
		},
		{
			name:     "valid email unchanged",
			account:  "user.name+tag@example.com",
			wantBase: "user.name+tag@example.com.json",
			wantPath: true,
		},
	}

	credentialsDir, err := filepath.Abs(filepath.Clean(CredentialsDir()))
	if err != nil {
		t.Fatalf("failed to resolve credentials dir: %v", err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := CredentialPathForEmail(tt.account)
			if !tt.wantPath {
				if path != "" {
					t.Fatalf("CredentialPathForEmail(%q) = %q, want empty", tt.account, path)
				}
				return
			}
			if path == "" {
				t.Fatalf("CredentialPathForEmail(%q) returned empty path", tt.account)
			}
			if filepath.Base(path) != tt.wantBase {
				t.Errorf("CredentialPathForEmail(%q) base = %q, want %q", tt.account, filepath.Base(path), tt.wantBase)
			}
			if !filepath.IsAbs(path) {
				t.Errorf("CredentialPathForEmail(%q) returned non-absolute path: %s", tt.account, path)
			}
			rel, err := filepath.Rel(credentialsDir, path)
			if err != nil {
				t.Fatalf("failed to compare credential path: %v", err)
			}
			if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				t.Errorf("CredentialPathForEmail(%q) escaped credentials dir: %s", tt.account, path)
			}
		})
	}
}

func TestGetAuthenticatedEmails(t *testing.T) {
	// Create temp directory structure
	tmpDir := t.TempDir()
	credDir := filepath.Join(tmpDir, "credentials")
	if err := os.MkdirAll(credDir, 0700); err != nil {
		t.Fatalf("Failed to create test dir: %v", err)
	}

	// Override the config dir for testing
	origHome := os.Getenv("HOME")
	os.Setenv("HOME", filepath.Dir(filepath.Dir(tmpDir)))
	defer os.Setenv("HOME", origHome)

	// We need to use a custom approach since the functions use hardcoded paths
	// Let's test GetAuthenticatedEmails by creating credential files in a temp location
	// and verifying the logic works correctly with our test helper

	t.Run("empty credentials dir", func(t *testing.T) {
		emails, err := getAuthenticatedEmailsFrom(credDir)
		if err != nil {
			t.Errorf("getAuthenticatedEmailsFrom() error = %v", err)
		}
		if len(emails) != 0 {
			t.Errorf("getAuthenticatedEmailsFrom() = %v, want empty", emails)
		}
	})

	t.Run("with credential files", func(t *testing.T) {
		// Create test credential files
		testEmails := []string{"alice@example.com", "bob@example.com", "charlie@example.com"}
		for _, email := range testEmails {
			path := filepath.Join(credDir, email+".json")
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatalf("Failed to create test file: %v", err)
			}
		}

		emails, err := getAuthenticatedEmailsFrom(credDir)
		if err != nil {
			t.Errorf("getAuthenticatedEmailsFrom() error = %v", err)
		}
		if len(emails) != 3 {
			t.Errorf("getAuthenticatedEmailsFrom() got %d emails, want 3", len(emails))
		}
		// Should be sorted
		if emails[0] != "alice@example.com" {
			t.Errorf("emails[0] = %s, want alice@example.com", emails[0])
		}
	})

	t.Run("ignores non-json files", func(t *testing.T) {
		// Create a non-json file
		nonJsonPath := filepath.Join(credDir, "notes.txt")
		if err := os.WriteFile(nonJsonPath, []byte("test"), 0600); err != nil {
			t.Fatalf("Failed to create test file: %v", err)
		}

		emails, err := getAuthenticatedEmailsFrom(credDir)
		if err != nil {
			t.Errorf("getAuthenticatedEmailsFrom() error = %v", err)
		}
		// Should still be 3 (from previous test), not 4
		if len(emails) != 3 {
			t.Errorf("getAuthenticatedEmailsFrom() got %d emails, want 3", len(emails))
		}
	})

	t.Run("ignores directories", func(t *testing.T) {
		// Create a subdirectory with .json suffix (edge case)
		subDir := filepath.Join(credDir, "subdir.json")
		if err := os.MkdirAll(subDir, 0700); err != nil {
			t.Fatalf("Failed to create test dir: %v", err)
		}

		emails, err := getAuthenticatedEmailsFrom(credDir)
		if err != nil {
			t.Errorf("getAuthenticatedEmailsFrom() error = %v", err)
		}
		if len(emails) != 3 {
			t.Errorf("getAuthenticatedEmailsFrom() got %d emails, want 3", len(emails))
		}
	})
}

func TestGetAuthenticatedEmailsNonexistentDir(t *testing.T) {
	emails, err := getAuthenticatedEmailsFrom("/nonexistent/path/that/does/not/exist")
	if err != nil {
		t.Errorf("getAuthenticatedEmailsFrom() should not error for nonexistent dir, got: %v", err)
	}
	if emails != nil && len(emails) != 0 {
		t.Errorf("getAuthenticatedEmailsFrom() should return nil or empty for nonexistent dir, got: %v", emails)
	}
}

func TestHasCredentialsForEmail(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a credential file
	credPath := filepath.Join(tmpDir, "exists@example.com.json")
	if err := os.WriteFile(credPath, []byte("{}"), 0600); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	t.Run("existing credentials", func(t *testing.T) {
		if !hasCredentialsAt(credPath) {
			t.Error("hasCredentialsAt() returned false for existing file")
		}
	})

	t.Run("nonexistent credentials", func(t *testing.T) {
		nonexistentPath := filepath.Join(tmpDir, "missing@example.com.json")
		if hasCredentialsAt(nonexistentPath) {
			t.Error("hasCredentialsAt() returned true for nonexistent file")
		}
	})
}

func TestGetDefaultEmail(t *testing.T) {
	tmpDir := t.TempDir()

	t.Run("empty credentials dir", func(t *testing.T) {
		email := getDefaultEmailFrom(tmpDir)
		if email != "" {
			t.Errorf("getDefaultEmailFrom() = %s, want empty string", email)
		}
	})

	t.Run("with credentials", func(t *testing.T) {
		// Create credential files
		for _, e := range []string{"zebra@example.com", "alice@example.com"} {
			path := filepath.Join(tmpDir, e+".json")
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatalf("Failed to create test file: %v", err)
			}
		}

		email := getDefaultEmailFrom(tmpDir)
		// Should return first alphabetically
		if email != "alice@example.com" {
			t.Errorf("getDefaultEmailFrom() = %s, want alice@example.com", email)
		}
	})
}

func TestLoadConfigFromPath(t *testing.T) {
	t.Run("defaults when file missing", func(t *testing.T) {
		cfg, err := loadConfigFromPath("/nonexistent/config.json")
		if err != nil {
			t.Fatalf("loadConfigFromPath() error = %v", err)
		}
		if cfg.OAuthPort != DefaultOAuthPort {
			t.Errorf("OAuthPort = %d, want %d", cfg.OAuthPort, DefaultOAuthPort)
		}
	})

	t.Run("reads oauth_port", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(path, []byte(`{"oauth_port": 9999}`), 0644); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatalf("loadConfigFromPath() error = %v", err)
		}
		if cfg.OAuthPort != 9999 {
			t.Errorf("OAuthPort = %d, want 9999", cfg.OAuthPort)
		}
	})

	t.Run("defaults for zero oauth_port", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(path, []byte(`{"oauth_port": 0}`), 0644); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatalf("loadConfigFromPath() error = %v", err)
		}
		if cfg.OAuthPort != DefaultOAuthPort {
			t.Errorf("OAuthPort = %d, want %d", cfg.OAuthPort, DefaultOAuthPort)
		}
	})

	t.Run("defaults for empty json object", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(path, []byte(`{}`), 0644); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatalf("loadConfigFromPath() error = %v", err)
		}
		if cfg.OAuthPort != DefaultOAuthPort {
			t.Errorf("OAuthPort = %d, want %d", cfg.OAuthPort, DefaultOAuthPort)
		}
	})

	t.Run("error on invalid JSON", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(path, []byte(`not json`), 0644); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		_, err := loadConfigFromPath(path)
		if err == nil {
			t.Error("loadConfigFromPath() expected error for invalid JSON")
		}
	})
}

func TestWriteDefaultConfigTo(t *testing.T) {
	t.Run("creates file", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")

		created, err := writeDefaultConfigTo(path)
		if err != nil {
			t.Fatalf("writeDefaultConfigTo() error = %v", err)
		}
		if !created {
			t.Error("writeDefaultConfigTo() returned false, want true")
		}

		// Verify it wrote valid config
		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatalf("loadConfigFromPath() error = %v", err)
		}
		if cfg.OAuthPort != DefaultOAuthPort {
			t.Errorf("OAuthPort = %d, want %d", cfg.OAuthPort, DefaultOAuthPort)
		}
	})

	t.Run("new file has 0600 permissions", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")

		if _, err := writeDefaultConfigTo(path); err != nil {
			t.Fatalf("writeDefaultConfigTo() error = %v", err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("os.Stat() error = %v", err)
		}
		if got := info.Mode().Perm(); got != configFileMode {
			t.Errorf("new config.json permissions = %04o, want %04o", got, configFileMode)
		}
	})

	t.Run("does not overwrite existing", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(path, []byte(`{"oauth_port": 5555}`), 0644); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		created, err := writeDefaultConfigTo(path)
		if err != nil {
			t.Fatalf("writeDefaultConfigTo() error = %v", err)
		}
		if created {
			t.Error("writeDefaultConfigTo() returned true, want false")
		}

		// Verify original content preserved
		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatalf("loadConfigFromPath() error = %v", err)
		}
		if cfg.OAuthPort != 5555 {
			t.Errorf("OAuthPort = %d, want 5555 (original)", cfg.OAuthPort)
		}
	})

	t.Run("tightens 0644 to 0600", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(path, []byte(`{"oauth_port": 5555}`), 0644); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		// Confirm the file starts at 0644.
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("os.Stat() error = %v", err)
		}
		if info.Mode().Perm() != 0644 {
			t.Fatalf("precondition failed: expected 0644, got %04o", info.Mode().Perm())
		}

		created, err := writeDefaultConfigTo(path)
		if err != nil {
			t.Fatalf("writeDefaultConfigTo() error = %v", err)
		}
		if created {
			t.Error("writeDefaultConfigTo() returned true, want false")
		}

		// Permissions must now be 0600.
		info, err = os.Stat(path)
		if err != nil {
			t.Fatalf("os.Stat() after chmod error = %v", err)
		}
		if got := info.Mode().Perm(); got != configFileMode {
			t.Errorf("after tightening, config.json permissions = %04o, want %04o", got, configFileMode)
		}

		// Content must be unchanged.
		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatalf("loadConfigFromPath() error = %v", err)
		}
		if cfg.OAuthPort != 5555 {
			t.Errorf("OAuthPort = %d, want 5555 (original content preserved)", cfg.OAuthPort)
		}
	})

	t.Run("already 0600 stays unchanged", func(t *testing.T) {
		tmpDir := t.TempDir()
		path := filepath.Join(tmpDir, "config.json")
		if err := os.WriteFile(path, []byte(`{"oauth_port": 7777}`), 0600); err != nil {
			t.Fatalf("Failed to write test config: %v", err)
		}

		created, err := writeDefaultConfigTo(path)
		if err != nil {
			t.Fatalf("writeDefaultConfigTo() error = %v", err)
		}
		if created {
			t.Error("writeDefaultConfigTo() returned true, want false")
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("os.Stat() error = %v", err)
		}
		if got := info.Mode().Perm(); got != configFileMode {
			t.Errorf("config.json permissions = %04o, want %04o", got, configFileMode)
		}
	})
}

func TestConfigPath(t *testing.T) {
	path := ConfigPath()
	if path == "" {
		t.Error("ConfigPath() returned empty string")
	}
	if !filepath.IsAbs(path) {
		t.Errorf("ConfigPath() returned non-absolute path: %s", path)
	}
	if filepath.Base(path) != "config.json" {
		t.Errorf("ConfigPath() = %s, expected config.json filename", path)
	}
}

func TestEnsureConfigDir(t *testing.T) {
	// This test just verifies the function doesn't error
	// We can't easily test it without modifying the actual config directory
	err := EnsureConfigDir()
	if err != nil {
		t.Errorf("EnsureConfigDir() error = %v", err)
	}
}

func TestDefaultConfigDir(t *testing.T) {
	dir := DefaultConfigDir()
	if dir == "" {
		t.Error("DefaultConfigDir() returned empty string")
	}
	if !filepath.IsAbs(dir) {
		t.Errorf("DefaultConfigDir() returned non-absolute path: %s", dir)
	}
}

func TestSetConfigDir(t *testing.T) {
	// Save and restore original override
	origOverride := configDirOverride
	defer func() { configDirOverride = origOverride }()

	t.Run("overrides default config dir", func(t *testing.T) {
		customDir := "/tmp/test-gsuite-mcp"
		SetConfigDir(customDir)

		if got := DefaultConfigDir(); got != customDir {
			t.Errorf("DefaultConfigDir() = %s, want %s", got, customDir)
		}
		// Derived paths should also use the override
		if got := ConfigPath(); got != filepath.Join(customDir, "config.json") {
			t.Errorf("ConfigPath() = %s, want %s", got, filepath.Join(customDir, "config.json"))
		}
		if got := ClientSecretPath(); got != filepath.Join(customDir, "client_secret.json") {
			t.Errorf("ClientSecretPath() = %s, want %s", got, filepath.Join(customDir, "client_secret.json"))
		}
		if got := CredentialsDir(); got != filepath.Join(customDir, "credentials") {
			t.Errorf("CredentialsDir() = %s, want %s", got, filepath.Join(customDir, "credentials"))
		}
	})

	t.Run("empty string restores default", func(t *testing.T) {
		SetConfigDir("")
		dir := DefaultConfigDir()
		// Should fall back to ~/.config/gsuite-mcp
		if dir == "" || dir == "/tmp/test-gsuite-mcp" {
			t.Errorf("DefaultConfigDir() = %s, expected default path", dir)
		}
	})
}

func TestCredentialsDir(t *testing.T) {
	dir := CredentialsDir()
	if dir == "" {
		t.Error("CredentialsDir() returned empty string")
	}
	if !filepath.IsAbs(dir) {
		t.Errorf("CredentialsDir() returned non-absolute path: %s", dir)
	}
	// Should be a subdirectory of config dir
	configDir := DefaultConfigDir()
	if filepath.Dir(dir) != configDir {
		t.Errorf("CredentialsDir() = %s, expected subdirectory of %s", dir, configDir)
	}
}

func TestClientSecretPath(t *testing.T) {
	path := ClientSecretPath()
	if path == "" {
		t.Error("ClientSecretPath() returned empty string")
	}
	if !filepath.IsAbs(path) {
		t.Errorf("ClientSecretPath() returned non-absolute path: %s", path)
	}
	if filepath.Base(path) != "client_secret.json" {
		t.Errorf("ClientSecretPath() = %s, expected client_secret.json filename", path)
	}
}

// Test helper functions that work with arbitrary paths for testing purposes
func getAuthenticatedEmailsFrom(credDir string) ([]string, error) {
	entries, err := os.ReadDir(credDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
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
		email := name[:len(name)-5]
		if email != "" {
			emails = append(emails, email)
		}
	}
	// Sort for consistent ordering
	for i := 0; i < len(emails)-1; i++ {
		for j := i + 1; j < len(emails); j++ {
			if emails[i] > emails[j] {
				emails[i], emails[j] = emails[j], emails[i]
			}
		}
	}
	return emails, nil
}

func hasCredentialsAt(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestGetDefaultEmailPrefersPinnedAccount(t *testing.T) {
	dir := t.TempDir()
	orig := configDirOverride
	SetConfigDir(dir)
	t.Cleanup(func() { configDirOverride = orig })

	if err := os.MkdirAll(CredentialsDir(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"alice@example.com", "zebra@example.com"} {
		if err := os.WriteFile(CredentialPathForEmail(email), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(ConfigPath(), []byte("{\"oauth_port\":9000,\"default_account\":\"zebra@example.com\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}

	if got := GetDefaultEmail(); got != "zebra@example.com" {
		t.Fatalf("GetDefaultEmail() = %q, want pinned zebra@example.com", got)
	}
}

func TestGetDefaultEmailFallsBackWhenPinIsMissing(t *testing.T) {
	dir := t.TempDir()
	orig := configDirOverride
	SetConfigDir(dir)
	t.Cleanup(func() { configDirOverride = orig })

	if err := os.MkdirAll(CredentialsDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CredentialPathForEmail("alice@example.com"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ConfigPath(), []byte("{\"default_account\":\"missing@example.com\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}

	if got := GetDefaultEmail(); got != "alice@example.com" {
		t.Fatalf("GetDefaultEmail() = %q, want alice@example.com", got)
	}
}

func TestPinDefaultAccountPreservesKeysAndDoesNotReplace(t *testing.T) {
	dir := t.TempDir()
	orig := configDirOverride
	SetConfigDir(dir)
	t.Cleanup(func() { configDirOverride = orig })

	if err := EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CredentialPathForEmail("zebra@example.com"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	original := []byte("{\"oauth_port\":9000,\"note\":\"keep-me\"}\n")
	if err := os.WriteFile(ConfigPath(), original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := PinDefaultAccount("zebra@example.com"); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "client_secret") || strings.Contains(string(data), "refresh_token") {
		t.Fatal("config.json contains credential material")
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	if root["default_account"] != "zebra@example.com" || root["note"] != "keep-me" || root["oauth_port"] != float64(9000) {
		t.Fatalf("config.json = %#v", root)
	}

	if err := PinDefaultAccount("alice@example.com"); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(data) {
		t.Fatal("PinDefaultAccount replaced an existing default_account")
	}
}

func TestPinDefaultAccountPreservesSupportedConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		keep string
	}{
		{name: "null config", data: "null"},
		{name: "exact unknown number", data: `{"external_id":1234567890123456789}`, keep: "1234567890123456789"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := configDirOverride
			SetConfigDir(t.TempDir())
			t.Cleanup(func() { configDirOverride = orig })
			if err := os.WriteFile(ConfigPath(), []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadConfig(); err != nil {
				t.Fatalf("fixture must be supported by LoadConfig: %v", err)
			}
			if err := PinDefaultAccount("zebra@example.com"); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(ConfigPath())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), `"default_account": "zebra@example.com"`) || !strings.Contains(string(data), tc.keep) {
				t.Fatalf("config = %s", data)
			}
		})
	}
}

func getDefaultEmailFrom(credDir string) string {
	emails, err := getAuthenticatedEmailsFrom(credDir)
	if err != nil || len(emails) == 0 {
		return ""
	}
	return emails[0]
}

func TestFeatureFlags(t *testing.T) {
	t.Run("absent when config is missing", func(t *testing.T) {
		cfg, err := loadConfigFromPath(filepath.Join(t.TempDir(), "missing.json"))
		if err != nil {
			t.Fatalf("loadConfigFromPath: %v", err)
		}
		if cfg.Features != nil {
			t.Fatalf("Features = %#v, want nil", cfg.Features)
		}
	})

	t.Run("explicit false stays false", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		body := []byte(`{"features":{"chat":false,"meet":false,"drive_activity":false,"apps_script":false,"analytics":false,"large_doc_indexing":false}}`)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Features == nil {
			t.Fatal("features missing")
		}
		if cfg.Features.Chat || cfg.Features.Meet || cfg.Features.DriveActivity || cfg.Features.AppsScript || cfg.Features.Analytics || cfg.Features.LargeDocIndexing {
			t.Fatalf("flags = %#v, want all false", cfg.Features)
		}
	})

	t.Run("opt-in keys", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		body := []byte(`{"features":{"chat":true,"meet":true,"drive_activity":true,"apps_script":true,"analytics":true}}`)
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Features == nil || !cfg.Features.Chat || !cfg.Features.Meet || !cfg.Features.DriveActivity || !cfg.Features.AppsScript || !cfg.Features.Analytics {
			t.Fatalf("flags = %#v", cfg.Features)
		}
		if cfg.Features.LargeDocIndexing {
			t.Fatal("large_doc_indexing enabled by another flag")
		}
	})

	t.Run("drive activity ignores camelCase", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"features":{"driveActivity":true}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Features == nil || cfg.Features.DriveActivity {
			t.Fatalf("camelCase key was accepted: %#v", cfg.Features)
		}
	})
}

func TestAccountProfileValidation(t *testing.T) {
	t.Run("valid profiles pass", func(t *testing.T) {
		cfg := Config{
			Accounts: map[string]AccountProfile{
				"student@university.example": {
					Status: AccountStatusBlocked,
					Reason: "Error 400: admin_policy_enforced",
				},
				"alice@example.com": {
					Status:   AccountStatusActive,
					Services: []string{"calendar", "tasks"},
				},
				"team@workspace.example": {
					Status:          AccountStatusDisabled,
					Reason:          "offboarded",
					ExcludeServices: []string{"gmail", "chat"},
				},
			},
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate() unexpected error: %v", err)
		}
	})

	for _, tc := range []struct {
		name string
		cfg  Config
		want string
	}{
		{
			name: "invalid status",
			cfg: Config{
				Accounts: map[string]AccountProfile{
					"alice@example.com": {Status: "paused"},
				},
			},
			want: "invalid status",
		},
		{
			name: "both services and exclude_services",
			cfg: Config{
				Accounts: map[string]AccountProfile{
					"alice@example.com": {
						Services:        []string{"calendar"},
						ExcludeServices: []string{"gmail"},
					},
				},
			},
			want: "cannot set both",
		},
		{
			name: "unknown service in services",
			cfg: Config{
				Accounts: map[string]AccountProfile{
					"alice@example.com": {Services: []string{"nonexistent"}},
				},
			},
			want: "unknown service",
		},
		{
			name: "identity rejected in services",
			cfg: Config{
				Accounts: map[string]AccountProfile{
					"alice@example.com": {Services: []string{"identity"}},
				},
			},
			want: "always implicit",
		},
		{
			name: "unknown service in exclude_services",
			cfg: Config{
				Accounts: map[string]AccountProfile{
					"alice@example.com": {ExcludeServices: []string{"bogus"}},
				},
			},
			want: "unknown service",
		},
		{
			name: "invalid account key",
			cfg: Config{
				Accounts: map[string]AccountProfile{
					"../bad@example.com": {Status: AccountStatusBlocked},
				},
			},
			want: "path",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestAccountsCanonicalizeOnReadAndRejectCollisions(t *testing.T) {
	t.Run("canonicalizes uppercase and whitespace with log", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		body := `{"accounts":{"  Student@University.Example ":{"status":"blocked","reason":"policy"}}}`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		var logs bytes.Buffer
		origWriter := log.Writer()
		log.SetOutput(&logs)
		t.Cleanup(func() { log.SetOutput(origWriter) })

		cfg, err := loadConfigFromPath(path)
		if err != nil {
			t.Fatalf("loadConfigFromPath: %v", err)
		}
		profile, ok := cfg.Accounts["student@university.example"]
		if !ok {
			t.Fatalf("canonical key missing in Accounts: %#v", cfg.Accounts)
		}
		if profile.Status != AccountStatusBlocked || profile.Reason != "policy" {
			t.Fatalf("unexpected profile: %#v", profile)
		}
		if !strings.Contains(logs.String(), "canonicalized account key") {
			t.Fatalf("expected canonicalization log, got %q", logs.String())
		}
	})

	t.Run("refuses duplicate canonical keys", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		body := `{"accounts":{"Alice@Example.com":{"status":"blocked"},"alice@example.com":{"status":"active"}}}`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		_, err := loadConfigFromPath(path)
		if err == nil {
			t.Fatal("expected collision error for duplicate canonical account keys")
		}
		if !strings.Contains(err.Error(), "duplicate entry") {
			t.Fatalf("error = %q, want duplicate entry message", err.Error())
		}
	})
}

func TestEnabledServicesAndAccountAllowsService(t *testing.T) {
	cfg := Config{
		Features: &Features{
			Chat:       true,
			AppsScript: false,
		},
		Accounts: map[string]AccountProfile{
			"restricted@example.com": {
				Status:   AccountStatusActive,
				Services: []string{"tasks", "appsscript", "calendar"},
			},
			"excluded@example.com": {
				ExcludeServices: []string{"gmail", "chat"},
			},
			"student@university.example": {
				Status: AccountStatusBlocked,
				Reason: "Error 400: admin_policy_enforced",
			},
			"retired@example.com": {
				Status: AccountStatusDisabled,
			},
		},
	}

	if got := cfg.EnabledServicesForAccount("restricted@example.com"); !slices.Equal(got, []string{"calendar", "tasks", "appsscript"}) {
		t.Fatalf("EnabledServicesForAccount(restricted) = %v", got)
	}

	excludedSvcs := cfg.EnabledServicesForAccount("excluded@example.com")
	if slices.Contains(excludedSvcs, "gmail") || slices.Contains(excludedSvcs, "chat") {
		t.Fatalf("excluded services still present: %v", excludedSvcs)
	}
	if !slices.Contains(excludedSvcs, "calendar") || !slices.Contains(excludedSvcs, "drive") {
		t.Fatalf("expected default non-excluded services, got: %v", excludedSvcs)
	}

	if allowed, reason := cfg.AccountAllowsService("RESTRICTED@EXAMPLE.COM", "calendar"); !allowed || reason != "" {
		t.Fatalf("expected calendar allowed, got (%v, %q)", allowed, reason)
	}
	if allowed, reason := cfg.AccountAllowsService("restricted@example.com", "gmail"); allowed || !strings.Contains(reason, "disabled for account") {
		t.Fatalf("expected gmail disallowed with reason, got (%v, %q)", allowed, reason)
	}
	if allowed, reason := cfg.AccountAllowsService("student@university.example", "calendar"); allowed || !strings.Contains(reason, "admin_policy_enforced") {
		t.Fatalf("expected blocked reason, got (%v, %q)", allowed, reason)
	}
	if allowed, reason := cfg.AccountAllowsService("retired@example.com", "gmail"); allowed || !strings.Contains(reason, "disabled") {
		t.Fatalf("expected disabled reason, got (%v, %q)", allowed, reason)
	}
}

func TestGetDefaultEmailSkipsBlockedAndDisabledAccounts(t *testing.T) {
	orig := configDirOverride
	SetConfigDir(t.TempDir())
	t.Cleanup(func() { configDirOverride = orig })

	if err := EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{"alice@example.com", "bob@example.com", "carol@example.com"} {
		if err := os.WriteFile(CredentialPathForEmail(email), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfgBody := `{
  "default_account": "alice@example.com",
  "accounts": {
    "alice@example.com": {"status": "blocked", "reason": "admin_policy_enforced"},
    "bob@example.com": {"status": "disabled"}
  }
}`
	if err := os.WriteFile(ConfigPath(), []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := GetDefaultEmail(); got != "carol@example.com" {
		t.Fatalf("GetDefaultEmail() = %q, want carol@example.com", got)
	}
}

func TestAccountProfilePersistencePreservesFieldsAndMode0600(t *testing.T) {
	orig := configDirOverride
	SetConfigDir(t.TempDir())
	t.Cleanup(func() { configDirOverride = orig })

	if err := EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	initial := `{"oauth_port":39000,"custom_note":"keep","accounts":{"student@university.example":{"services":["calendar","tasks"]}}}`
	if err := os.WriteFile(ConfigPath(), []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := SetAccountBlocked("Student@University.Example", "Error 400: admin_policy_enforced"); err != nil {
		t.Fatalf("SetAccountBlocked: %v", err)
	}

	info, err := os.Stat(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("config.json mode = %04o, want 0600", mode)
	}

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OAuthPort != 39000 {
		t.Fatalf("OAuthPort = %d, want 39000", cfg.OAuthPort)
	}
	status, reason := cfg.AccountStatus("student@university.example")
	if status != AccountStatusBlocked || reason != "Error 400: admin_policy_enforced" {
		t.Fatalf("AccountStatus = (%q, %q)", status, reason)
	}
	// Existing services must survive block -> unblock.
	if got := cfg.EnabledServicesForAccount("student@university.example"); !slices.Equal(got, []string{"calendar", "tasks"}) {
		t.Fatalf("EnabledServicesForAccount after block = %v", got)
	}

	rawData, err := os.ReadFile(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawData), `"custom_note": "keep"`) {
		t.Fatalf("unrelated key dropped from config.json: %s", rawData)
	}

	changed, err := SetAccountUnblocked("student@university.example")
	if err != nil || !changed {
		t.Fatalf("SetAccountUnblocked = (%v, %v), want (true, nil)", changed, err)
	}
	changedAgain, err := SetAccountUnblocked("student@university.example")
	if err != nil || changedAgain {
		t.Fatalf("second SetAccountUnblocked = (%v, %v), want (false, nil)", changedAgain, err)
	}

	cfg, err = LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.IsAccountActive("student@university.example") {
		t.Fatal("expected account active after unblock")
	}
	if got := cfg.EnabledServicesForAccount("student@university.example"); !slices.Equal(got, []string{"calendar", "tasks"}) {
		t.Fatalf("services not preserved on unblock: %v", got)
	}

	if err := SetAccountServices("student@university.example", nil, []string{"gmail"}, false); err != nil {
		t.Fatalf("SetAccountServices: %v", err)
	}
	cfg, err = LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := cfg.AccountProfileFor("student@university.example")
	if !ok || len(p.Services) != 0 || !slices.Equal(p.ExcludeServices, []string{"gmail"}) {
		t.Fatalf("unexpected profile after switching to exclude_services: %#v", p)
	}
}

func TestParseServiceList(t *testing.T) {
	got, err := ParseServiceList(" Calendar, tasks, calendar ")
	if err != nil {
		t.Fatalf("ParseServiceList unexpected error: %v", err)
	}
	if !slices.Equal(got, []string{"calendar", "tasks"}) {
		t.Fatalf("ParseServiceList = %v, want [calendar tasks]", got)
	}

	for _, bad := range []string{"", "   ", "calendar,,tasks", "identity", "unknown"} {
		if _, err := ParseServiceList(bad); err == nil {
			t.Errorf("ParseServiceList(%q) expected error, got nil", bad)
		}
	}
}

func TestAnalyticsFeatureAndAccountServices(t *testing.T) {
	defaultCfg := Config{}
	if slices.Contains(defaultCfg.GlobalEnabledServices(), "analytics") {
		t.Fatal("analytics enabled by default in GlobalEnabledServices")
	}
	if slices.Contains(defaultCfg.EnabledServicesForAccount("analyst@example.com"), "analytics") {
		t.Fatal("analytics enabled by default for unrestricted account")
	}

	globalCfg := Config{Features: &Features{Analytics: true}}
	if !slices.Contains(globalCfg.GlobalEnabledServices(), "analytics") {
		t.Fatal("analytics missing from GlobalEnabledServices when features.analytics=true")
	}
	if !slices.Contains(globalCfg.EnabledServicesForAccount("analyst@example.com"), "analytics") {
		t.Fatal("analytics missing from EnabledServicesForAccount when features.analytics=true")
	}

	perAccountCfg := Config{
		Accounts: map[string]AccountProfile{
			"analyst@example.com": {Services: []string{"analytics"}},
			"noanalytics@example.com": {
				ExcludeServices: []string{"analytics"},
			},
		},
	}
	if got := perAccountCfg.EnabledServicesForAccount("analyst@example.com"); !slices.Equal(got, []string{"analytics"}) {
		t.Fatalf("EnabledServicesForAccount(analyst) = %v, want [analytics]", got)
	}
	if allowed, reason := perAccountCfg.AccountAllowsService("analyst@example.com", "analytics"); !allowed || reason != "" {
		t.Fatalf("AccountAllowsService(analyst, analytics) = (%v, %q), want (true, empty)", allowed, reason)
	}

	globalWithExclude := Config{
		Features: &Features{Analytics: true},
		Accounts: perAccountCfg.Accounts,
	}
	if slices.Contains(globalWithExclude.EnabledServicesForAccount("noanalytics@example.com"), "analytics") {
		t.Fatal("exclude_services did not suppress analytics")
	}
	if allowed, _ := globalWithExclude.AccountAllowsService("noanalytics@example.com", "analytics"); allowed {
		t.Fatal("AccountAllowsService allowed excluded analytics service")
	}
}
