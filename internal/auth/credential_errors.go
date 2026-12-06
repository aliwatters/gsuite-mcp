package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// credentialParseError reports a credential file that could not be decoded.
// It carries only the account, a failure category and, for a field-level
// failure, the name of one known field. The decoder's own error is dropped
// because it can echo credential text such as a malformed expiry value.
type credentialParseError struct {
	account string
	reason  string // "invalid JSON" or "invalid field"
	field   string // set when reason is "invalid field"
}

func (e *credentialParseError) Error() string {
	if e.field != "" {
		return fmt.Sprintf("parsing credentials for %s: %s %q", e.account, e.reason, e.field)
	}
	return fmt.Sprintf("parsing credentials for %s: %s", e.account, e.reason)
}

// newCredentialParseError classifies why data is not a valid Token without
// retaining any of its content.
func newCredentialParseError(account string, data []byte) *credentialParseError {
	perr := &credentialParseError{account: account, reason: "invalid JSON"}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return perr
	}
	// Fixed field list: only these constant names can appear in a log line.
	fields := []struct {
		name string
		dst  any
	}{
		{"token", new(string)},
		{"refresh_token", new(string)},
		{"token_uri", new(string)},
		{"client_id", new(string)},
		{"client_secret", new(string)},
		{"scopes", new([]string)},
		{"scope_provenance", new(string)},
		{"expiry", new(time.Time)},
	}
	for _, f := range fields {
		v, ok := raw[f.name]
		if !ok {
			continue
		}
		if json.Unmarshal(v, f.dst) != nil {
			perr.reason = "invalid field"
			perr.field = f.name
			return perr
		}
	}
	return perr
}

// credentialLoadFailureSummary describes a loadTokenFromFile error without
// echoing its text, which could contain credential content.
func credentialLoadFailureSummary(err error) string {
	var perr *credentialParseError
	switch {
	case errors.As(err, &perr):
		if perr.field != "" {
			return fmt.Sprintf("reason=%q field=%q", perr.reason, perr.field)
		}
		return fmt.Sprintf("reason=%q", perr.reason)
	case errors.Is(err, ErrNoCredentials):
		return `reason="no credentials"`
	default:
		return `reason="read error"`
	}
}
