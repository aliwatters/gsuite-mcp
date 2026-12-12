package hygiene

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestScanText(t *testing.T) {
	// Construct violating test inputs dynamically so the tracked test file itself
	// never contains raw disallowed email, OAuth client ID, or home-path literals.
	badEmail := "alice@" + "corp-invalid-fixture" + ".io"
	badSubdomainLookalike := "alice@" + "notexample" + ".com"
	badGmail := "real.person.1234@" + "gmail" + ".com"
	badCompanyEmail := "realperson@" + "company" + ".com"
	badCredentialFile := "realperson@" + "realcorp-fixture" + ".org.json"
	badOAuthID := "987654321098-" + "a1b2c3d4e5f6g7h8i9j0k1l2" + ".apps.googleusercontent.com"
	badMacHome := "/Us" + "ers/" + "devperson/.local/bin/gsuite-mcp"
	badLinuxHome := "/ho" + "me/" + "devperson/bin/gsuite-mcp"
	badFileURLHome := "file:///Us" + "ers/" + "devperson/config.json"

	tests := []struct {
		name      string
		input     string
		wantRules []string
	}{
		{
			name:  "rfc2606 domains allowed",
			input: "From: user@example.com, Billing <Billing@Example.org>, support@example.net, student@example.edu",
		},
		{
			name:  "rfc2606 subdomains and reserved TLDs allowed",
			input: "admin@workspace.example, user@sub.example.com, person@elsewhere.test, bad@app.invalid, svc@host.localhost",
		},
		{
			name:  "credential filename with rfc2606 domain allowed",
			input: "credentials/user@example.com.json and credentials/New.User@Workspace.example",
		},
		{
			name:  "google calendar and github system addresses allowed",
			input: "calendar@group.calendar.google.com, res@resource.calendar.google.com, 12345+bot@users.noreply.github.com",
		},
		{
			name:  "synthetic oauth client id placeholders allowed",
			input: "client_id=1234567890-exampleclientid.apps.googleusercontent.com or <client-id>.apps.googleusercontent.com or 123456789012-exampleclientplaceholder.apps.googleusercontent.com",
		},
		{
			name:  "generic home paths and apps script settings url allowed",
			input: "paths: /usr/local/bin/gsuite-mcp, /Users/example/bin, /home/example/bin, /home/runner/work, and https://script.google.com/home/usersettings",
		},
		{
			name:      "non-rfc2606 email rejected",
			input:     "contact: " + badEmail,
			wantRules: []string{RuleEmailDomain},
		},
		{
			name:      "example lookalike domain rejected",
			input:     "contact: " + badSubdomainLookalike,
			wantRules: []string{RuleEmailDomain},
		},
		{
			name:      "arbitrary gmail address rejected",
			input:     "account=" + badGmail,
			wantRules: []string{RuleEmailDomain},
		},
		{
			name:      "arbitrary address on legacy fixture domain rejected",
			input:     "account=" + badCompanyEmail,
			wantRules: []string{RuleEmailDomain},
		},
		{
			name:      "credential json file with disallowed domain rejected",
			input:     "credentials/" + badCredentialFile,
			wantRules: []string{RuleEmailDomain},
		},
		{
			name:      "real google oauth client id rejected",
			input:     "client_id=" + badOAuthID,
			wantRules: []string{RuleOAuthClientID},
		},
		{
			name:      "developer macOS home path rejected",
			input:     `command: "` + badMacHome + `"`,
			wantRules: []string{RuleLocalHomePath},
		},
		{
			name:      "developer linux home path rejected",
			input:     "PATH=" + badLinuxHome + ":/usr/bin",
			wantRules: []string{RuleLocalHomePath},
		},
		{
			name:      "file url developer home path rejected",
			input:     badFileURLHome,
			wantRules: []string{RuleLocalHomePath},
		},
		{
			name:      "multiple violations on one line all reported",
			input:     "owner=" + badEmail + " path=" + badMacHome + " client=" + badOAuthID,
			wantRules: []string{RuleEmailDomain, RuleOAuthClientID, RuleLocalHomePath},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			findings := ScanText("test-fixture.txt", tc.input)
			var gotRules []string
			for _, f := range findings {
				gotRules = append(gotRules, f.Rule)
			}
			if !slices.Equal(gotRules, tc.wantRules) {
				t.Fatalf("ScanText() rules = %v (findings=%v), want %v", gotRules, findings, tc.wantRules)
			}
			for _, f := range findings {
				if strings.Contains(f.Snippet, "devperson") || strings.Contains(f.Snippet, "a1b2c3d4") || strings.Contains(f.Snippet, "real.person.1234") {
					t.Errorf("Finding snippet was not redacted: %q", f.Snippet)
				}
			}
		})
	}
}

func TestScanMetadata(t *testing.T) {
	clean := ScanMetadata(
		MetadataField{Name: "HYGIENE_PR_TITLE", Value: "fix(auth): validate user@example.com"},
		MetadataField{Name: "HYGIENE_PR_BODY", Value: "Uses /usr/local/bin/gsuite-mcp and 1234567890-exampleclientid.apps.googleusercontent.com"},
		MetadataField{Name: "HYGIENE_COMMIT_MESSAGES", Value: "feat: add support for workspace.example"},
	)
	if len(clean) != 0 {
		t.Fatalf("expected zero findings for clean metadata, got %v", clean)
	}

	badEmail := "leak@" + "private-fixture" + ".io"
	badHome := "/Us" + "ers/" + "devperson/src"
	badOAuth := "102938475610-" + "9f8e7d6c5b4a3210fedcba98" + ".apps.googleusercontent.com"

	dirty := ScanMetadata(
		MetadataField{Name: "HYGIENE_PR_TITLE", Value: "fix: issue for " + badEmail},
		MetadataField{Name: "HYGIENE_PR_BODY", Value: "run from " + badHome},
		MetadataField{Name: "HYGIENE_COMMIT_MESSAGES", Value: "client " + badOAuth},
	)
	if len(dirty) != 3 {
		t.Fatalf("expected 3 findings for dirty metadata, got %d: %v", len(dirty), dirty)
	}
	if dirty[0].Source != "HYGIENE_PR_TITLE" || dirty[0].Rule != RuleEmailDomain {
		t.Errorf("unexpected first finding: %+v", dirty[0])
	}
	if dirty[1].Source != "HYGIENE_PR_BODY" || dirty[1].Rule != RuleLocalHomePath {
		t.Errorf("unexpected second finding: %+v", dirty[1])
	}
	if dirty[2].Source != "HYGIENE_COMMIT_MESSAGES" || dirty[2].Rule != RuleOAuthClientID {
		t.Errorf("unexpected third finding: %+v", dirty[2])
	}
}

func TestScanTrackedFiles_TempRepo(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit("init")

	cleanFile := filepath.Join(dir, "clean.txt")
	if err := os.WriteFile(cleanFile, []byte("email=user@example.com\n"), 0o644); err != nil {
		t.Fatalf("write cleanFile: %v", err)
	}

	// Tracked go.sum should be skipped even if it has @ tokens.
	goSum := filepath.Join(dir, "go.sum")
	if err := os.WriteFile(goSum, []byte("example.org/mod@v1.2.3-alpha.beta h1:abc\n"), 0o644); err != nil {
		t.Fatalf("write go.sum: %v", err)
	}

	// Untracked file with violating content must be ignored by ScanTrackedFiles.
	untrackedFile := filepath.Join(dir, "untracked.txt")
	if err := os.WriteFile(untrackedFile, []byte("email="+"untracked@"+"private-fixture"+".io\n"), 0o644); err != nil {
		t.Fatalf("write untrackedFile: %v", err)
	}

	// Tracked violating file must be caught.
	violatingFile := filepath.Join(dir, "tracked_bad.txt")
	if err := os.WriteFile(violatingFile, []byte("line1 ok\npath=/Us"+"ers/"+"devperson/bin\n"), 0o644); err != nil {
		t.Fatalf("write violatingFile: %v", err)
	}

	runGit("add", "clean.txt", "go.sum", "tracked_bad.txt")

	findings, err := ScanTrackedFiles(dir)
	if err != nil {
		t.Fatalf("ScanTrackedFiles() error = %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d: %v", len(findings), findings)
	}
	if findings[0].Source != "tracked_bad.txt" || findings[0].Line != 2 || findings[0].Rule != RuleLocalHomePath {
		t.Errorf("unexpected finding: %+v", findings[0])
	}
}

func TestTrackedFilesZeroPII(t *testing.T) {
	root, err := RepoRoot("")
	if err != nil {
		t.Fatalf("RepoRoot: %v", err)
	}
	findings, err := ScanTrackedFiles(root)
	if err != nil {
		t.Fatalf("ScanTrackedFiles: %v", err)
	}
	if len(findings) > 0 {
		for _, f := range findings {
			t.Error(f.String())
		}
		t.Fatalf("found %d PII hygiene violation(s) across tracked files", len(findings))
	}
}

func TestMetadataFieldsFromEnv(t *testing.T) {
	emptyLookup := func(string) (string, bool) { return "", false }
	if fields, ok := MetadataFieldsFromEnv(emptyLookup); ok || len(fields) != 0 {
		t.Fatalf("emptyLookup: got ok=%v fields=%v, want false/empty", ok, fields)
	}

	cleanEnv := map[string]string{
		"HYGIENE_PR_TITLE":        "docs: clarify user@example.com usage",
		"HYGIENE_PR_BODY":         "",
		"HYGIENE_COMMIT_MESSAGES": "feat: support workspace.example",
	}
	fields, ok := MetadataFieldsFromEnv(func(k string) (string, bool) {
		v, exists := cleanEnv[k]
		return v, exists
	})
	if !ok || len(fields) != 3 {
		t.Fatalf("cleanEnv: got ok=%v len=%d, want true/3", ok, len(fields))
	}
	if findings := ScanMetadata(fields...); len(findings) != 0 {
		t.Fatalf("cleanEnv: expected 0 findings, got %v", findings)
	}

	dirtyEnv := map[string]string{
		"HYGIENE_PR_TITLE": "fix: account " + "person@" + "private-fixture" + ".io",
	}
	dirtyFields, ok := MetadataFieldsFromEnv(func(k string) (string, bool) {
		v, exists := dirtyEnv[k]
		return v, exists
	})
	if !ok || len(dirtyFields) != 1 {
		t.Fatalf("dirtyEnv: got ok=%v len=%d, want true/1", ok, len(dirtyFields))
	}
	if findings := ScanMetadata(dirtyFields...); len(findings) != 1 || findings[0].Rule != RuleEmailDomain {
		t.Fatalf("dirtyEnv: expected 1 email-domain finding, got %v", findings)
	}
}

func TestMetadataZeroPII(t *testing.T) {
	fields, anySet := MetadataFieldsFromEnv(os.LookupEnv)
	if !anySet {
		t.Log("HYGIENE_PR_TITLE, HYGIENE_PR_BODY, and HYGIENE_COMMIT_MESSAGES are unset; skipping live PR metadata scan")
		return
	}

	if findings := ScanMetadata(fields...); len(findings) > 0 {
		for _, f := range findings {
			t.Error(f.String())
		}
		t.Fatalf("found %d PII hygiene violation(s) in PR/commit metadata", len(findings))
	}
}
