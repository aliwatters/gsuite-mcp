package gmail

import (
	"strings"
	"testing"

	"google.golang.org/api/gmail/v1"
)

func TestParseMessagesHeaderMode(t *testing.T) {
	tests := []struct {
		name     string
		args     map[string]any
		want     HeaderMode
		errParts []string
	}{
		{name: "nil args", args: nil, want: HeaderModeSummary},
		{name: "missing", args: map[string]any{}, want: HeaderModeSummary},
		{name: "nil value", args: map[string]any{"headers": nil}, want: HeaderModeSummary},
		{name: "empty", args: map[string]any{"headers": ""}, want: HeaderModeSummary},
		{name: "summary", args: map[string]any{"headers": "summary"}, want: HeaderModeSummary},
		{name: "trimmed raw", args: map[string]any{"headers": " raw "}, want: HeaderModeRaw},
		{name: "trimmed triage", args: map[string]any{"headers": " triage "}, want: HeaderModeTriage},
		{
			name:     "invalid string",
			args:     map[string]any{"headers": "compact"},
			errParts: []string{"headers", "compact", "summary", "raw", "triage"},
		},
		{
			name:     "default string rejected",
			args:     map[string]any{"headers": "default"},
			errParts: []string{"headers", "default", "summary", "raw", "triage"},
		},
		{
			name:     "wrong type",
			args:     map[string]any{"headers": 42},
			errParts: []string{"headers", "int", "summary", "raw", "triage"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, errResult := parseMessagesHeaderMode(tt.args)
			if len(tt.errParts) == 0 {
				if errResult != nil {
					t.Fatalf("unexpected error: %v", errResult.Content)
				}
				if got != tt.want {
					t.Fatalf("got %q, want %q", got, tt.want)
				}
				return
			}
			if got != "" {
				t.Fatalf("got %q on error, want empty", got)
			}
			assertEnumError(t, errResult, tt.errParts...)
		})
	}
}

func TestParseTriageAuth(t *testing.T) {
	tests := []struct {
		name    string
		headers []*gmail.MessagePartHeader
		want    TriageAuth
	}{
		{
			name:    "no auth headers",
			headers: []*gmail.MessagePartHeader{{Name: "From", Value: "sender@example.com"}},
			want:    TriageAuth{SPF: "none", DKIM: "none", DMARC: "none"},
		},
		{
			name: "all pass with header.i only",
			headers: []*gmail.MessagePartHeader{
				{
					Name: "Authentication-Results",
					Value: "mx.example.com;\r\n" +
						"       dkim=pass header.i=@updates.example.org header.s=sel1 header.b=AbCdEfGh;\r\n" +
						"       spf=pass (mx.example.com: domain of bounce@updates.example.org designates 192.0.2.10 as permitted sender) smtp.mailfrom=bounce@updates.example.org;\r\n" +
						"       dmarc=pass (p=REJECT sp=REJECT dis=NONE) header.from=updates.example.org",
				},
			},
			want: TriageAuth{SPF: "pass", DKIM: "pass", DMARC: "pass", DKIMDomain: "updates.example.org"},
		},
		{
			name: "header.d preferred over header.i and normalized lowercase",
			headers: []*gmail.MessagePartHeader{
				{
					Name:  "Authentication-Results",
					Value: `mx.example.com; dkim=pass header.i="mailer@Sub.Example.NET" header.d="Mail.Example.ORG."`,
				},
			},
			want: TriageAuth{SPF: "none", DKIM: "pass", DMARC: "none", DKIMDomain: "mail.example.org"},
		},
		{
			name: "comments with semicolons and quoted reasons",
			headers: []*gmail.MessagePartHeader{
				{
					Name: "Authentication-Results",
					Value: `mx.example.com; dkim=fail (1024-bit key; unprotected) reason="signature; verification failed" header.d=bad.example.com; ` +
						`spf=softfail (mx.example.com: transitioning; spf=pass inside comment ignored) smtp.mailfrom=user@bad.example.com; ` +
						`dmarc=permerror header.from=bad.example.com`,
				},
			},
			want: TriageAuth{SPF: "fail", DKIM: "fail", DMARC: "fail", DKIMDomain: "bad.example.com"},
		},
		{
			name: "multiple dkim clauses prefer pass and its domain",
			headers: []*gmail.MessagePartHeader{
				{
					Name: "Authentication-Results",
					Value: "mx.example.com; " +
						"dkim=fail header.d=broken.example.com; " +
						"dkim=pass header.i=@list.example.org header.s=list1; " +
						"dkim=fail header.d=other.example.net; " +
						"spf=pass smtp.mailfrom=list@list.example.org; " +
						"dmarc=pass header.from=list.example.org",
				},
			},
			want: TriageAuth{SPF: "pass", DKIM: "pass", DMARC: "pass", DKIMDomain: "list.example.org"},
		},
		{
			name: "multiple dkim clauses all fail selects first failing domain",
			headers: []*gmail.MessagePartHeader{
				{
					Name: "Authentication-Results",
					Value: "mx.example.com; " +
						"dkim=none; " +
						"dkim=permerror header.d=first-fail.example.com; " +
						"dkim=fail header.d=second-fail.example.com",
				},
			},
			want: TriageAuth{SPF: "none", DKIM: "fail", DMARC: "none", DKIMDomain: "first-fail.example.com"},
		},
		{
			name: "temperror and neutral map to none",
			headers: []*gmail.MessagePartHeader{
				{
					Name:  "Authentication-Results",
					Value: "mx.example.com; spf=temperror; dkim=neutral; dmarc=temperror",
				},
			},
			want: TriageAuth{SPF: "none", DKIM: "none", DMARC: "none"},
		},
		{
			name: "received-spf fallback when authentication-results absent",
			headers: []*gmail.MessagePartHeader{
				{
					Name:  "Received-SPF",
					Value: "pass (mx.example.com: domain of sender@example.org designates 192.0.2.5 as permitted sender) client-ip=192.0.2.5;",
				},
			},
			want: TriageAuth{SPF: "pass", DKIM: "none", DMARC: "none"},
		},
		{
			name: "received-spf softfail fallback when authentication-results lacks spf",
			headers: []*gmail.MessagePartHeader{
				{
					Name:  "Authentication-Results",
					Value: "mx.example.com; dkim=pass header.d=example.org; dmarc=fail",
				},
				{
					Name:  "Received-SPF",
					Value: "softfail (mx.example.com: transitioning sender) client-ip=192.0.2.6;",
				},
			},
			want: TriageAuth{SPF: "fail", DKIM: "pass", DMARC: "fail", DKIMDomain: "example.org"},
		},
		{
			name: "explicit spf=none in authentication-results not overridden by received-spf",
			headers: []*gmail.MessagePartHeader{
				{
					Name:  "Authentication-Results",
					Value: "mx.example.com; spf=none smtp.helo=mail.example.com",
				},
				{
					Name:  "Received-SPF",
					Value: "pass (upstream relay)",
				},
			},
			want: TriageAuth{SPF: "none", DKIM: "none", DMARC: "none"},
		},
		{
			name: "first authentication-results wins per method",
			headers: []*gmail.MessagePartHeader{
				{
					Name:  "Authentication-Results",
					Value: "mx.example.com; spf=pass; dkim=pass header.d=top.example.com; dmarc=pass",
				},
				{
					Name:  "Authentication-Results",
					Value: "relay.example.net; spf=fail; dkim=fail header.d=old.example.net; dmarc=fail",
				},
			},
			want: TriageAuth{SPF: "pass", DKIM: "pass", DMARC: "pass", DKIMDomain: "top.example.com"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseTriageAuth(tt.headers)
			if got != tt.want {
				t.Fatalf("parseTriageAuth() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestApplyTriageHeaders_OmitsEmptyValuesAndNilPayload(t *testing.T) {
	// Minimal format (nil payload) leaves headers and auth absent.
	minimal := FormatMessageWithOptions(&gmail.Message{Id: "m1", ThreadId: "t1"}, FormatMessageOptions{})
	applyTriageHeaders(minimal, &gmail.Message{Id: "m1", ThreadId: "t1"})
	if _, ok := minimal["headers"]; ok {
		t.Error("expected headers to remain absent when Payload is nil")
	}
	if _, ok := minimal["auth"]; ok {
		t.Error("expected auth to remain absent when Payload is nil")
	}

	// Non-nil payload omits blank triage headers while preserving non-empty ones.
	msg := &gmail.Message{
		Id:       "m2",
		ThreadId: "t2",
		Payload: &gmail.MessagePart{
			Headers: []*gmail.MessagePartHeader{
				{Name: "From", Value: "sender@example.com"},
				{Name: "To", Value: "   "},
				{Name: "Subject", Value: "=?UTF-8?Q?Hello_World?="},
				{Name: "Return-Path", Value: "<bounce@example.com>"},
				{Name: "List-Unsubscribe", Value: "<https://unsubscribe.example.org/u>"},
			},
		},
	}
	formatted := FormatMessageWithOptions(msg, FormatMessageOptions{})
	applyTriageHeaders(formatted, msg)

	headers, ok := formatted["headers"].(map[string]string)
	if !ok {
		t.Fatalf("expected map[string]string headers, got %T", formatted["headers"])
	}
	if len(headers) != 2 {
		t.Fatalf("expected 2 non-empty triage headers, got %v", headers)
	}
	if headers["from"] != "sender@example.com" {
		t.Errorf("from = %q, want %q", headers["from"], "sender@example.com")
	}
	if headers["subject"] != "Hello World" {
		t.Errorf("subject = %q, want %q", headers["subject"], "Hello World")
	}
	if _, present := headers["to"]; present {
		t.Error("expected whitespace-only To header to be omitted")
	}
	if _, present := headers["return-path"]; present || strings.Contains(headers["subject"], "bounce") {
		t.Error("expected non-triage headers to be omitted")
	}
}
