// Package hygiene enforces zero-PII guardrails across tracked files and PR metadata.
package hygiene

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// RuleEmailDomain identifies email literals whose domain is not on the synthetic/system allowlist.
	RuleEmailDomain = "email-domain"
	// RuleOAuthClientID identifies non-placeholder Google OAuth client IDs.
	RuleOAuthClientID = "oauth-client-id"
	// RuleLocalHomePath identifies developer-specific /Users/<name>/ or /home/<name>/ paths.
	RuleLocalHomePath = "local-home-path"
)

// Finding describes a single hygiene policy violation discovered in text or a tracked file.
type Finding struct {
	Source  string
	Line    int
	Rule    string
	Snippet string
}

// String formats a finding as source:line [rule]: snippet.
func (f Finding) String() string {
	return fmt.Sprintf("%s:%d [%s]: %s", f.Source, f.Line, f.Rule, f.Snippet)
}

// MetadataField represents a named PR or commit metadata field to scan.
type MetadataField struct {
	Name  string
	Value string
}

var (
	emailPattern         = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	oauthClientIDPattern = regexp.MustCompile(`(?i)\b[0-9]{10,}-[a-z0-9]{16,}\.apps\.googleusercontent\.com\b`)
	localHomePathPattern = regexp.MustCompile(`(?:^|[\s"'` + "`" + `(=:,;\[{<>]|file://)(/(?:Users|home)/([A-Za-z0-9._-]+)/)`)
	semverDomainPattern  = regexp.MustCompile(`^v[0-9]+\.`)
)

// approvedExactEmailDomains allows RFC 2606 / RFC 6761 reserved domains, localhost,
// and non-PII public/Google service system domains.
var approvedExactEmailDomains = map[string]struct{}{
	"example.com":                  {},
	"example.org":                  {},
	"example.net":                  {},
	"example.edu":                  {},
	"localhost":                    {},
	"noreply.github.com":           {},
	"users.noreply.github.com":     {},
	"group.calendar.google.com":    {},
	"group.v.calendar.google.com":  {},
	"resource.calendar.google.com": {},
	"holiday.calendar.google.com":  {},
}

// approvedEmailDomainSuffixes allows subdomains of RFC 2606 / RFC 6761 reserved
// domains and top-level reserved test/example/invalid/localhost TLDs.
var approvedEmailDomainSuffixes = []string{
	".example.com",
	".example.org",
	".example.net",
	".example.edu",
	".example",
	".test",
	".invalid",
	".localhost",
}

// approvedExactPlaceholderEmails permits specific pre-existing synthetic placeholder
// fixtures in untouched docs/tests without opening their domains to arbitrary addresses.
var approvedExactPlaceholderEmails = map[string]struct{}{
	"git@github.com":              {},
	"alice@gmail.com":             {},
	"first.last@gmail.com":        {},
	"firstlast@googlemail.com":    {},
	"other@gmail.com":             {},
	"owner@gmail.com":             {},
	"testaccount@gmail.com":       {},
	"user@gmail.com":              {},
	"user@googlemail.com":         {},
	"user+tag@gmail.com":          {},
	"your-test-account@gmail.com": {},
	"bob@company.com":             {},
	"boss@company.com":            {},
	"user@company.com":            {},
	"work@company.com":            {},
	"work@company.org":            {},
	"user@school.edu":             {},
	"user@corp.google.com":        {},
	"e@x.com":                     {},
	"_e@x.com":                    {},
}

var approvedHomeUsers = map[string]struct{}{
	"example": {},
	"runner":  {},
	"you":     {},
}

var syntheticOAuthTokens = []string{
	"example",
	"placeholder",
	"dummy",
	"fake",
	"sample",
	"synthetic",
}

// ScanText scans content line-by-line and returns any hygiene policy violations.
func ScanText(source, content string) []Finding {
	if content == "" {
		return nil
	}
	var findings []Finding
	lineNum := 0
	for line := range strings.SplitSeq(content, "\n") {
		lineNum++
		line = strings.TrimSuffix(line, "\r")
		findings = append(findings, scanLine(source, lineNum, line)...)
	}
	return findings
}

// ScanMetadata scans named metadata fields (such as PR title, PR body, and commit messages).
func ScanMetadata(fields ...MetadataField) []Finding {
	var findings []Finding
	for _, field := range fields {
		if field.Value == "" {
			continue
		}
		findings = append(findings, ScanText(field.Name, field.Value)...)
	}
	return findings
}

var metadataEnvNames = []string{
	"HYGIENE_PR_TITLE",
	"HYGIENE_PR_BODY",
	"HYGIENE_COMMIT_MESSAGES",
}

// MetadataFieldsFromEnv collects configured PR/commit metadata fields using lookup.
// The boolean return is true when at least one metadata variable is present.
func MetadataFieldsFromEnv(lookup func(string) (string, bool)) ([]MetadataField, bool) {
	var fields []MetadataField
	anySet := false
	for _, name := range metadataEnvNames {
		if val, ok := lookup(name); ok {
			anySet = true
			fields = append(fields, MetadataField{Name: name, Value: val})
		}
	}
	return fields, anySet
}

// RepoRoot resolves the top-level git worktree root starting from startDir
// (or the current working directory when startDir is empty).
func RepoRoot(startDir string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	if startDir != "" {
		cmd.Dir = startDir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("resolving git repo root: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	root := strings.TrimSpace(stdout.String())
	if root == "" {
		return "", fmt.Errorf("git rev-parse --show-toplevel returned empty path")
	}
	return root, nil
}

// ScanTrackedFiles scans all git-tracked text files under repoRoot for hygiene violations.
func ScanTrackedFiles(repoRoot string) ([]Finding, error) {
	if repoRoot == "" {
		var err error
		repoRoot, err = RepoRoot("")
		if err != nil {
			return nil, err
		}
	}

	cmd := exec.Command("git", "-C", repoRoot, "ls-files", "-z")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("listing tracked files in %s: %w (%s)", repoRoot, err, strings.TrimSpace(stderr.String()))
	}

	var findings []Finding
	for entry := range bytes.SplitSeq(stdout.Bytes(), []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		relPath := string(entry)
		if shouldSkipTrackedFile(relPath) {
			continue
		}
		fullPath := filepath.Join(repoRoot, filepath.FromSlash(relPath))
		data, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("reading tracked file %s: %w", relPath, err)
		}
		if bytes.IndexByte(data, 0) >= 0 {
			continue // skip binary files
		}
		findings = append(findings, ScanText(relPath, string(data))...)
	}
	return findings, nil
}

func shouldSkipTrackedFile(relPath string) bool {
	return filepath.Base(relPath) == "go.sum"
}

func scanLine(source string, lineNum int, line string) []Finding {
	var findings []Finding

	for _, match := range emailPattern.FindAllString(line, -1) {
		if !isAllowedEmail(match) {
			findings = append(findings, Finding{
				Source:  source,
				Line:    lineNum,
				Rule:    RuleEmailDomain,
				Snippet: redactEmail(match),
			})
		}
	}

	for _, match := range oauthClientIDPattern.FindAllString(line, -1) {
		if !isSyntheticOAuthClientID(match) {
			findings = append(findings, Finding{
				Source:  source,
				Line:    lineNum,
				Rule:    RuleOAuthClientID,
				Snippet: redactOAuthClientID(match),
			})
		}
	}

	for _, match := range localHomePathPattern.FindAllStringSubmatch(line, -1) {
		if len(match) < 3 {
			continue
		}
		pathMatch, user := match[1], match[2]
		if !isAllowedHomeUser(user) {
			findings = append(findings, Finding{
				Source:  source,
				Line:    lineNum,
				Rule:    RuleLocalHomePath,
				Snippet: redactHomePath(pathMatch, user),
			})
		}
	}

	return findings
}

func isAllowedEmail(raw string) bool {
	normalized := strings.ToLower(raw)
	if stripped, ok := strings.CutSuffix(normalized, ".json"); ok {
		normalized = stripped
	}
	if _, ok := approvedExactPlaceholderEmails[normalized]; ok {
		return true
	}
	_, domain, ok := strings.Cut(normalized, "@")
	if !ok || domain == "" {
		return false
	}
	return isAllowedEmailDomain(domain)
}

func isAllowedEmailDomain(domain string) bool {
	if _, ok := approvedExactEmailDomains[domain]; ok {
		return true
	}
	if semverDomainPattern.MatchString(domain) {
		return true
	}
	for _, suffix := range approvedEmailDomainSuffixes {
		if strings.HasSuffix(domain, suffix) {
			return true
		}
	}
	return false
}

func isSyntheticOAuthClientID(raw string) bool {
	lower := strings.ToLower(raw)
	base, ok := strings.CutSuffix(lower, ".apps.googleusercontent.com")
	if !ok {
		return false
	}
	_, token, ok := strings.Cut(base, "-")
	if !ok {
		return false
	}
	for _, marker := range syntheticOAuthTokens {
		if strings.Contains(token, marker) {
			return true
		}
	}
	return false
}

func isAllowedHomeUser(user string) bool {
	_, ok := approvedHomeUsers[strings.ToLower(user)]
	return ok
}

func redactEmail(raw string) string {
	local, domain, ok := strings.Cut(raw, "@")
	if !ok {
		return "***"
	}
	if len(local) <= 1 {
		return "***@" + domain
	}
	return local[:1] + "***@" + domain
}

func redactOAuthClientID(raw string) string {
	prefix := raw
	if len(prefix) > 4 {
		prefix = prefix[:4]
	}
	return prefix + "***.apps.googleusercontent.com"
}

func redactHomePath(pathMatch, user string) string {
	rootPrefix := "/Users/"
	if strings.HasPrefix(pathMatch, "/home/") {
		rootPrefix = "/home/"
	}
	if len(user) <= 1 {
		return rootPrefix + "***/"
	}
	return rootPrefix + user[:1] + "***/"
}
