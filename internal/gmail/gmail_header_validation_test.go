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
