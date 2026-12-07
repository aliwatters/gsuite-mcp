package auth

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
)

// ErrOAuthConsentCancelled means the user cancelled or denied the consent screen.
// The original OAuth error and error_description are included in the error text.
var ErrOAuthConsentCancelled = errors.New("oauth consent cancelled by user")

// ErrOAuthAudience means Testing-mode test-user rules or an Internal/External
// audience mismatch blocked consent. The original OAuth error text is included.
var ErrOAuthAudience = errors.New("oauth testing or audience restriction blocked consent")

// ErrOAuthAccessDenied means Google denied the callback and the error text does
// not distinguish an admin-policy block, a Testing/audience block, or a
// cancelled consent. The original error text is included.
var ErrOAuthAccessDenied = errors.New("oauth access denied")

// ErrWrongAccountConsent means the Google account that completed consent is not
// the account this flow requested. No credential file is written.
var ErrWrongAccountConsent = errors.New("consented Google account does not match the requested account")

// oauthCallbackVisibilityNote is printed with every classified callback denial.
// A 403 page that never redirects to the localhost callback is not observable.
const oauthCallbackVisibilityNote = "gsuite-mcp can classify a consent failure only when Google redirects to the local callback with error and error_description. Error 403: access_denied that stays on Google's consent screen never reaches this callback and is not detected automatically."

type oauthDenyKind int

const (
	oauthDenyOther oauthDenyKind = iota
	oauthDenyUnclassified
	oauthDenyAdmin
	oauthDenyAudience
	oauthDenyCancelled
)

// oauthCallbackDiagnosis is the user-facing reading of one OAuth redirect error.
// Original is the callback's error and error_description, with token-shaped
// parameter values redacted. Benign Google text is kept verbatim.
type oauthCallbackDiagnosis struct {
	Kind             oauthDenyKind
	Original         string
	Title            string
	BrowserMessage   string
	Err              error
	audienceDetail   string
	classifiedDenial bool
}

var (
	sensitiveOAuthParam = regexp.MustCompile(`(?i)\b(access_token|refresh_token|client_secret|id_token|code)=([^&\s]+)`)
	bearerToken         = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9\-._~+/]+=*`)
)

// redactSensitiveOAuthText hides OAuth secrets and authorization codes.
// Ordinary error and error_description text is unchanged.
func redactSensitiveOAuthText(s string) string {
	s = sensitiveOAuthParam.ReplaceAllString(s, "$1=[redacted]")
	return bearerToken.ReplaceAllString(s, "Bearer [redacted]")
}

// originalOAuthCallbackError formats the callback fields without adding tokens.
func originalOAuthCallbackError(errCode, errDesc string) string {
	errCode = redactSensitiveOAuthText(errCode)
	errDesc = redactSensitiveOAuthText(errDesc)
	if errDesc == "" {
		return "error=" + errCode
	}
	return "error=" + errCode + " error_description=" + errDesc
}

// diagnoseOAuthCallback classifies a Google OAuth redirect error.
// Admin policy, Testing/test-user/audience, and user cancellation are reported
// only when error or error_description actually distinguishes them.
func diagnoseOAuthCallback(errCode, errDesc string) oauthCallbackDiagnosis {
	original := originalOAuthCallbackError(errCode, errDesc)
	code := strings.ToLower(strings.TrimSpace(errCode))
	desc := strings.ToLower(strings.TrimSpace(errDesc))

	d := oauthCallbackDiagnosis{Original: original}
	if !isOAuthDenialCode(code) {
		d.Kind = oauthDenyOther
		d.Title = "Authentication Failed"
		d.BrowserMessage = original
		d.Err = fmt.Errorf("OAuth error: %s", original)
		return d
	}

	d.classifiedDenial = true
	switch {
	case isAdminPolicyDenial(code, desc):
		d.Kind = oauthDenyAdmin
		d.Title = "Access Denied — Unverified App"
		d.BrowserMessage = original + ". Your Google Workspace admin blocked this unverified app. Check the terminal for options."
		d.Err = fmt.Errorf("%w: %s", ErrUnverifiedApp, original)
	case isAudienceOrTestingDenial(code, desc):
		d.Kind = oauthDenyAudience
		d.audienceDetail = audienceDetail(code, desc)
		d.Title = "Access Denied — Testing or Audience"
		d.BrowserMessage = original + ". Testing mode or the OAuth audience blocked this user. Add the exact email as a test user, or confirm Internal vs External. This did not change publishing status. Check the terminal for options."
		d.Err = fmt.Errorf("%w: %s", ErrOAuthAudience, original)
	case isUserCancellation(desc):
		d.Kind = oauthDenyCancelled
		d.Title = "Consent Cancelled"
		d.BrowserMessage = original + ". No credentials were saved and the default account was not changed."
		d.Err = fmt.Errorf("%w: %s", ErrOAuthConsentCancelled, original)
	default:
		d.Kind = oauthDenyUnclassified
		d.Title = "Access Denied"
		d.BrowserMessage = original + ". The callback did not say whether this was an admin-policy block, a Testing/test-user or audience restriction, or a cancelled consent. A 403 page that never redirects here is not detected automatically. Check the terminal for what to verify."
		d.Err = fmt.Errorf("%w: %s", ErrOAuthAccessDenied, original)
	}
	return d
}

func isOAuthDenialCode(code string) bool {
	switch code {
	case "access_denied", "admin_policy_enforced", "org_internal":
		return true
	default:
		return false
	}
}

func isAdminPolicyDenial(code, desc string) bool {
	if code == "admin_policy_enforced" || strings.Contains(desc, "admin_policy_enforced") {
		return true
	}
	if strings.Contains(desc, "admin policy") || strings.Contains(desc, "administrator") || strings.Contains(desc, "workspace admin") {
		return true
	}
	if strings.Contains(desc, "admin") && (strings.Contains(desc, "policy") || strings.Contains(desc, "restrict") || strings.Contains(desc, "block")) {
		return true
	}
	// "unverified" alone is ambiguous (Testing page vs admin block). Require an admin signal.
	if strings.Contains(desc, "unverified") && (strings.Contains(desc, "admin") || strings.Contains(desc, "policy") || strings.Contains(desc, "restricted")) {
		return true
	}
	return false
}

func isAudienceOrTestingDenial(code, desc string) bool {
	if code == "org_internal" || strings.Contains(desc, "org_internal") {
		return true
	}
	phrases := []string{
		"within its organization",
		"only be used within",
		"only users within",
		"developer-approved",
		"being tested",
		"test user",
		"test users",
		"not completed the google verification",
		"not completed verification",
		"has not been verified",
		"hasn't been verified",
		"has not completed",
		"verification process",
		"currently being tested",
	}
	return slices.ContainsFunc(phrases, func(phrase string) bool {
		return strings.Contains(desc, phrase)
	})
}

func isUserCancellation(desc string) bool {
	if desc == "" {
		return false
	}
	phrases := []string{
		"user denied access",
		"the user denied",
		"user denied the request",
		"user denied your request",
		"the user cancelled",
		"the user canceled",
		"user cancelled",
		"user canceled",
		"consent denied",
		"consent was denied",
		"the resource owner or authorization server denied",
	}
	return slices.ContainsFunc(phrases, func(phrase string) bool {
		return strings.Contains(desc, phrase)
	})
}

func audienceDetail(code, desc string) string {
	if code == "org_internal" || strings.Contains(desc, "org_internal") || strings.Contains(desc, "within its organization") || strings.Contains(desc, "only be used within") || strings.Contains(desc, "only users within") {
		return `The OAuth client audience is Internal, so only users in that Cloud organization can consent.
A Workspace user on another domain needs an External audience. While the app stays in Testing, add the exact target email — not a send-as alias — as a test user:
  https://console.cloud.google.com/auth/audience
This command does not change the app's publishing status.`
	}
	return `The callback description indicates Testing mode or a test-user restriction.
Add the exact target email — the address you pass to 'gsuite-mcp auth', not a send-as alias — under Google Auth Platform → Audience → Test users:
  https://console.cloud.google.com/auth/audience
An Internal audience only allows users in the Cloud organization. This command does not change the app's publishing status.`
}

func (d oauthCallbackDiagnosis) writeHelp(w io.Writer) {
	if !d.classifiedDenial {
		return
	}
	fmt.Fprintf(w, "\nOAuth callback error (verbatim): %s\n", d.Original)
	switch d.Kind {
	case oauthDenyAdmin:
		printUnverifiedAppHelp(w)
	case oauthDenyAudience:
		fmt.Fprintln(w, d.audienceDetail)
	case oauthDenyCancelled:
		fmt.Fprintln(w, "Consent was cancelled.")
	default:
		fmt.Fprintln(w, "ACCESS DENIED — cause not distinguished")
		fmt.Fprintln(w, "Google's error and error_description do not say which of these happened:")
		fmt.Fprintln(w, "  1. Testing / test users / audience: an External app in Testing requires the")
		fmt.Fprintln(w, "     exact target email on the test-user list. An Internal app only allows")
		fmt.Fprintln(w, "     users in the Cloud organization. https://console.cloud.google.com/auth/audience")
		fmt.Fprintln(w, "  2. Workspace admin policy: Security → API controls → App access control.")
		fmt.Fprintln(w, "  3. The consent screen was cancelled.")
	}
	fmt.Fprintln(w, "No credentials were saved and the default account was not changed.")
	fmt.Fprintln(w, oauthCallbackVisibilityNote)
	fmt.Fprintln(w)
}

// reportOAuthCallbackError logs the original callback error, writes guidance, and
// renders the browser page. The authorization code and client secret are not logged.
func reportOAuthCallbackError(w http.ResponseWriter, errCode, errDesc string) error {
	d := diagnoseOAuthCallback(errCode, errDesc)
	log.Printf("[oauth] callback error: %s", d.Original)
	d.writeHelp(os.Stderr)
	sendOAuthError(w, d.Title, d.BrowserMessage)
	return d.Err
}
