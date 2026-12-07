package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/server"
	"google.golang.org/api/gmail/v1"
)

const fwdOrigID = "orig-1"
const fwdOrigThread = "thread-orig"

// fwdLeaf is a decoded leaf of a parsed outgoing MIME tree.
type fwdLeaf struct {
	mediaType string
	params    map[string]string
	header    textproto.MIMEHeader
	cte       string
	body      []byte // transfer-decoded
	rawBody   []byte // as serialized
}

func seedForwardOriginal(m *MockGmailService, raw string) {
	m.Messages[fwdOrigID] = &gmail.Message{
		Id:       fwdOrigID,
		ThreadId: fwdOrigThread,
		LabelIds: []string{"INBOX", "UNREAD"},
		Raw:      base64.URLEncoding.EncodeToString([]byte(raw)),
	}
}

func forwardArgs(extra map[string]any) map[string]any {
	args := map[string]any{"message_id": fwdOrigID, "to": "dest@example.com"}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func runForward(t *testing.T, fx *GmailTestFixtures, extra map[string]any) map[string]any {
	t.Helper()
	result, err := TestableGmailForward(t.Context(), makeRequest(forwardArgs(extra)), fx.Deps)
	return requireToolSuccess(t, result, err)
}

func runForwardExpectError(t *testing.T, fx *GmailTestFixtures, extra map[string]any, wantSubstr string) string {
	t.Helper()
	result, err := TestableGmailForward(t.Context(), makeRequest(forwardArgs(extra)), fx.Deps)
	if err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected error result, got %s", getTextResult(result))
	}
	text := getTextResult(result)
	if wantSubstr != "" && !strings.Contains(text, wantSubstr) {
		t.Fatalf("error %q does not contain %q", text, wantSubstr)
	}
	assertNotCalled(t, fx.MockService, "SendMessage")
	assertNotCalled(t, fx.MockService, "ModifyMessage")
	return text
}

func assertNotCalled(t *testing.T, m *MockGmailService, method string) {
	t.Helper()
	for _, call := range m.MethodCalls {
		if call.Method == method {
			t.Fatalf("%s must not be called; calls=%v", method, m.MethodCalls)
		}
	}
}

func sentForwardRaw(t *testing.T, fx *GmailTestFixtures) string {
	t.Helper()
	return decodeRawEmail(t, lastGmailMessageArg(t, fx, "SendMessage").Raw)
}

func parseForwardMessage(t *testing.T, raw string) (mail.Header, []fwdLeaf) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("read outgoing message: %v\n%s", err, raw)
	}
	body, err := io.ReadAll(msg.Body)
	if err != nil {
		t.Fatal(err)
	}
	var leaves []fwdLeaf
	collectForwardLeaves(t, textproto.MIMEHeader(msg.Header), body, 0, &leaves)
	return msg.Header, leaves
}

func collectForwardLeaves(t *testing.T, header textproto.MIMEHeader, body []byte, depth int, out *[]fwdLeaf) {
	t.Helper()
	if depth > 40 {
		t.Fatal("test parser recursion limit")
	}
	ct := header.Get("Content-Type")
	if ct == "" {
		ct = "text/plain; charset=us-ascii"
	}
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		t.Fatalf("parse Content-Type %q: %v", ct, err)
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := mr.NextRawPart()
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				t.Fatalf("read %s part: %v", mediaType, err)
			}
			partBody, err := io.ReadAll(part)
			if err != nil {
				t.Fatalf("read %s part body: %v", mediaType, err)
			}
			collectForwardLeaves(t, part.Header, partBody, depth+1, out)
		}
	}
	cte := strings.ToLower(header.Get("Content-Transfer-Encoding"))
	decoded := body
	switch cte {
	case "quoted-printable":
		decoded, err = io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
	case "base64":
		decoded, err = base64.StdEncoding.DecodeString(strings.NewReplacer("\r", "", "\n", "").Replace(string(body)))
	}
	if err != nil {
		t.Fatalf("decode %s (%s): %v", mediaType, cte, err)
	}
	*out = append(*out, fwdLeaf{mediaType: mediaType, params: params, header: header, cte: cte, body: decoded, rawBody: body})
}

func leavesOfType(leaves []fwdLeaf, mediaType string) []fwdLeaf {
	var out []fwdLeaf
	for _, l := range leaves {
		if l.mediaType == mediaType {
			out = append(out, l)
		}
	}
	return out
}

func singleLeaf(t *testing.T, leaves []fwdLeaf, mediaType string) fwdLeaf {
	t.Helper()
	found := leavesOfType(leaves, mediaType)
	if len(found) != 1 {
		t.Fatalf("expected one %s leaf, got %d: %+v", mediaType, len(found), leaves)
	}
	return found[0]
}

const fwdPlainOriginal = "Received: from mx.example.net by example.com\r\n" +
	"X-Internal-Secret: should-not-leak\r\n" +
	"Message-ID: <orig@example.com>\r\n" +
	"From: Alice <alice@example.com>\r\n" +
	"To: Bob <bob@example.com>\r\n" +
	"Cc: Carol <carol@example.com>\r\n" +
	"Date: Mon, 1 Dec 2026 10:00:00 +0000\r\n" +
	"Subject: Quarterly numbers\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
	"Content-Transfer-Encoding: 7bit\r\n" +
	"\r\n" +
	"Original body line.\r\n"

func TestGmailForward_PlainInline(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)

	resp := runForward(t, fx, map[string]any{"note": "FYI see below", "cc": "copy@example.com"})
	if resp["thread_id"] == fwdOrigThread {
		t.Fatal("forward must start a new thread")
	}
	if lastGmailMessageArg(t, fx, "SendMessage").Raw == "" {
		t.Fatal("empty raw")
	}
	if !metadataRead(fx.MockService, "GetMessage", "raw") {
		t.Fatal("expected raw GetMessage of original")
	}
	if _, ok := resp["original_updated"]; ok {
		t.Fatal("original_updated must be absent without add_labels/archive_original")
	}
	assertNotCalled(t, fx.MockService, "ModifyMessage")

	raw := sentForwardRaw(t, fx)
	header, leaves := parseForwardMessage(t, raw)
	if got := header.Get("Subject"); got != "Fwd: Quarterly numbers" {
		t.Errorf("Subject = %q", got)
	}
	if header.Get("To") != "dest@example.com" || header.Get("Cc") != "copy@example.com" {
		t.Errorf("To=%q Cc=%q", header.Get("To"), header.Get("Cc"))
	}
	for _, leaked := range []string{"Received", "X-Internal-Secret", "Message-Id"} {
		if header.Get(leaked) != "" {
			t.Errorf("original header %s leaked into the forward", leaked)
		}
	}
	plain := singleLeaf(t, leaves, "text/plain")
	if !strings.EqualFold(plain.params["charset"], "utf-8") {
		t.Errorf("charset = %q", plain.params["charset"])
	}
	body := string(plain.body)
	for _, want := range []string{
		"FYI see below",
		forwardHeaderLine,
		"From: Alice <alice@example.com>",
		"Date: Mon, 1 Dec 2026 10:00:00 +0000",
		"Subject: Quarterly numbers",
		"To: Bob <bob@example.com>",
		"Cc: Carol <carol@example.com>",
		"Original body line.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("forward body missing %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "FYI see below") > strings.Index(body, forwardHeaderLine) ||
		strings.Index(body, forwardHeaderLine) > strings.Index(body, "Original body line.") {
		t.Errorf("note, header block and original body out of order:\n%s", body)
	}
}

func TestGmailForward_HTMLInlineEscapesNoteAndHeaders(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, "From: \"A <&> B\" <a@example.com>\r\n"+
		"To: b@example.com\r\n"+
		"Subject: Report\r\n"+
		"Content-Type: text/html; charset=utf-8\r\n"+
		"Content-Transfer-Encoding: quoted-printable\r\n"+
		"\r\n"+
		"<html><head><title>t</title></head><BODY class=3D\"x\"><p>Hello =\r\nworld</p></BODY></html>\r\n")

	runForward(t, fx, map[string]any{"note": "<b>check</b> & reply"})
	_, leaves := parseForwardMessage(t, sentForwardRaw(t, fx))
	htmlLeaf := singleLeaf(t, leaves, "text/html")
	doc := string(htmlLeaf.body)
	if !strings.Contains(doc, "&lt;b&gt;check&lt;/b&gt; &amp; reply") {
		t.Errorf("note not escaped:\n%s", doc)
	}
	if strings.Contains(doc, "<b>check</b>") {
		t.Errorf("raw note HTML injected:\n%s", doc)
	}
	if !strings.Contains(doc, "&lt;&amp;&gt;") {
		t.Errorf("forwarded header text not escaped:\n%s", doc)
	}
	bodyTag := strings.Index(doc, `<BODY class="x">`)
	prefixAt := strings.Index(doc, forwardHeaderLine)
	if bodyTag < 0 || prefixAt < bodyTag || prefixAt > strings.Index(doc, "<p>Hello world</p>") {
		t.Errorf("prefix not inserted just inside <body>:\n%s", doc)
	}
}

func TestInsertHTMLPrefix(t *testing.T) {
	istanbul := string(rune(0x0130)) + "stanbul"
	title := "<html><head><title>" + istanbul + "</title></head><body><p>Merhaba</p></body></html>"
	invalid := string([]byte{0x92}) + "<body><p>Hi</p>"
	shortInvalid := strings.Repeat(string([]byte{0x92}), 8) + "<body>x"
	cases := []struct{ in, want string }{
		{"<p>x</p>", "P<p>x</p>"},
		{"<html><body><p>x</p></body></html>", "<html><body>P<p>x</p></body></html>"},
		{"<bodyguard>x</bodyguard><body\nid=1>y", "<bodyguard>x</bodyguard><body\nid=1>Py"},
		{"<body", "P<body"},
		{"<BODY>x", "<BODY>Px"},
		{string(rune(0x0130)) + "<body>x", string(rune(0x0130)) + "<body>Px"},
		{title, "<html><head><title>" + istanbul + "</title></head><body>P<p>Merhaba</p></body></html>"},
		{"<body title=\"" + istanbul + "\">x", "<body title=\"" + istanbul + "\">Px"},
		{invalid, string([]byte{0x92}) + "<body>P<p>Hi</p>"},
		{shortInvalid, strings.Repeat(string([]byte{0x92}), 8) + "<body>Px"},
	}
	for _, tc := range cases {
		if got := insertHTMLPrefix(tc.in, "P"); got != tc.want {
			t.Errorf("insertHTMLPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestGmailForward_HTMLPrefixKeepsOriginalOffsets(t *testing.T) {
	fx := NewGmailTestFixtures()
	title := string(rune(0x0130)) + "stanbul"
	seedForwardOriginal(fx.MockService, "From: a@example.com\r\n"+
		"To: b@example.com\r\n"+
		"Subject: Report\r\n"+
		"Content-Type: text/html; charset=utf-8\r\n"+
		"\r\n"+
		"<html><head><title>"+title+"</title></head><body><p>Merhaba</p></body></html>\r\n")
	runForward(t, fx, map[string]any{"note": "see"})
	_, leaves := parseForwardMessage(t, sentForwardRaw(t, fx))
	doc := string(singleLeaf(t, leaves, "text/html").body)
	bodyAt := strings.Index(doc, "<body>")
	if bodyAt < 0 {
		t.Fatalf("body tag damaged:\n%s", doc)
	}
	if !strings.HasPrefix(doc[bodyAt+len("<body>"):], "<div>see</div>") {
		t.Fatalf("prefix not immediately inside body:\n%s", doc)
	}
	if !strings.Contains(doc, "<title>"+title+"</title>") {
		t.Errorf("title changed:\n%s", doc)
	}
	if !strings.Contains(doc, "<p>Merhaba</p>") {
		t.Errorf("body text changed:\n%s", doc)
	}
}

func TestGmailForward_MultipartAlternative(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, "From: a@example.com\r\n"+
		"Subject: Alt\r\n"+
		"MIME-Version: 1.0\r\n"+
		"Content-Type: multipart/alternative; boundary=\"ALT\"\r\n"+
		"\r\n"+
		"preamble\r\n"+
		"--ALT\r\n"+
		"Content-Type: text/plain; charset=us-ascii\r\n"+
		"\r\n"+
		"plain version\r\n"+
		"--ALT\r\n"+
		"Content-Type: text/html; charset=utf-8\r\n"+
		"Content-Transfer-Encoding: base64\r\n"+
		"\r\n"+
		base64.StdEncoding.EncodeToString([]byte("<p>html version</p>"))+"\r\n"+
		"--ALT--\r\n")

	runForward(t, fx, map[string]any{"note": "see"})
	header, leaves := parseForwardMessage(t, sentForwardRaw(t, fx))
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" || params["boundary"] == "ALT" {
		t.Fatalf("Content-Type = %q (want multipart/alternative with a fresh boundary)", header.Get("Content-Type"))
	}
	plain := string(singleLeaf(t, leaves, "text/plain").body)
	htmlDoc := string(singleLeaf(t, leaves, "text/html").body)
	if !strings.Contains(plain, forwardHeaderLine) || !strings.Contains(plain, "plain version") || !strings.Contains(plain, "see") {
		t.Errorf("plain alternative:\n%s", plain)
	}
	if !strings.Contains(htmlDoc, forwardHeaderLine) || !strings.Contains(htmlDoc, "<p>html version</p>") || !strings.Contains(htmlDoc, "see") {
		t.Errorf("html alternative:\n%s", htmlDoc)
	}
}

func TestGmailForward_NestedRelatedAndAttachmentsPreserved(t *testing.T) {
	image := []byte("\x89PNG\r\n\x1a\nimage-bytes\x00\xff")
	pdf := []byte("%PDF-1.7 binary \x00\x01\x02 end")
	raw := "From: a@example.com\r\n" +
		"To: b@example.com\r\n" +
		"Subject: Nested\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"MIX\"\r\n" +
		"\r\n" +
		"--MIX\r\n" +
		"Content-Type: multipart/alternative; boundary=\"ALT\"\r\n" +
		"\r\n" +
		"--ALT\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"plain body\r\n" +
		"--ALT\r\n" +
		"Content-Type: multipart/related; boundary=\"REL\"; type=\"text/html\"\r\n" +
		"\r\n" +
		"--REL\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"\r\n" +
		"<html><body><img src=\"cid:logo@x\"></body></html>\r\n" +
		"--REL\r\n" +
		"Content-Type: image/png\r\n" +
		"Content-ID: <logo@x>\r\n" +
		"Content-Disposition: inline\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		base64.StdEncoding.EncodeToString(image) + "\r\n" +
		"--REL--\r\n" +
		"--ALT--\r\n" +
		"--MIX\r\n" +
		"Content-Type: application/pdf; name=\"report.pdf\"\r\n" +
		"Content-Disposition: attachment; filename=\"report.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"\r\n" +
		base64.StdEncoding.EncodeToString(pdf) + "\r\n" +
		"--MIX\r\n" +
		"Content-Type: text/plain; charset=utf-8; name=\"notes.txt\"\r\n" +
		"Content-Disposition: attachment; filename=\"notes.txt\"\r\n" +
		"\r\n" +
		"attached notes stay untouched\r\n" +
		"--MIX--\r\n"
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, raw)

	runForward(t, fx, nil)
	_, leaves := parseForwardMessage(t, sentForwardRaw(t, fx))

	png := singleLeaf(t, leaves, "image/png")
	if !bytes.Equal(png.body, image) {
		t.Errorf("inline image bytes changed")
	}
	if png.header.Get("Content-Id") != "<logo@x>" {
		t.Errorf("Content-ID = %q", png.header.Get("Content-Id"))
	}
	pdfLeaf := singleLeaf(t, leaves, "application/pdf")
	if !bytes.Equal(pdfLeaf.body, pdf) {
		t.Errorf("pdf bytes changed")
	}
	if !strings.Contains(pdfLeaf.header.Get("Content-Disposition"), "report.pdf") {
		t.Errorf("pdf disposition = %q", pdfLeaf.header.Get("Content-Disposition"))
	}

	plains := leavesOfType(leaves, "text/plain")
	if len(plains) != 2 {
		t.Fatalf("expected body + attachment text/plain leaves, got %d", len(plains))
	}
	if !strings.Contains(string(plains[0].body), forwardHeaderLine) || !strings.Contains(string(plains[0].body), "plain body") {
		t.Errorf("plain body not prefixed:\n%s", plains[0].body)
	}
	if string(plains[1].body) != "attached notes stay untouched" || plains[1].params["name"] != "notes.txt" {
		t.Errorf("text attachment changed: %q params=%v", plains[1].body, plains[1].params)
	}
	htmlLeaf := singleLeaf(t, leaves, "text/html")
	if !strings.Contains(string(htmlLeaf.body), forwardHeaderLine) || !strings.Contains(string(htmlLeaf.body), `cid:logo@x`) {
		t.Errorf("related html root not prefixed:\n%s", htmlLeaf.body)
	}
}

func TestGmailForward_Latin1QuotedPrintableBody(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, "From: a@example.com\r\n"+
		"Subject: Menu\r\n"+
		"Content-Type: text/plain; charset=iso-8859-1\r\n"+
		"Content-Transfer-Encoding: quoted-printable\r\n"+
		"\r\n"+
		"caf=E9 =80 5\r\n")
	runForward(t, fx, nil)
	_, leaves := parseForwardMessage(t, sentForwardRaw(t, fx))
	plain := singleLeaf(t, leaves, "text/plain")
	if !strings.Contains(string(plain.body), "café € 5") {
		t.Errorf("body not converted to UTF-8: %q", plain.body)
	}
	if !strings.EqualFold(plain.params["charset"], "utf-8") || plain.cte != "quoted-printable" {
		t.Errorf("charset=%q cte=%q", plain.params["charset"], plain.cte)
	}
}

func TestGmailForward_NonTextOriginalIsWrapped(t *testing.T) {
	fx := NewGmailTestFixtures()
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF only"))
	seedForwardOriginal(fx.MockService, "From: a@example.com\r\n"+
		"Subject: Scan\r\n"+
		"Content-Type: application/pdf; name=scan.pdf\r\n"+
		"Content-Transfer-Encoding: base64\r\n"+
		"\r\n"+pdf+"\r\n")
	runForward(t, fx, map[string]any{"note": "scan attached"})
	header, leaves := parseForwardMessage(t, sentForwardRaw(t, fx))
	if !strings.HasPrefix(header.Get("Content-Type"), "multipart/mixed") {
		t.Fatalf("Content-Type = %q", header.Get("Content-Type"))
	}
	if !strings.Contains(string(singleLeaf(t, leaves, "text/plain").body), "scan attached") {
		t.Error("forward header part missing note")
	}
	if string(singleLeaf(t, leaves, "application/pdf").body) != "%PDF only" {
		t.Error("pdf body changed")
	}
}

func TestGmailForward_AsAttachmentPreservesRawBytes(t *testing.T) {
	cases := map[string]struct {
		raw     string
		wantCTE string
	}{
		"ascii crlf":       {fwdPlainOriginal + "\r\n\r\n", "7bit"},
		"8bit utf-8":       {"From: a@example.com\r\nSubject: x\r\n\r\nGrüße\r\n", "8bit"},
		"bare lf":          {"From: a@example.com\nSubject: x\n\nbody\n", "binary"},
		"no trailing eol":  {"From: a@example.com\r\nSubject: x\r\n\r\nbody", "7bit"},
		"unsupported mime": {"From: a@example.com\r\nSubject: x\r\nContent-Type: text/plain; charset=koi8-r\r\n\r\n\xf0\xd2\xc9\r\n", "8bit"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedForwardOriginal(fx.MockService, tc.raw)
			resp := runForward(t, fx, map[string]any{"as_attachment": true, "note": "see attached"})
			if resp["as_attachment"] != true {
				t.Errorf("as_attachment = %v", resp["as_attachment"])
			}
			raw := sentForwardRaw(t, fx)
			header, leaves := parseForwardMessage(t, raw)
			_, params, err := mime.ParseMediaType(header.Get("Content-Type"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(tc.raw, "--"+params["boundary"]) {
				t.Fatal("boundary collides with original bytes")
			}
			att := singleLeaf(t, leaves, "message/rfc822")
			if !bytes.Equal(att.rawBody, []byte(tc.raw)) {
				t.Fatalf("attached bytes differ:\n got %q\nwant %q", att.rawBody, tc.raw)
			}
			if att.cte != tc.wantCTE {
				t.Errorf("Content-Transfer-Encoding = %q, want %q", att.cte, tc.wantCTE)
			}
			if !strings.Contains(att.header.Get("Content-Disposition"), "forwarded-message.eml") ||
				!strings.HasPrefix(att.header.Get("Content-Disposition"), "attachment") {
				t.Errorf("Content-Disposition = %q", att.header.Get("Content-Disposition"))
			}
			if string(singleLeaf(t, leaves, "text/plain").body) != "see attached" {
				t.Errorf("note part = %q", singleLeaf(t, leaves, "text/plain").body)
			}
		})
	}
}

func TestGmailForward_AsAttachmentDefaultNote(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)
	runForward(t, fx, map[string]any{"as_attachment": true})
	_, leaves := parseForwardMessage(t, sentForwardRaw(t, fx))
	if string(singleLeaf(t, leaves, "text/plain").body) != forwardDefaultAttachmentNote {
		t.Errorf("default note = %q", singleLeaf(t, leaves, "text/plain").body)
	}
}

func TestRFC822TransferEncoding(t *testing.T) {
	long := strings.Repeat("a", 999)
	cases := map[string]string{
		"a\r\nb\r\n":           "7bit",
		"\xc3\xa9\r\n":         "8bit",
		"a\nb":                 "binary",
		"a\rb":                 "binary",
		"a\x00b":               "binary",
		long + "\r\n":          "binary",
		long[:998] + "\r\nb":   "7bit",
		"trailing cr\r":        "binary",
		"":                     "7bit",
		"x\r\n\r\n\r\n\r\n":    "7bit",
		"\xff long ok\r\n\r\n": "8bit",
	}
	for in, want := range cases {
		if got := rfc822TransferEncoding([]byte(in)); got != want {
			t.Errorf("rfc822TransferEncoding(%.20q) = %q, want %q", in, got, want)
		}
	}
}

func TestForwardSubject(t *testing.T) {
	cases := map[string]string{
		"Hello":                           "Fwd: Hello",
		"Fwd: Hello":                      "Fwd: Hello",
		"FWD: Hello":                      "FWD: Hello",
		"fw: Hello":                       "fw: Hello",
		"FW:Hello":                        "FW:Hello",
		"Re: Hello":                       "Fwd: Re: Hello",
		"":                                "Fwd:",
		"=?UTF-8?B?R3LDvMOfZQ==?=":        "Fwd: Grüße",
		"=?UTF-8?Q?Fwd:_caf=C3=A9?=":      "Fwd: café",
		"=?utf-8?q?a=0D=0ABcc:_e@x.com?=": "Fwd: a  Bcc: e@x.com",
	}
	for in, want := range cases {
		if got := forwardSubject(in); got != want {
			t.Errorf("forwardSubject(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGmailForward_UnicodeSubjectAndEncodedCRLF(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, "From: a@example.com\r\n"+
		"Subject: =?utf-8?q?Gr=C3=BC=C3=9Fe=0D=0ABcc:_evil@example.com?=\r\n"+
		"\r\nbody\r\n")
	runForward(t, fx, nil)
	header, _ := parseForwardMessage(t, sentForwardRaw(t, fx))
	if header.Get("Bcc") != "" {
		t.Fatalf("encoded CRLF in the original subject injected Bcc: %q", header.Get("Bcc"))
	}
	decoded, err := new(mime.WordDecoder).DecodeHeader(header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	if decoded != "Fwd: Grüße  Bcc: evil@example.com" {
		t.Errorf("Subject = %q", decoded)
	}
}

func TestGmailForward_HeaderInjectionRejected(t *testing.T) {
	for _, key := range []string{"to", "cc", "bcc"} {
		t.Run(key, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedForwardOriginal(fx.MockService, fwdPlainOriginal)
			runForwardExpectError(t, fx, map[string]any{key: "x@example.com\r\nBcc: evil@example.com"}, "line breaks")
			assertNotCalled(t, fx.MockService, "GetMessage")
		})
	}
}

func TestGmailForward_ArgumentValidation(t *testing.T) {
	cases := map[string]struct {
		args map[string]any
		want string
	}{
		"missing message_id":    {map[string]any{"message_id": " "}, "message_id parameter is required"},
		"missing to":            {map[string]any{"to": ""}, "to parameter is required"},
		"note not string":       {map[string]any{"note": 5}, "note must be a string"},
		"as_attachment string":  {map[string]any{"as_attachment": "yes"}, "as_attachment must be a boolean"},
		"archive string":        {map[string]any{"archive_original": "true"}, "archive_original must be a boolean"},
		"add_labels string":     {map[string]any{"add_labels": "Label_1"}, "add_labels must be an array"},
		"add_labels non-string": {map[string]any{"add_labels": []any{"Label_1", 3}}, "add_labels[1] must be a string"},
		"add_labels blank":      {map[string]any{"add_labels": []any{" "}}, "add_labels[0] must not be blank"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedForwardOriginal(fx.MockService, fwdPlainOriginal)
			runForwardExpectError(t, fx, tc.args, tc.want)
		})
	}
}

func TestGmailForward_MalformedOrOversizedRejectedBeforeSend(t *testing.T) {
	deep := "From: a@example.com\r\nSubject: deep\r\n"
	var tail string
	for i := range 18 {
		deep += fmt.Sprintf("Content-Type: multipart/mixed; boundary=\"B%d\"\r\n\r\n--B%d\r\n", i, i)
		tail = fmt.Sprintf("\r\n--B%d--\r\n", i) + tail
	}
	deep += "Content-Type: text/plain\r\n\r\nx" + tail

	many := "From: a@example.com\r\nSubject: many\r\nContent-Type: multipart/mixed; boundary=\"M\"\r\n\r\n"
	for range forwardMaxMIMEParts + 1 {
		many += "--M\r\nContent-Type: application/octet-stream\r\n\r\nx\r\n"
	}
	many += "--M--\r\n"

	cases := map[string]struct {
		raw  string
		want string
	}{
		"missing closing boundary": {"From: a@example.com\r\nContent-Type: multipart/mixed; boundary=\"X\"\r\n\r\n--X\r\nContent-Type: text/plain\r\n\r\nhi\r\n", "missing its closing boundary"},
		"boundary absent":          {"From: a@example.com\r\nContent-Type: multipart/mixed; boundary=\"X\"\r\n\r\nno parts here\r\n", "not found"},
		"no boundary param":        {"From: a@example.com\r\nContent-Type: multipart/mixed\r\n\r\nx\r\n", "no boundary parameter"},
		"malformed header":         {"From a@example.com\r\n\r\nbody\r\n", "malformed header"},
		"unparseable content-type": {"From: a@example.com\r\nContent-Type: text/plain; charset\r\n\r\nx\r\n", "unparseable Content-Type"},
		"unsupported charset":      {"From: a@example.com\r\nContent-Type: text/plain; charset=koi8-r\r\n\r\nx\r\n", "unsupported charset"},
		"unknown transfer enc":     {"From: a@example.com\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: x-uuencode\r\n\r\nx\r\n", "unsupported Content-Transfer-Encoding"},
		"bad base64 body":          {"From: a@example.com\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\n!!!\r\n", "invalid base64"},
		"base64 multipart":         {"From: a@example.com\r\nContent-Type: multipart/mixed; boundary=X\r\nContent-Transfer-Encoding: base64\r\n\r\n--X\r\n\r\nx\r\n--X--\r\n", "unsupported Content-Transfer-Encoding"},
		"too deep":                 {deep, "deeper than 16"},
		"too many parts":           {many, "more than 256 MIME parts"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedForwardOriginal(fx.MockService, tc.raw)
			text := runForwardExpectError(t, fx, nil, tc.want)
			if !strings.Contains(text, "nothing was sent") || !strings.Contains(text, "as_attachment: true") {
				t.Errorf("diagnostic lacks next step: %s", text)
			}
		})
	}
}

func TestGmailForward_DepthLimitBoundary(t *testing.T) {
	nested := func(levels int) string {
		s := "From: a@example.com\r\nSubject: nest\r\n"
		var tail string
		for i := range levels {
			s += fmt.Sprintf("Content-Type: multipart/mixed; boundary=\"B%d\"\r\n\r\n--B%d\r\n", i, i)
			tail = fmt.Sprintf("\r\n--B%d--\r\n", i) + tail
		}
		return s + "Content-Type: text/plain\r\n\r\nleaf" + tail
	}
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, nested(forwardMaxMIMEDepth))
	runForward(t, fx, nil)

	fx = NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, nested(forwardMaxMIMEDepth+1))
	runForwardExpectError(t, fx, nil, "deeper than 16")
}

func TestGmailForward_MissingOrOversizedRaw(t *testing.T) {
	fx := NewGmailTestFixtures()
	fx.MockService.Messages[fwdOrigID] = &gmail.Message{Id: fwdOrigID, Raw: "  "}
	runForwardExpectError(t, fx, nil, "no raw content")

	fx = NewGmailTestFixtures()
	big := "From: a@example.com\r\nSubject: big\r\n\r\n" + strings.Repeat("a", gmailMaxOutgoingRawBytes)
	seedForwardOriginal(fx.MockService, big)
	runForwardExpectError(t, fx, map[string]any{"as_attachment": true}, "25 MiB")

	fx = NewGmailTestFixtures()
	fx.MockService.GetMessageErrors = map[string]error{fwdOrigID: errors.New("boom")}
	runForwardExpectError(t, fx, nil, "Failed to get original message")
}

func TestGmailForward_OutgoingSizeLimit(t *testing.T) {
	fx := NewGmailTestFixtures()
	// Just under the input limit; the wrapper headers push the forward over it.
	body := strings.Repeat("a", gmailMaxOutgoingRawBytes-64)
	seedForwardOriginal(fx.MockService, "From: a@example.com\r\nSubject: s\r\n\r\n"+body[:len(body)-40])
	runForwardExpectError(t, fx, map[string]any{"as_attachment": true, "note": strings.Repeat("n", 512)}, "exceeding the 25 MiB Gmail send limit")
}

func TestGmailForward_VerifiedFromAlias(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedMailbox(fx.MockService)
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)

	resp := runForward(t, fx, map[string]any{"from": "support@example.com"})
	if resp["sender_status"] != SenderStatusConfirmed || resp["from_source"] != FromSourceExplicit {
		t.Errorf("status=%v source=%v", resp["sender_status"], resp["from_source"])
	}
	if resp["effective_from"] != "support@example.com" || resp["requested_from"] != "support@example.com" {
		t.Errorf("effective=%v requested=%v", resp["effective_from"], resp["requested_from"])
	}
	header, _ := parseForwardMessage(t, sentForwardRaw(t, fx))
	name, addr := decodedMailbox(t, header.Get("From"))
	if name != "Support" || addr != "support@example.com" {
		t.Errorf("From name=%q addr=%q", name, addr)
	}
	if header.Get("Reply-To") != "replies@example.com" {
		t.Errorf("Reply-To = %q", header.Get("Reply-To"))
	}
	assertCallOrder(t, fx.MockService, "ListSendAs", "SendMessage")
	assertNoSendAsMutation(t, fx.MockService)
	if !metadataRead(fx.MockService, "GetMessage", "metadata") {
		t.Fatal("expected sender confirmation read after send")
	}
}

func TestGmailForward_RejectedFrom(t *testing.T) {
	cases := map[string]struct {
		from any
		want string
	}{
		"unverified": {"pending@example.com", "pending"},
		"unknown":    {"stranger@example.com", "cannot send as"},
		"blank":      {"  ", "from is blank"},
		"non-string": {7, "from must be a string"},
		"crlf":       {"support@example.com\r\nBcc: x@y", "line breaks"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedMailbox(fx.MockService)
			seedForwardOriginal(fx.MockService, fwdPlainOriginal)
			runForwardExpectError(t, fx, map[string]any{"from": tc.from}, tc.want)
			assertNoSendAsMutation(t, fx.MockService)
		})
	}

	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)
	fx.MockService.ListSendAsError = errors.New("settings unavailable")
	runForwardExpectError(t, fx, map[string]any{"from": "support@example.com"}, "cannot send as")
}

func seedForwardLabels(m *MockGmailService) {
	m.Labels["Label_1"] = &gmail.Label{Id: "Label_1", Name: "Forwarded"}
	m.Labels["Label_2"] = &gmail.Label{Id: "Label_2", Name: "Dup"}
	m.Labels["Label_3"] = &gmail.Label{Id: "Label_3", Name: "Dup"}
	m.Labels["INBOX"] = &gmail.Label{Id: "INBOX", Name: "INBOX"}
}

func TestGmailForward_AddLabelsRejectedBeforeSend(t *testing.T) {
	cases := map[string]struct {
		labels []any
		want   string
	}{
		"unknown":   {[]any{"Forwarded", "Nope"}, `unknown label "Nope"`},
		"ambiguous": {[]any{"Dup"}, `"Dup" is ambiguous`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedForwardLabels(fx.MockService)
			seedForwardOriginal(fx.MockService, fwdPlainOriginal)
			runForwardExpectError(t, fx, map[string]any{"add_labels": tc.labels}, tc.want)
		})
	}

	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)
	fx.MockService.ListLabelsError = errors.New("labels down")
	runForwardExpectError(t, fx, map[string]any{"add_labels": []any{"Forwarded"}}, "labels down")

	fx = NewGmailTestFixtures()
	seedForwardLabels(fx.MockService)
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)
	runForwardExpectError(t, fx, map[string]any{"add_labels": []any{"INBOX"}, "archive_original": true}, "INBOX")
}

func TestGmailForward_LabelsAndArchiveAfterSend(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardLabels(fx.MockService)
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)

	resp := runForward(t, fx, map[string]any{
		"add_labels":       []any{"Forwarded", "Label_2", "Label_1"},
		"archive_original": true,
	})
	assertCallOrder(t, fx.MockService, "ListLabels", "SendMessage")
	assertCallOrder(t, fx.MockService, "SendMessage", "ModifyMessage")
	call := lastMethodCall(t, fx, "ModifyMessage")
	if call.Args[0] != fwdOrigID {
		t.Fatalf("ModifyMessage target = %v", call.Args[0])
	}
	req := call.Args[1].(*gmail.ModifyMessageRequest)
	if strings.Join(req.AddLabelIds, ",") != "Label_1,Label_2" || strings.Join(req.RemoveLabelIds, ",") != "INBOX" {
		t.Errorf("modify add=%v remove=%v", req.AddLabelIds, req.RemoveLabelIds)
	}
	if resp["original_updated"] != true || resp["archived_original"] != true {
		t.Errorf("result = %v", resp)
	}
	if added, ok := resp["added_labels"].([]any); !ok || len(added) != 2 {
		t.Errorf("added_labels = %v", resp["added_labels"])
	}
	if labels := fx.MockService.Messages[fwdOrigID].LabelIds; labelListHas(labels, "INBOX") || !labelListHas(labels, "Label_1") {
		t.Errorf("original labels = %v", labels)
	}
}

func TestGmailForward_ArchiveOnly(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)
	resp := runForward(t, fx, map[string]any{"archive_original": true, "add_labels": []any{}})
	assertNotCalled(t, fx.MockService, "ListLabels")
	req := lastMethodCall(t, fx, "ModifyMessage").Args[1].(*gmail.ModifyMessageRequest)
	if len(req.AddLabelIds) != 0 || strings.Join(req.RemoveLabelIds, ",") != "INBOX" {
		t.Errorf("modify add=%v remove=%v", req.AddLabelIds, req.RemoveLabelIds)
	}
	if _, ok := resp["added_labels"]; ok {
		t.Error("added_labels must be absent")
	}
	if resp["original_updated"] != true || resp["archived_original"] != true {
		t.Errorf("result = %v", resp)
	}
}

func TestGmailForward_ModifyFailureKeepsSentResult(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedForwardLabels(fx.MockService)
	seedForwardOriginal(fx.MockService, fwdPlainOriginal)
	fx.MockService.ModifyMessageError = errors.New("quota exceeded")

	resp := runForward(t, fx, map[string]any{"add_labels": []any{"Forwarded"}, "archive_original": true})
	if resp["id"] == nil || resp["id"] == "" || resp["thread_id"] == nil || resp["thread_id"] == "" {
		t.Fatalf("sent id/thread missing: %v", resp)
	}
	if resp["original_updated"] != false || resp["original_update_error"] != "quota exceeded" {
		t.Errorf("result = %v", resp)
	}
	if resp["warning"] != forwardOriginalUpdateWarning {
		t.Errorf("warning = %v", resp["warning"])
	}
	if resp["sender_status"] == nil {
		t.Error("sender receipt missing")
	}
	if _, ok := resp["archived_original"]; ok {
		t.Error("archived_original must be absent when the update failed")
	}
}

type sendFailingGmailService struct {
	*MockGmailService
}

func (s sendFailingGmailService) SendMessage(ctx context.Context, message *gmail.Message) (*gmail.Message, error) {
	s.recordCall("SendMessage", message)
	return nil, errors.New("send rejected")
}

func TestGmailForward_SendFailureSkipsOriginalUpdate(t *testing.T) {
	mock := NewMockGmailService()
	seedForwardOriginal(mock, fwdPlainOriginal)
	deps := common.NewTestFixtures[GmailService](sendFailingGmailService{mock}).Deps
	result, err := TestableGmailForward(t.Context(), makeRequest(forwardArgs(map[string]any{"archive_original": true})), deps)
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("expected send error, got %v %s", err, getTextResult(result))
	}
	if !strings.Contains(getTextResult(result), "send rejected") {
		t.Errorf("error = %s", getTextResult(result))
	}
	assertNotCalled(t, mock, "ModifyMessage")
}

func TestGmailForwardSchema(t *testing.T) {
	s := server.NewMCPServer("gsuite-mcp", "test")
	RegisterTools(s)
	var found bool
	for _, tool := range listGmailTools(t, s) {
		if tool.Name != "gmail_forward" {
			continue
		}
		found = true
		for _, p := range []string{"message_id", "to", "cc", "bcc", "note", "as_attachment", "from", "add_labels", "archive_original", "account"} {
			if _, ok := tool.InputSchema.Properties[p]; !ok {
				t.Errorf("gmail_forward schema missing %s", p)
			}
		}
		if strings.Join(tool.InputSchema.Required, ",") != "message_id,to" {
			t.Errorf("required = %v", tool.InputSchema.Required)
		}
		if propertyText(tool.InputSchema.Properties["from"]) != propertyText(map[string]any{"type": "string", "description": gmailFromParamDescription}) {
			t.Errorf("from description differs from gmail_send: %s", propertyText(tool.InputSchema.Properties["from"]))
		}
	}
	if !found {
		t.Fatal("gmail_forward not registered")
	}
}
