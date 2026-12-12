package gmail

import (
	"cmp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// HeaderModeTriage returns a compact triage headers map (from, to, subject,
// date, reply-to, list-id) alongside a parsed auth summary (spf, dkim, dmarc,
// dkim_domain) for gmail_get_messages (#299).
const HeaderModeTriage HeaderMode = "triage"

var triageHeaderNames = []string{
	"from",
	"to",
	"subject",
	"date",
	"reply-to",
	"list-id",
}

// TriageAuth summarizes SPF, DKIM, and DMARC verdicts parsed from
// Authentication-Results and Received-SPF headers.
type TriageAuth struct {
	SPF        string `json:"spf"`
	DKIM       string `json:"dkim"`
	DMARC      string `json:"dmarc"`
	DKIMDomain string `json:"dkim_domain,omitempty"`
}

// parseMessagesHeaderMode parses the "headers" argument for gmail_get_messages.
// Missing or empty defaults to HeaderModeSummary; "summary", "raw", and
// "triage" are accepted and any other value returns a tool error.
func parseMessagesHeaderMode(args map[string]any) (HeaderMode, *mcp.CallToolResult) {
	value, errResult := common.ParseEnumArg(args, "headers", string(HeaderModeSummary),
		string(HeaderModeSummary), string(HeaderModeRaw), string(HeaderModeTriage))
	if errResult != nil {
		return "", errResult
	}
	return HeaderMode(value), nil
}

// applyTriageHeaders projects formatted["headers"] down to the 6 compact
// triage keys and attaches a parsed auth object when msg has a payload.
func applyTriageHeaders(formatted map[string]any, msg *gmail.Message) {
	if msg == nil || msg.Payload == nil {
		return
	}

	compact := make(map[string]string, len(triageHeaderNames))
	if rawHeaders, ok := formatted["headers"].(map[string]string); ok {
		for _, key := range triageHeaderNames {
			if val := rawHeaders[key]; strings.TrimSpace(val) != "" {
				compact[key] = val
			}
		}
	}
	formatted["headers"] = compact
	formatted["auth"] = parseTriageAuth(msg.Payload.Headers)
}

type parsedAuthResults struct {
	hasSPF     bool
	spf        string
	hasDKIM    bool
	dkim       string
	dkimDomain string
	hasDMARC   bool
	dmarc      string
}

// parseTriageAuth extracts SPF, DKIM, and DMARC verdicts and the signing DKIM
// domain from message headers.
//
// Authentication-Results headers are inspected in order (receiving MTA first).
// Within a header, multiple dkim= clauses prefer a passing signature and its
// domain, else "fail" if any signature failed, else "none". If no
// Authentication-Results header provides an spf= clause, Received-SPF is used
// as a fallback.
func parseTriageAuth(headers []*gmail.MessagePartHeader) TriageAuth {
	auth := TriageAuth{
		SPF:   "none",
		DKIM:  "none",
		DMARC: "none",
	}

	var hasSPF, hasDKIM, hasDMARC bool
	for _, h := range headers {
		if h == nil || !strings.EqualFold(h.Name, "Authentication-Results") {
			continue
		}
		parsed := parseAuthResultsHeader(h.Value)
		if !hasSPF && parsed.hasSPF {
			auth.SPF = parsed.spf
			hasSPF = true
		}
		if !hasDKIM && parsed.hasDKIM {
			auth.DKIM = parsed.dkim
			auth.DKIMDomain = parsed.dkimDomain
			hasDKIM = true
		}
		if !hasDMARC && parsed.hasDMARC {
			auth.DMARC = parsed.dmarc
			hasDMARC = true
		}
		if hasSPF && hasDKIM && hasDMARC {
			break
		}
	}

	if !hasSPF {
		for _, h := range headers {
			if h == nil || !strings.EqualFold(h.Name, "Received-SPF") {
				continue
			}
			if token := parseReceivedSPF(h.Value); token != "" {
				auth.SPF = normalizeAuthResult(token)
				break
			}
		}
	}

	return auth
}

func parseAuthResultsHeader(value string) parsedAuthResults {
	var out parsedAuthResults
	var spfPass, spfFail bool
	var dmarcPass, dmarcFail bool
	var dkimPass, dkimFail bool
	var dkimPassDomain, dkimFailDomain string

	for _, clause := range splitAuthResultsClauses(unfoldAuthHeader(value)) {
		tokens := tokenizeAuthClause(stripAuthComments(clause))
		firstKV := -1
		for i, tok := range tokens {
			if strings.Contains(tok, "=") {
				firstKV = i
				break
			}
		}
		if firstKV < 0 {
			continue
		}

		method, rawResult, _ := strings.Cut(tokens[firstKV], "=")
		method = strings.ToLower(strings.TrimSpace(method))
		verdict := normalizeAuthResult(unquoteAuthValue(rawResult))

		switch method {
		case "spf":
			out.hasSPF = true
			switch verdict {
			case "pass":
				spfPass = true
			case "fail":
				spfFail = true
			}
		case "dmarc":
			out.hasDMARC = true
			switch verdict {
			case "pass":
				dmarcPass = true
			case "fail":
				dmarcFail = true
			}
		case "dkim":
			out.hasDKIM = true
			domain := extractDKIMDomain(tokens[firstKV+1:])
			switch verdict {
			case "pass":
				dkimPass = true
				if dkimPassDomain == "" && domain != "" {
					dkimPassDomain = domain
				}
			case "fail":
				dkimFail = true
				if dkimFailDomain == "" && domain != "" {
					dkimFailDomain = domain
				}
			}
		}
	}

	out.spf = pickVerdict(spfPass, spfFail)
	out.dmarc = pickVerdict(dmarcPass, dmarcFail)
	out.dkim = pickVerdict(dkimPass, dkimFail)
	if dkimPass {
		out.dkimDomain = dkimPassDomain
	} else if dkimFail {
		out.dkimDomain = dkimFailDomain
	}
	return out
}

func pickVerdict(hasPass, hasFail bool) string {
	if hasPass {
		return "pass"
	}
	if hasFail {
		return "fail"
	}
	return "none"
}

func extractDKIMDomain(props []string) string {
	var headerD, headerI string
	for _, prop := range props {
		k, v, ok := strings.Cut(prop, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = unquoteAuthValue(v)
		switch k {
		case "header.d":
			if headerD == "" {
				headerD = normalizeDomain(v)
			}
		case "header.i":
			if headerI == "" {
				headerI = extractDomainFromIdentity(v)
			}
		}
	}
	return cmp.Or(headerD, headerI)
}

func extractDomainFromIdentity(identity string) string {
	identity = strings.TrimSpace(identity)
	if _, domain, ok := strings.Cut(identity, "@"); ok {
		return normalizeDomain(domain)
	}
	return normalizeDomain(identity)
}

func normalizeDomain(domain string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
}

func normalizeAuthResult(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pass":
		return "pass"
	case "fail", "softfail", "permerror":
		return "fail"
	default:
		return "none"
	}
}

func parseReceivedSPF(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	end := strings.IndexAny(value, " \t\r\n(;")
	if end == 0 {
		return ""
	}
	if end > 0 {
		value = value[:end]
	}
	return strings.ToLower(value)
}

func unfoldAuthHeader(value string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(value)
}

// splitAuthResultsClauses splits on ';' outside RFC 5322 comments and quotes.
func splitAuthResultsClauses(value string) []string {
	var clauses []string
	start := 0
	commentDepth := 0
	inQuotes := false
	escaped := false

	for i := 0; i < len(value); i++ {
		c := value[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && (inQuotes || commentDepth > 0) {
			escaped = true
			continue
		}
		if commentDepth > 0 {
			switch c {
			case '(':
				commentDepth++
			case ')':
				commentDepth--
			}
			continue
		}
		if inQuotes {
			if c == '"' {
				inQuotes = false
			}
			continue
		}
		switch c {
		case '"':
			inQuotes = true
		case '(':
			commentDepth++
		case ';':
			clauses = append(clauses, value[start:i])
			start = i + 1
		}
	}
	if start <= len(value) {
		clauses = append(clauses, value[start:])
	}
	return clauses
}

// stripAuthComments replaces RFC 5322 (...) comments outside quotes with spaces.
func stripAuthComments(clause string) string {
	var b strings.Builder
	b.Grow(len(clause))
	commentDepth := 0
	inQuotes := false
	escaped := false

	for i := 0; i < len(clause); i++ {
		c := clause[i]
		if escaped {
			if commentDepth == 0 {
				b.WriteByte(c)
			}
			escaped = false
			continue
		}
		if c == '\\' && (inQuotes || commentDepth > 0) {
			if commentDepth == 0 {
				b.WriteByte(c)
			}
			escaped = true
			continue
		}
		if commentDepth > 0 {
			switch c {
			case '(':
				commentDepth++
			case ')':
				commentDepth--
				if commentDepth == 0 {
					b.WriteByte(' ')
				}
			}
			continue
		}
		if inQuotes {
			if c == '"' {
				inQuotes = false
			}
			b.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			inQuotes = true
			b.WriteByte(c)
		case '(':
			commentDepth++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// tokenizeAuthClause splits a comment-stripped clause on ASCII whitespace while
// preserving quoted substrings as part of their containing token.
func tokenizeAuthClause(clause string) []string {
	var tokens []string
	inQuotes := false
	escaped := false
	tokenStart := -1

	for i := 0; i < len(clause); i++ {
		c := clause[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inQuotes {
			escaped = true
			continue
		}
		if c == '"' {
			if tokenStart < 0 {
				tokenStart = i
			}
			inQuotes = !inQuotes
			continue
		}
		if !inQuotes && (c == ' ' || c == '\t') {
			if tokenStart >= 0 {
				tokens = append(tokens, clause[tokenStart:i])
				tokenStart = -1
			}
			continue
		}
		if tokenStart < 0 {
			tokenStart = i
		}
	}
	if tokenStart >= 0 {
		tokens = append(tokens, clause[tokenStart:])
	}
	return tokens
}

func unquoteAuthValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return v[1 : len(v)-1]
	}
	return v
}
