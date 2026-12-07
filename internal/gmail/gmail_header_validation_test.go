package gmail

import (
	"strings"
	"testing"
)

func TestValidateEmailHeaders(t *testing.T) {
	for _, field := range []string{"subject", "to", "cc", "bcc", "from", "reply-to"} {
		for _, value := range []string{"a\rb", "a\nb", "a\r\nb", "a\x00b"} {
			t.Run(field+"/"+value, func(t *testing.T) {
				msg := EmailMessage{}
				switch field {
				case "subject":
					msg.Subject = value
				case "to":
					msg.To = value
				case "cc":
					msg.Cc = value
				case "bcc":
					msg.Bcc = value
				case "from":
					msg.From = value
				case "reply-to":
					msg.ReplyTo = value
				}
				if _, err := buildEmailMessage(msg); err == nil || !strings.Contains(err.Error(), field) {
					t.Fatalf("expected %s validation error, got %v", field, err)
				}
			})
		}
	}
	if _, err := buildEmailMessage(EmailMessage{ExtraHeaders: map[string]string{"Bad Name": "x"}}); err == nil {
		t.Fatal("expected invalid header name error")
	}
	if _, err := buildEmailMessage(EmailMessage{Subject: "café"}); err != nil {
		t.Fatalf("unicode subject rejected: %v", err)
	}
	if _, err := buildEmailMessage(EmailMessage{ExtraHeaders: map[string]string{"In-Reply-To": "id\r\nBcc: x"}}); err == nil {
		t.Fatal("expected reply header validation error")
	}
}

func TestThreadingHeadersUnfoldBeforeValidation(t *testing.T) {
	raw, err := buildEmailMessage(EmailMessage{
		To:      "to@example.com",
		Subject: "Hello",
		Body:    "Body",
		ExtraHeaders: map[string]string{
			"In-Reply-To": "<child@example.com>\r\n\t",
			"References":  "<root@example.com>\r\n <child@example.com>",
		},
	})
	if err != nil {
		t.Fatalf("folded threading headers rejected: %v", err)
	}
	decoded := decodeRawEmail(t, raw)
	headers := rawHeaders(t, decoded)
	if got := headers.Get("In-Reply-To"); got != "<child@example.com>" {
		t.Errorf("In-Reply-To = %q", got)
	}
	if got := headers.Get("References"); got != "<root@example.com> <child@example.com>" {
		t.Errorf("References = %q", got)
	}
	if strings.Contains(decoded, "\r\n ") {
		t.Fatalf("short References was folded:\n%s", decoded)
	}

	for _, injected := range []string{
		"<id@example.com>\r\nBcc: evil@example.com",
		"<id@example.com>\nBcc: evil@example.com",
		"<id@example.com>\rBcc: evil@example.com",
	} {
		if _, err := buildEmailMessage(EmailMessage{ExtraHeaders: map[string]string{"References": injected}}); err == nil || !strings.Contains(err.Error(), "References") {
			t.Fatalf("injected References %q err = %v", injected, err)
		}
		if _, err := buildEmailMessage(EmailMessage{ExtraHeaders: map[string]string{"In-Reply-To": injected}}); err == nil || !strings.Contains(err.Error(), "In-Reply-To") {
			t.Fatalf("injected In-Reply-To %q err = %v", injected, err)
		}
	}
}

func TestReferencesFoldedAtLineLimit(t *testing.T) {
	name := "References"
	prefix := len(name) + len(": ")
	fitted := strings.Repeat("a", rfc5322MaxLineLen-prefix)
	if got := foldHeaderAtWhitespace(name, fitted); got != fitted {
		t.Fatalf("value at the line limit was folded: %q", got[:20])
	}
	over := fitted + " b"
	folded := foldHeaderAtWhitespace(name, over)
	if !strings.Contains(folded, "\r\n ") {
		t.Fatal("value past the line limit was not folded at whitespace")
	}
	for i, line := range strings.Split(name+": "+folded, "\r\n") {
		if len(line) > rfc5322MaxLineLen {
			t.Errorf("line %d is %d octets", i, len(line))
		}
	}

	id := "<" + strings.Repeat("a", 40) + "@example.com>"
	ids := make([]string, 30)
	for i := range ids {
		ids[i] = id
	}
	references := strings.Join(ids, " ")
	raw, err := buildEmailMessage(EmailMessage{
		To:           "to@example.com",
		Subject:      "Hello",
		Body:         "Body",
		ExtraHeaders: map[string]string{"References": references},
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded := decodeRawEmail(t, raw)
	assertHeaderLinesWithin(t, decoded, rfc5322MaxLineLen)
	if !strings.Contains(decoded, "\r\n ") {
		t.Fatal("long References header was written as one line")
	}
	if got := rawHeaders(t, decoded).Get("References"); got != references {
		t.Fatalf("unfolded References changed: %q", got)
	}
}
