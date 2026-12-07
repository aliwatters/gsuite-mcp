package gmail

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"mime"
	"mime/quotedprintable"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"
)

const (
	// forwardMaxMIMEDepth bounds multipart nesting in an inline forward.
	forwardMaxMIMEDepth = 16
	// forwardMaxMIMEParts bounds the number of MIME entities walked in an inline forward.
	forwardMaxMIMEParts = 256
	// forwardMaxAddLabels bounds add_labels.
	forwardMaxAddLabels = 100

	forwardAttachmentFilename    = "forwarded-message.eml"
	forwardDefaultAttachmentNote = "Forwarded message attached."
	forwardHeaderLine            = "---------- Forwarded message ---------"
	forwardOriginalUpdateWarning = "forward was sent, but updating the original message failed; do not resend"
	forwardAsAttachmentHint      = "retry with as_attachment: true to forward the original message verbatim"
)

type forwardOptions struct {
	messageID       string
	to              string
	cc              string
	bcc             string
	note            string
	asAttachment    bool
	archiveOriginal bool
	addLabels       []string
}

// TestableGmailForward forwards an existing message, inline or as a
// message/rfc822 attachment, then optionally labels or archives the original.
func TestableGmailForward(ctx context.Context, request mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	opts, errResult := parseForwardOptions(request.GetArguments())
	if errResult != nil {
		log.Printf("gmail_forward: rejecting arguments: %s", toolResultText(errResult))
		return errResult, nil
	}
	if err := validateEmailHeaders(EmailMessage{To: opts.to, Cc: opts.cc, Bcc: opts.bcc}); err != nil {
		log.Printf("gmail_forward: rejecting recipients for message %s: %v", opts.messageID, err)
		return mcp.NewToolResultError(err.Error()), nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	sender, errResult := resolveSenderForTool(ctx, request, deps, svc, false, nil)
	if errResult != nil {
		return errResult, nil
	}

	labelIDs, errResult := resolveForwardLabels(ctx, svc, opts.addLabels)
	if errResult != nil {
		return errResult, nil
	}
	if opts.archiveOriginal && labelListHas(labelIDs, "INBOX") {
		log.Printf("gmail_forward: rejecting message %s: add_labels contains INBOX while archive_original is true", opts.messageID)
		return mcp.NewToolResultError("add_labels contains INBOX while archive_original is true; choose one (nothing was sent)"), nil
	}

	orig, err := svc.GetMessage(ctx, opts.messageID, "raw")
	if err != nil {
		log.Printf("gmail_forward: get raw message %s: %v", opts.messageID, err)
		return mcp.NewToolResultError(fmt.Sprintf("Failed to get original message %s: %v", opts.messageID, err)), nil
	}
	raw, err := originalRawBytes(orig, opts.messageID)
	if err != nil {
		log.Printf("gmail_forward: rejecting message %s: %v", opts.messageID, err)
		return mcp.NewToolResultError(err.Error() + " (nothing was sent)"), nil
	}

	outgoing, err := buildForwardBytes(opts, sender, raw)
	if err != nil {
		log.Printf("gmail_forward: rejecting message %s (as_attachment=%v): %v", opts.messageID, opts.asAttachment, err)
		return mcp.NewToolResultError(fmt.Sprintf("cannot forward message %s: %v (nothing was sent)", opts.messageID, err)), nil
	}

	// A forward starts a new thread, so ThreadId stays empty.
	sent, err := svc.SendMessage(ctx, &gmail.Message{Raw: base64.URLEncoding.EncodeToString(outgoing)})
	if err != nil {
		log.Printf("gmail_forward: send forward of message %s for account %s: %v", opts.messageID, accountLabel(resolvedAccountLabel(request, deps)), err)
		return mcp.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}
	if sent == nil {
		log.Printf("gmail_forward: send forward of message %s for account %s returned no message and no error", opts.messageID, accountLabel(resolvedAccountLabel(request, deps)))
		return mcp.NewToolResultError("Gmail accepted the send request but returned no message; check Sent mail before resending"), nil
	}

	result, errResult := finishSentResult(ctx, request, deps, svc, sent, sender, OperationForward, "")
	if errResult != nil {
		return errResult, nil
	}
	result["forwarded_message_id"] = opts.messageID
	result["as_attachment"] = opts.asAttachment

	if len(labelIDs) > 0 || opts.archiveOriginal {
		modify := &gmail.ModifyMessageRequest{AddLabelIds: labelIDs}
		if opts.archiveOriginal {
			modify.RemoveLabelIds = []string{"INBOX"}
		}
		if _, err := svc.ModifyMessage(ctx, opts.messageID, modify); err != nil {
			log.Printf("gmail_forward: forward sent (id=%s thread=%s) but updating original message %s failed (add_labels=%v archive_original=%v): %v",
				sent.Id, sent.ThreadId, opts.messageID, labelIDs, opts.archiveOriginal, err)
			result["original_updated"] = false
			result["original_update_error"] = err.Error()
			result["warning"] = forwardOriginalUpdateWarning
		} else {
			result["original_updated"] = true
			if len(labelIDs) > 0 {
				result["added_labels"] = labelIDs
			}
			result["archived_original"] = opts.archiveOriginal
		}
	}

	return common.MarshalToolResult(result)
}

func parseForwardOptions(args map[string]any) (forwardOptions, *mcp.CallToolResult) {
	var opts forwardOptions
	var errResult *mcp.CallToolResult

	if opts.messageID, errResult = requireForwardString(args, "message_id"); errResult != nil {
		return opts, errResult
	}
	if opts.to, errResult = requireForwardString(args, "to"); errResult != nil {
		return opts, errResult
	}
	if opts.cc, errResult = optionalForwardString(args, "cc"); errResult != nil {
		return opts, errResult
	}
	if opts.bcc, errResult = optionalForwardString(args, "bcc"); errResult != nil {
		return opts, errResult
	}
	if opts.note, errResult = optionalForwardString(args, "note"); errResult != nil {
		return opts, errResult
	}
	if opts.asAttachment, errResult = parseStrictBoolArg(args, "as_attachment", false); errResult != nil {
		return opts, errResult
	}
	if opts.archiveOriginal, errResult = parseStrictBoolArg(args, "archive_original", false); errResult != nil {
		return opts, errResult
	}
	if raw, present := args["add_labels"]; present && raw != nil {
		if list, isList := raw.([]any); isList && len(list) == 0 {
			return opts, nil
		}
		if opts.addLabels, errResult = parseStrictIDArray(args, "add_labels", forwardMaxAddLabels); errResult != nil {
			return opts, errResult
		}
	}
	return opts, nil
}

func requireForwardString(args map[string]any, key string) (string, *mcp.CallToolResult) {
	s, ok := args[key].(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "", mcp.NewToolResultError(key + " parameter is required and must be a non-empty string")
	}
	return strings.TrimSpace(s), nil
}

func optionalForwardString(args map[string]any, key string) (string, *mcp.CallToolResult) {
	raw, present := args[key]
	if !present || raw == nil {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", mcp.NewToolResultError(fmt.Sprintf("%s must be a string, got %T", key, raw))
	}
	return s, nil
}

// resolveForwardLabels maps each requested label to a label ID by exact ID,
// then by exact name. It fails closed before anything is sent.
func resolveForwardLabels(ctx context.Context, svc GmailService, requested []string) ([]string, *mcp.CallToolResult) {
	if len(requested) == 0 {
		return nil, nil
	}
	resp, err := svc.ListLabels(ctx)
	if err != nil {
		log.Printf("gmail_forward: list labels to validate add_labels=%v: %v", requested, err)
		return nil, mcp.NewToolResultError(fmt.Sprintf("cannot validate add_labels: listing labels failed: %v (nothing was sent)", err))
	}
	var labels []*gmail.Label
	if resp != nil {
		labels = resp.Labels
	}

	ids := make([]string, 0, len(requested))
	seen := map[string]struct{}{}
	for _, want := range requested {
		match, err := matchForwardLabel(labels, want)
		if err != nil {
			log.Printf("gmail_forward: rejecting add_labels entry %q: %v", want, err)
			return nil, mcp.NewToolResultError(err.Error() + " (nothing was sent)")
		}
		if _, dup := seen[match]; dup {
			continue
		}
		seen[match] = struct{}{}
		ids = append(ids, match)
	}
	return ids, nil
}

func matchForwardLabel(labels []*gmail.Label, want string) (string, error) {
	for _, l := range labels {
		if l != nil && l.Id == want {
			return l.Id, nil
		}
	}
	var named []string
	for _, l := range labels {
		if l != nil && l.Name == want {
			named = append(named, l.Id)
		}
	}
	switch len(named) {
	case 0:
		return "", fmt.Errorf("add_labels: unknown label %q (use an exact label ID or name from gmail_list_labels)", want)
	case 1:
		return named[0], nil
	default:
		return "", fmt.Errorf("add_labels: label name %q is ambiguous (matches IDs %s); pass the label ID", want, strings.Join(named, ", "))
	}
}

func originalRawBytes(msg *gmail.Message, messageID string) ([]byte, error) {
	if msg == nil || strings.TrimSpace(msg.Raw) == "" {
		return nil, fmt.Errorf("gmail returned no raw content for message %s", messageID)
	}
	encoded := strings.TrimSpace(msg.Raw)
	if len(encoded) > base64.URLEncoding.EncodedLen(gmailMaxOutgoingRawBytes) {
		return nil, fmt.Errorf("message %s is larger than the 25 MiB forward limit", messageID)
	}
	raw, err := decodeGmailAttachmentData(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode raw content of message %s: %w", messageID, err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("gmail returned no raw content for message %s", messageID)
	}
	if len(raw) > gmailMaxOutgoingRawBytes {
		return nil, fmt.Errorf("message %s is %d bytes, exceeding the 25 MiB forward limit", messageID, len(raw))
	}
	return raw, nil
}

// buildForwardBytes builds the complete outgoing RFC 822 message.
func buildForwardBytes(opts forwardOptions, sender OutboundSender, raw []byte) ([]byte, error) {
	orig, parseErr := parseMIMEEntity(raw)
	if parseErr != nil && !opts.asAttachment {
		return nil, fmt.Errorf("malformed message headers: %w; %s", parseErr, forwardAsAttachmentHint)
	}
	var origSubject string
	if parseErr != nil {
		log.Printf("gmail_forward: original headers unreadable, forwarding as attachment with a bare subject: %v", parseErr)
	} else {
		origSubject = orig.get("Subject")
	}

	outer := EmailMessage{
		To:      opts.to,
		Cc:      opts.cc,
		Bcc:     opts.bcc,
		From:    sender.FromHeader,
		ReplyTo: sender.ReplyTo,
		Subject: forwardSubject(origSubject),
	}
	if err := validateEmailHeaders(outer); err != nil {
		return nil, err
	}

	var body *mimeEntity
	var err error
	if opts.asAttachment {
		body, err = buildAttachmentForwardBody(opts.note, raw)
	} else {
		body, err = buildInlineForwardBody(opts.note, orig)
	}
	if err != nil {
		return nil, err
	}

	var b bytes.Buffer
	writeEmailHeaders(&b, outer)
	b.WriteString("MIME-Version: 1.0\r\n")
	body.writeTo(&b)
	if b.Len() > gmailMaxOutgoingRawBytes {
		return nil, fmt.Errorf("forward is %d bytes, exceeding the 25 MiB Gmail send limit", b.Len())
	}
	return b.Bytes(), nil
}

// forwardSubject decodes the original subject and adds "Fwd: " unless it
// already starts with Fwd: or Fw: (case-insensitive). Control characters from
// the original are replaced with spaces so they cannot become header breaks.
func forwardSubject(original string) string {
	subject := strings.TrimSpace(sanitizeDisplayText(decodeSubject(original)))
	lower := strings.ToLower(subject)
	if strings.HasPrefix(lower, "fwd:") || strings.HasPrefix(lower, "fw:") {
		return subject
	}
	if subject == "" {
		return "Fwd:"
	}
	return "Fwd: " + subject
}

func sanitizeDisplayText(s string) string {
	changed := false
	out := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			changed = true
			return ' '
		}
		return r
	}, s)
	if changed {
		log.Printf("gmail_forward: replaced control characters in original header text (%d bytes)", len(out))
	}
	return out
}

func buildAttachmentForwardBody(note string, raw []byte) (*mimeEntity, error) {
	text := note
	if strings.TrimSpace(text) == "" {
		text = forwardDefaultAttachmentNote
	}
	notePart, err := newUTF8TextPart("text/plain", text)
	if err != nil {
		return nil, err
	}
	attached := &mimeEntity{
		fields: []mimeField{
			newMIMEField("Content-Type", "message/rfc822"),
			newMIMEField("Content-Disposition", `attachment; filename="`+forwardAttachmentFilename+`"`),
			newMIMEField("Content-Transfer-Encoding", rfc822TransferEncoding(raw)),
		},
		body: raw,
	}
	return rebuildMultipart(&mimeEntity{}, "multipart/mixed", map[string]string{}, []*mimeEntity{notePart, attached})
}

// rfc822TransferEncoding picks the narrowest identity encoding RFC 2046
// allows for a message/rfc822 body, so the original bytes are never re-encoded.
func rfc822TransferEncoding(raw []byte) string {
	high := false
	lineLen := 0
	for i, c := range raw {
		switch {
		case c == '\n':
			if i == 0 || raw[i-1] != '\r' {
				return "binary"
			}
			lineLen = 0
			continue
		case c == '\r':
			if i+1 >= len(raw) || raw[i+1] != '\n' {
				return "binary"
			}
			continue
		case c == 0:
			return "binary"
		case c >= 0x80:
			high = true
		}
		lineLen++
		if lineLen > 998 {
			return "binary"
		}
	}
	if high {
		return "8bit"
	}
	return "7bit"
}

func buildInlineForwardBody(note string, orig *mimeEntity) (*mimeEntity, error) {
	top := &mimeEntity{fields: contentFields(orig.fields), body: orig.body}
	w := &forwardWalker{prefix: buildForwardPrefix(note, orig)}
	out, prefixed, err := w.visit(top, 0, true, false)
	if err != nil {
		return nil, fmt.Errorf("%w; %s", err, forwardAsAttachmentHint)
	}
	if prefixed {
		return out, nil
	}
	// No editable text body (for example a lone PDF or a signed message):
	// keep the original entity intact behind a plain-text forward header.
	log.Printf("gmail_forward: no editable text body found; wrapping original entity after a text/plain forward header")
	headerPart, err := newUTF8TextPart("text/plain", w.prefix.plain)
	if err != nil {
		return nil, err
	}
	return rebuildMultipart(&mimeEntity{}, "multipart/mixed", map[string]string{}, []*mimeEntity{headerPart, out})
}

type forwardPrefix struct {
	plain string
	html  string
}

func buildForwardPrefix(note string, orig *mimeEntity) forwardPrefix {
	type kv struct{ name, value string }
	rows := []kv{
		{"From", orig.get("From")},
		{"Date", orig.get("Date")},
		{"Subject", orig.get("Subject")},
		{"To", orig.get("To")},
	}
	if cc := orig.get("Cc"); cc != "" {
		rows = append(rows, kv{"Cc", cc})
	}

	note = strings.ReplaceAll(note, "\r\n", "\n")
	var plain, htm strings.Builder
	if strings.TrimSpace(note) != "" {
		plain.WriteString(note)
		plain.WriteString("\n\n")
		htm.WriteString("<div>")
		htm.WriteString(strings.ReplaceAll(html.EscapeString(note), "\n", "<br>\n"))
		htm.WriteString("</div><br>\n")
	}
	plain.WriteString(forwardHeaderLine + "\n")
	htm.WriteString(`<div class="gmail_quote">` + html.EscapeString(forwardHeaderLine) + "<br>\n")
	for _, row := range rows {
		value := strings.TrimSpace(sanitizeDisplayText(decodeSubject(row.value)))
		plain.WriteString(row.name + ": " + value + "\n")
		htm.WriteString(row.name + ": " + html.EscapeString(value) + "<br>\n")
	}
	plain.WriteString("\n")
	htm.WriteString("</div><br>\n")
	return forwardPrefix{plain: plain.String(), html: htm.String()}
}

// === Minimal byte-preserving MIME tree ===

// mimeField is one header field with its original (folded) lines, without
// line endings.
type mimeField struct {
	name  string
	lines []string
}

func newMIMEField(name, value string) mimeField {
	return mimeField{name: name, lines: []string{name + ": " + value}}
}

func (f mimeField) value() string {
	first := f.lines[0]
	v := first[strings.IndexByte(first, ':')+1:]
	var b strings.Builder
	b.WriteString(v)
	for _, l := range f.lines[1:] {
		b.WriteString(l)
	}
	return strings.TrimSpace(b.String())
}

// mimeEntity is a header block plus an undecoded body. Entities that the
// forward does not change are re-emitted with their body bytes untouched.
type mimeEntity struct {
	fields []mimeField
	body   []byte
}

func (e *mimeEntity) get(name string) string {
	for _, f := range e.fields {
		if strings.EqualFold(f.name, name) {
			return f.value()
		}
	}
	return ""
}

func (e *mimeEntity) writeTo(b *bytes.Buffer) {
	for _, f := range e.fields {
		for _, l := range f.lines {
			b.WriteString(l)
			b.WriteString("\r\n")
		}
	}
	b.WriteString("\r\n")
	b.Write(e.body)
}

func (e *mimeEntity) bytes() []byte {
	var b bytes.Buffer
	e.writeTo(&b)
	return b.Bytes()
}

// parseMIMEEntity splits raw into header fields and body at the first empty
// line. Input without an empty line is all headers.
func parseMIMEEntity(raw []byte) (*mimeEntity, error) {
	var fields []mimeField
	pos := 0
	for pos < len(raw) {
		end := bytes.IndexByte(raw[pos:], '\n')
		next := len(raw)
		line := raw[pos:]
		if end >= 0 {
			line = raw[pos : pos+end]
			next = pos + end + 1
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 {
			return &mimeEntity{fields: fields, body: raw[next:]}, nil
		}
		if line[0] == ' ' || line[0] == '\t' {
			if len(fields) == 0 {
				return nil, errors.New("header continuation line before any header field")
			}
			last := &fields[len(fields)-1]
			last.lines = append(last.lines, string(line))
		} else {
			colon := bytes.IndexByte(line, ':')
			if colon <= 0 {
				return nil, fmt.Errorf("malformed header line %q", truncateForLog(line))
			}
			name := strings.TrimRight(string(line[:colon]), " \t")
			if !validHeaderName(name) {
				return nil, fmt.Errorf("malformed header name %q", truncateForLog(line[:colon]))
			}
			fields = append(fields, mimeField{name: name, lines: []string{string(line)}})
		}
		pos = next
	}
	return &mimeEntity{fields: fields}, nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if r < 33 || r > 126 || r == ':' {
			return false
		}
	}
	return true
}

func truncateForLog(b []byte) string {
	const maxLen = 80
	if len(b) > maxLen {
		return string(b[:maxLen]) + "..."
	}
	return string(b)
}

func contentFields(fields []mimeField) []mimeField {
	var out []mimeField
	for _, f := range fields {
		if strings.HasPrefix(strings.ToLower(f.name), "content-") {
			out = append(out, f)
		}
	}
	return out
}

// replaceFields drops every field named in replacements and appends the
// replacements in order.
func replaceFields(fields []mimeField, replacements ...mimeField) []mimeField {
	out := make([]mimeField, 0, len(fields)+len(replacements))
	for _, f := range fields {
		replaced := false
		for _, r := range replacements {
			if strings.EqualFold(f.name, r.name) {
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, f)
		}
	}
	return append(out, replacements...)
}

// splitMultipartBody returns the raw bytes of each body part. The line break
// before a delimiter belongs to the delimiter. A missing closing delimiter or
// an empty multipart is malformed.
func splitMultipartBody(body []byte, boundary string) ([][]byte, error) {
	delim := []byte("--" + boundary)
	var parts [][]byte
	partStart := -1
	pos := 0
	for pos < len(body) {
		end := bytes.IndexByte(body[pos:], '\n')
		next := len(body)
		line := body[pos:]
		if end >= 0 {
			line = body[pos : pos+end]
			next = pos + end + 1
		}
		trimmed := bytes.TrimRight(line, " \t\r")
		if bytes.HasPrefix(trimmed, delim) {
			rest := trimmed[len(delim):]
			closing := bytes.Equal(rest, []byte("--"))
			if len(rest) == 0 || closing {
				if partStart >= 0 {
					contentEnd := pos
					if contentEnd > partStart && body[contentEnd-1] == '\n' {
						contentEnd--
						if contentEnd > partStart && body[contentEnd-1] == '\r' {
							contentEnd--
						}
					}
					parts = append(parts, body[partStart:contentEnd])
				}
				if closing {
					if len(parts) == 0 {
						return nil, errors.New("multipart body has no parts")
					}
					return parts, nil
				}
				partStart = next
			}
		}
		pos = next
	}
	if partStart < 0 {
		return nil, fmt.Errorf("multipart boundary %q not found", boundary)
	}
	return nil, fmt.Errorf("multipart body is missing its closing boundary %q", boundary)
}

func freshBoundary(contents ...[]byte) (string, error) {
	for attempt := 1; attempt <= 8; attempt++ {
		var buf [18]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", fmt.Errorf("generate MIME boundary: %w", err)
		}
		boundary := "=_fwd_" + hex.EncodeToString(buf[:])
		delim := []byte("--" + boundary)
		collides := false
		for _, c := range contents {
			if bytes.Contains(c, delim) {
				collides = true
				break
			}
		}
		if !collides {
			return boundary, nil
		}
		log.Printf("gmail_forward: MIME boundary attempt %d/8 collided with content; regenerating", attempt)
	}
	return "", errors.New("could not generate a MIME boundary that does not collide with the content")
}

// rebuildMultipart serializes children under a fresh boundary, keeping the
// container's other header fields and Content-Type parameters.
func rebuildMultipart(container *mimeEntity, mediaType string, params map[string]string, children []*mimeEntity) (*mimeEntity, error) {
	serialized := make([][]byte, len(children))
	for i, c := range children {
		serialized[i] = c.bytes()
	}
	boundary, err := freshBoundary(serialized...)
	if err != nil {
		return nil, err
	}
	newParams := maps.Clone(params)
	if newParams == nil {
		newParams = map[string]string{}
	}
	newParams["boundary"] = boundary
	contentType := mime.FormatMediaType(mediaType, newParams)
	if contentType == "" {
		return nil, fmt.Errorf("cannot re-serialize Content-Type %q", mediaType)
	}

	var body bytes.Buffer
	for _, s := range serialized {
		body.WriteString("--" + boundary + "\r\n")
		body.Write(s)
		body.WriteString("\r\n")
	}
	body.WriteString("--" + boundary + "--\r\n")
	return &mimeEntity{
		fields: replaceFields(container.fields, newMIMEField("Content-Type", contentType)),
		body:   body.Bytes(),
	}, nil
}

func newUTF8TextPart(mediaType, text string) (*mimeEntity, error) {
	encoded, err := encodeQuotedPrintable([]byte(text))
	if err != nil {
		return nil, err
	}
	return &mimeEntity{
		fields: []mimeField{
			newMIMEField("Content-Type", mime.FormatMediaType(mediaType, map[string]string{"charset": "utf-8"})),
			newMIMEField("Content-Transfer-Encoding", "quoted-printable"),
		},
		body: encoded,
	}, nil
}

func encodeQuotedPrintable(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	qw := quotedprintable.NewWriter(&buf)
	if _, err := qw.Write(b); err != nil {
		return nil, fmt.Errorf("quoted-printable encode: %w", err)
	}
	if err := qw.Close(); err != nil {
		return nil, fmt.Errorf("quoted-printable encode: %w", err)
	}
	return buf.Bytes(), nil
}

// forwardWalker rewrites the primary text/plain and text/html bodies of an
// inline forward and passes every other entity through unchanged.
type forwardWalker struct {
	parts  int
	prefix forwardPrefix
}

func (w *forwardWalker) visit(e *mimeEntity, depth int, wantBody, digestChild bool) (*mimeEntity, bool, error) {
	w.parts++
	if w.parts > forwardMaxMIMEParts {
		return nil, false, fmt.Errorf("message has more than %d MIME parts", forwardMaxMIMEParts)
	}
	if depth > forwardMaxMIMEDepth {
		return nil, false, fmt.Errorf("MIME nesting is deeper than %d levels", forwardMaxMIMEDepth)
	}
	mediaType, params, err := entityContentType(e, digestChild)
	if err != nil {
		return nil, false, err
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		return w.visitMultipart(e, depth, wantBody, mediaType, params)
	}
	if wantBody && (mediaType == "text/plain" || mediaType == "text/html") && !isAttachmentEntity(e, params) {
		out, err := w.prefixTextPart(e, mediaType, params)
		if err != nil {
			return nil, false, err
		}
		return out, true, nil
	}
	return e, false, nil
}

func (w *forwardWalker) visitMultipart(e *mimeEntity, depth int, wantBody bool, mediaType string, params map[string]string) (*mimeEntity, bool, error) {
	switch cte := strings.ToLower(e.get("Content-Transfer-Encoding")); cte {
	case "", "7bit", "8bit", "binary":
	default:
		return nil, false, fmt.Errorf("%s uses unsupported Content-Transfer-Encoding %q", mediaType, cte)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, false, fmt.Errorf("%s has no boundary parameter", mediaType)
	}
	rawParts, err := splitMultipartBody(e.body, boundary)
	if err != nil {
		return nil, false, fmt.Errorf("malformed %s: %w", mediaType, err)
	}
	children := make([]*mimeEntity, len(rawParts))
	for i, rp := range rawParts {
		if children[i], err = parseMIMEEntity(rp); err != nil {
			return nil, false, fmt.Errorf("malformed %s part %d: %w", mediaType, i+1, err)
		}
	}

	// Signed and encrypted containers are opaque: rewriting them would break
	// or misrepresent the signature.
	opaque := mediaType == "multipart/signed" || mediaType == "multipart/encrypted"
	rootIdx := relatedRootIndex(children, params["start"])

	out := make([]*mimeEntity, len(children))
	modified, prefixed := false, false
	for i, c := range children {
		childWant := false
		if wantBody && !opaque {
			switch mediaType {
			case "multipart/alternative":
				childWant = true
			case "multipart/related":
				childWant = i == rootIdx
			default:
				childWant = !prefixed
			}
		}
		oc, p, err := w.visit(c, depth+1, childWant, mediaType == "multipart/digest")
		if err != nil {
			return nil, false, err
		}
		out[i] = oc
		modified = modified || oc != c
		prefixed = prefixed || p
	}
	if !modified {
		return e, false, nil
	}
	rebuilt, err := rebuildMultipart(e, mediaType, params, out)
	if err != nil {
		return nil, false, err
	}
	return rebuilt, prefixed, nil
}

func relatedRootIndex(children []*mimeEntity, start string) int {
	start = strings.Trim(strings.TrimSpace(start), "<>")
	if start == "" {
		return 0
	}
	for i, c := range children {
		if strings.Trim(c.get("Content-ID"), "<> ") == start {
			return i
		}
	}
	return 0
}

func entityContentType(e *mimeEntity, digestChild bool) (string, map[string]string, error) {
	ct := e.get("Content-Type")
	if ct == "" {
		if digestChild {
			return "message/rfc822", map[string]string{}, nil
		}
		return "text/plain", map[string]string{"charset": "us-ascii"}, nil
	}
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return "", nil, fmt.Errorf("unparseable Content-Type %q: %w", ct, err)
	}
	return mediaType, params, nil
}

// isAttachmentEntity reports whether a text entity is a named or attached file
// rather than a message body. An unparseable disposition counts as an
// attachment so it is passed through unchanged.
func isAttachmentEntity(e *mimeEntity, params map[string]string) bool {
	if cd := e.get("Content-Disposition"); cd != "" {
		disposition, dparams, err := mime.ParseMediaType(cd)
		if err != nil || disposition == "attachment" || dparams["filename"] != "" {
			return true
		}
	}
	return params["name"] != ""
}

func (w *forwardWalker) prefixTextPart(e *mimeEntity, mediaType string, params map[string]string) (*mimeEntity, error) {
	decoded, err := decodeTransferEncoding(e.get("Content-Transfer-Encoding"), e.body)
	if err != nil {
		return nil, fmt.Errorf("%s body: %w", mediaType, err)
	}
	text, err := decodeForwardCharset(params["charset"], decoded)
	if err != nil {
		return nil, fmt.Errorf("%s body: %w", mediaType, err)
	}
	if mediaType == "text/html" {
		text = insertHTMLPrefix(text, w.prefix.html)
	} else {
		text = w.prefix.plain + text
	}
	encoded, err := encodeQuotedPrintable([]byte(text))
	if err != nil {
		return nil, err
	}
	newParams := maps.Clone(params)
	newParams["charset"] = "utf-8"
	contentType := mime.FormatMediaType(mediaType, newParams)
	if contentType == "" {
		return nil, fmt.Errorf("cannot re-serialize Content-Type %q", mediaType)
	}
	return &mimeEntity{
		fields: replaceFields(e.fields,
			newMIMEField("Content-Type", contentType),
			newMIMEField("Content-Transfer-Encoding", "quoted-printable"),
		),
		body: encoded,
	}, nil
}

func decodeTransferEncoding(cte string, body []byte) ([]byte, error) {
	switch enc := strings.ToLower(strings.TrimSpace(cte)); enc {
	case "", "7bit", "8bit", "binary":
		return body, nil
	case "quoted-printable":
		decoded, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		if err != nil {
			return nil, fmt.Errorf("invalid quoted-printable data: %w", err)
		}
		return decoded, nil
	case "base64":
		compact := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, string(body))
		decoded, err := base64.StdEncoding.DecodeString(compact)
		if err != nil {
			if raw, rawErr := base64.RawStdEncoding.DecodeString(strings.TrimRight(compact, "=")); rawErr == nil {
				return raw, nil
			}
			return nil, fmt.Errorf("invalid base64 data: %w", err)
		}
		return decoded, nil
	default:
		return nil, fmt.Errorf("unsupported Content-Transfer-Encoding %q", enc)
	}
}

// decodeForwardCharset converts a text body to UTF-8. Only charsets that can
// be converted without loss are accepted; anything else fails closed.
func decodeForwardCharset(charset string, b []byte) (string, error) {
	switch cs := strings.ToLower(strings.Trim(strings.TrimSpace(charset), `"`)); cs {
	case "", "utf-8", "utf8", "us-ascii", "ascii", "ansi_x3.4-1968":
		return string(b), nil
	case "iso-8859-1", "iso8859-1", "iso_8859-1", "latin1", "latin-1", "l1",
		"windows-1252", "cp1252", "x-cp1252":
		// As in WHATWG decoding, ISO-8859-1 labels are read as windows-1252.
		return decodeWindows1252(b), nil
	default:
		return "", fmt.Errorf("unsupported charset %q", cs)
	}
}

// windows1252High maps bytes 0x80-0x9F; undefined bytes map to the matching C1 control.
var windows1252High = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

func decodeWindows1252(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		if c >= 0x80 && c <= 0x9F {
			sb.WriteRune(windows1252High[c-0x80])
		} else {
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

// insertHTMLPrefix places prefix just inside <body>, or at the start when the
// HTML has no body tag. It scans doc's bytes directly (ASCII case-insensitive)
// so every slice offset is computed on doc itself; case-folding the whole
// document would change byte lengths for some runes and invalid UTF-8.
func insertHTMLPrefix(doc, prefix string) string {
	insertAt := htmlBodyContentStart(doc)
	if insertAt < 0 {
		return prefix + doc
	}
	return doc[:insertAt] + prefix + doc[insertAt:]
}

// htmlBodyContentStart returns the byte offset just past the opening <body>
// tag in doc, or -1 when there is no complete <body> tag. A '>' inside a
// quoted attribute value does not end the tag. HTML comments are skipped, so
// a commented-out tag such as <!-- <body> --> is ignored. A malformed <body
// candidate whose quote never closes does not abort the scan; a later
// complete <body> tag is still used.
func htmlBodyContentStart(doc string) int {
	const tag = "body"
	for i := 0; i < len(doc); i++ {
		if doc[i] != '<' {
			continue
		}
		if strings.HasPrefix(doc[i:], "<!--") {
			end := strings.Index(doc[i+4:], "-->")
			if end < 0 {
				return -1
			}
			// Land on the last byte of "-->"; the loop increment steps past it.
			i += 4 + end + len("-->") - 1
			continue
		}
		nameEnd := i + 1 + len(tag)
		if nameEnd >= len(doc) || !strings.EqualFold(doc[i+1:nameEnd], tag) {
			continue
		}
		switch doc[nameEnd] {
		case '>', ' ', '\t', '\r', '\n', '\f', '/':
		default:
			continue
		}
		if end := htmlOpenTagEnd(doc, nameEnd); end >= 0 {
			return end
		}
	}
	return -1
}

// htmlOpenTagEnd returns the byte offset just past the '>' that closes a tag
// whose name ends at nameEnd. A '>' inside a quoted attribute value does not
// end the tag. It returns -1 when the tag never closes, including when an
// attribute quote is left open.
func htmlOpenTagEnd(doc string, nameEnd int) int {
	var quote byte
	for j := nameEnd; j < len(doc); j++ {
		c := doc[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return j + 1
		}
	}
	return -1
}
