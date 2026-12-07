//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aliwatters/gsuite-mcp/internal/gmail"
)

// TestGmailListSendAs verifies that listing send-as aliases works
// and that the primary address is included.
func TestGmailListSendAs(t *testing.T) {
	setupAuth(t)
	ctx := context.Background()
	deps := gmailDeps()

	result, err := gmail.TestableGmailListSendAs(ctx, makeRequest(nil), deps)
	cr := requireSuccess(t, result, err)

	aliases := requireArrayField(t, cr, "send_as")
	if len(aliases) == 0 {
		t.Fatal("expected at least one send-as alias (the primary address)")
	}

	// Verify the primary address is present
	found := false
	for _, a := range aliases {
		alias, ok := a.(map[string]any)
		if !ok {
			continue
		}
		if alias["send_as_email"] == testAccount || alias["is_primary"] == true {
			found = true
			break
		}
	}
	if !found {
		t.Logf("send-as aliases: %v", aliases)
		t.Error("primary send-as alias not found")
	}

	t.Logf("found %d send-as aliases", len(aliases))
}

// TestGmailGetSendAs verifies getting details of the primary send-as address.
func TestGmailGetSendAs(t *testing.T) {
	setupAuth(t)
	ctx := context.Background()
	deps := gmailDeps()

	result, err := gmail.TestableGmailGetSendAs(ctx, makeRequest(map[string]any{
		"send_as_email": testAccount,
	}), deps)
	cr := requireSuccess(t, result, err)

	email := requireStringField(t, cr, "send_as_email")
	if email != testAccount {
		t.Errorf("expected send_as_email %q, got %q", testAccount, email)
	}
}

// TestGmailVacationSettings verifies get/set vacation settings.
// It reads the current settings, writes a disabled setting, then restores.
func TestGmailVacationSettings(t *testing.T) {
	setupAuth(t)
	ctx := context.Background()
	deps := gmailDeps()

	// Get current vacation settings
	t.Log("getting vacation settings")
	result, err := gmail.TestableGmailGetVacation(ctx, makeRequest(nil), deps)
	cr := requireSuccess(t, result, err)

	// Note the current enabled state for restore
	wasEnabled := false
	if cr.Data != nil {
		wasEnabled, _ = cr.Data["enabled"].(bool)
	}

	// Set vacation to disabled (safe operation)
	t.Log("setting vacation to disabled")
	result, err = gmail.TestableGmailSetVacation(ctx, makeRequest(map[string]any{
		"enabled": false,
	}), deps)
	requireSuccess(t, result, err)

	// Verify it was set
	t.Log("verifying vacation is disabled")
	result, err = gmail.TestableGmailGetVacation(ctx, makeRequest(nil), deps)
	verifyResult := requireSuccess(t, result, err)
	if verifyResult.Data != nil {
		enabled, _ := verifyResult.Data["enabled"].(bool)
		if enabled {
			t.Error("vacation should be disabled after set")
		}
	}

	// Restore if it was previously enabled
	if wasEnabled {
		t.Log("restoring vacation to enabled")
		_, _ = gmail.TestableGmailSetVacation(ctx, makeRequest(map[string]any{
			"enabled": true,
		}), deps)
	}
}

// verifiedSenderForE2E returns the first accepted non-primary send-as alias, or
// the primary address when the account has no accepted alias.
func verifiedSenderForE2E(t *testing.T, ctx context.Context, deps *gmail.GmailHandlerDeps) string {
	t.Helper()
	result, err := gmail.TestableGmailListSendAs(ctx, makeRequest(nil), deps)
	cr := requireSuccess(t, result, err)
	primary := ""
	for _, a := range requireArrayField(t, cr, "send_as") {
		alias, ok := a.(map[string]any)
		if !ok {
			continue
		}
		email, _ := alias["send_as_email"].(string)
		if email == "" {
			continue
		}
		if alias["is_primary"] == true {
			primary = email
			continue
		}
		if status, _ := alias["verification_status"].(string); strings.EqualFold(status, "accepted") {
			return email
		}
	}
	if primary == "" {
		t.Fatal("no primary send-as address found")
	}
	return primary
}

func deleteDraftE2E(ctx context.Context, t *testing.T, deps *gmail.GmailHandlerDeps, draftID string) {
	t.Helper()
	result, err := gmail.TestableGmailDeleteDraft(ctx, makeRequest(map[string]any{"draft_id": draftID}), deps)
	if cr := call(t, result, err); cr.IsError {
		t.Errorf("cleanup: deleting draft %s failed: %s", draftID, cr.Text)
	}
}

// TestGmailDraftFromPreservedOnUpdate creates a draft with an explicit verified
// from, updates it with from omitted, and checks the stored From is preserved.
func TestGmailDraftFromPreservedOnUpdate(t *testing.T) {
	setupAuth(t)
	ctx := context.Background()
	deps := gmailDeps()

	sender := verifiedSenderForE2E(t, ctx, deps)
	subject := fmt.Sprintf("%s draft from test %d", e2ePrefix(), time.Now().UnixMilli())

	result, err := gmail.TestableGmailDraft(ctx, makeRequest(map[string]any{
		"to":      testAccount,
		"subject": subject,
		"body":    "Draft body. Safe to delete.",
		"from":    sender,
	}), deps)
	created := requireSuccess(t, result, err)
	draftID := requireStringField(t, created, "id")
	defer deleteDraftE2E(ctx, t, deps, draftID)

	if got := requireStringField(t, created, "from_source"); got != gmail.FromSourceExplicit {
		t.Errorf("create from_source = %q", got)
	}
	if got := requireStringField(t, created, "effective_from"); !strings.EqualFold(got, sender) {
		t.Errorf("create effective_from = %q, want %q", got, sender)
	}

	result, err = gmail.TestableGmailUpdateDraft(ctx, makeRequest(map[string]any{
		"draft_id": draftID,
		"to":       testAccount,
		"subject":  subject + " (updated)",
		"body":     "Updated draft body.",
	}), deps)
	updated := requireSuccess(t, result, err)

	if got := requireStringField(t, updated, "from_source"); got != gmail.FromSourceExistingDraft {
		t.Errorf("update from_source = %q, want %q", got, gmail.FromSourceExistingDraft)
	}
	if got := requireStringField(t, updated, "effective_from"); !strings.EqualFold(got, sender) {
		t.Errorf("update effective_from = %q, want %q", got, sender)
	}
	if got := requireStringField(t, updated, "sender_status"); got != gmail.SenderStatusConfirmed {
		t.Errorf("update sender_status = %q", got)
	}
	if _, ok := updated.Data["requested_from"]; !ok {
		t.Error("update result missing requested_from")
	}
}

// TestGmailDraftRejectsUnknownFrom checks that an unknown from is refused by
// gmail_draft and gmail_update_draft before anything is written.
func TestGmailDraftRejectsUnknownFrom(t *testing.T) {
	setupAuth(t)
	ctx := context.Background()
	deps := gmailDeps()

	unknown := fmt.Sprintf("e2e-unknown-%d@invalid.example", time.Now().UnixNano())
	subject := fmt.Sprintf("%s draft unknown from %d", e2ePrefix(), time.Now().UnixMilli())

	result, err := gmail.TestableGmailDraft(ctx, makeRequest(map[string]any{
		"to":      testAccount,
		"subject": subject + " (must not exist)",
		"body":    "Must not be created.",
		"from":    unknown,
	}), deps)
	cr := call(t, result, err)
	if !cr.IsError || !strings.Contains(cr.Text, "cannot send as") {
		if id, ok := cr.Data["id"].(string); ok && id != "" {
			deleteDraftE2E(ctx, t, deps, id)
		}
		t.Fatalf("gmail_draft with unknown from: expected refusal, got %s", cr.Text)
	}

	result, err = gmail.TestableGmailDraft(ctx, makeRequest(map[string]any{
		"to":      testAccount,
		"subject": subject,
		"body":    "Draft body. Safe to delete.",
	}), deps)
	created := requireSuccess(t, result, err)
	draftID := requireStringField(t, created, "id")
	defer deleteDraftE2E(ctx, t, deps, draftID)

	result, err = gmail.TestableGmailUpdateDraft(ctx, makeRequest(map[string]any{
		"draft_id": draftID,
		"to":       testAccount,
		"subject":  subject + " (must not apply)",
		"body":     "Must not be written.",
		"from":     unknown,
	}), deps)
	cr = call(t, result, err)
	if !cr.IsError || !strings.Contains(cr.Text, "cannot send as") {
		t.Fatalf("gmail_update_draft with unknown from: expected refusal, got %s", cr.Text)
	}

	result, err = gmail.TestableGmailGetDraft(ctx, makeRequest(map[string]any{"draft_id": draftID}), deps)
	got := requireSuccess(t, result, err)
	message, _ := got.Data["message"].(map[string]any)
	headers, _ := message["headers"].(map[string]any)
	if s, _ := headers["subject"].(string); s != subject {
		t.Errorf("draft subject after refused update = %q, want %q", s, subject)
	}
}
