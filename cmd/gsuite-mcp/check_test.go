package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/auth"
)

func TestDescribeTokenCheckError(t *testing.T) {
	t.Run("expired or revoked refresh token", func(t *testing.T) {
		tokenErr := fmt.Errorf("outer: %w", fmt.Errorf("loading token for user@example.com: %w", auth.ErrAuthExpired))
		status, guidance := describeTokenCheckError(tokenErr)

		if status != "refresh token expired or revoked: outer: loading token for user@example.com: auth_expired" {
			t.Fatalf("status = %q", status)
		}
		wantGuidance := "Run 'gsuite-mcp auth' and sign in with this account to re-authenticate."
		if guidance != wantGuidance {
			t.Fatalf("guidance = %q", guidance)
		}
		if strings.Contains(guidance, "Retry") || strings.Contains(guidance, "only if this error persists") {
			t.Fatalf("expired token suggested a retry: %q", guidance)
		}
	})

	t.Run("transient network error", func(t *testing.T) {
		tokenErr := fmt.Errorf("refreshing token for user@example.com: %w", errors.New("dial tcp: i/o timeout"))
		status, guidance := describeTokenCheckError(tokenErr)

		if status != "transient credential or network error: refreshing token for user@example.com: dial tcp: i/o timeout" {
			t.Fatalf("status = %q", status)
		}
		wantGuidance := "Retry the check and verify network connectivity first. Run 'gsuite-mcp auth' only if this error persists."
		if guidance != wantGuidance {
			t.Fatalf("guidance = %q", guidance)
		}
		if !strings.Contains(status, "dial tcp: i/o timeout") {
			t.Fatalf("underlying error not preserved: %q", status)
		}
		if guidance == "Run 'gsuite-mcp auth' and sign in with this account to fix." ||
			guidance == "Run 'gsuite-mcp auth' and sign in with this account to re-authenticate." {
			t.Fatalf("transient error used unconditional re-auth guidance: %q", guidance)
		}
	})

	t.Run("invalid_grant text without sentinel stays transient", func(t *testing.T) {
		// Classification uses errors.Is(auth.ErrAuthExpired), not a substring match.
		tokenErr := errors.New("oauth2: invalid_grant")
		status, guidance := describeTokenCheckError(tokenErr)

		if strings.Contains(status, "expired or revoked") {
			t.Fatalf("status = %q", status)
		}
		if !strings.Contains(status, "oauth2: invalid_grant") {
			t.Fatalf("underlying error not preserved: %q", status)
		}
		if !strings.Contains(guidance, "only if this error persists") {
			t.Fatalf("guidance = %q", guidance)
		}
	})
}
