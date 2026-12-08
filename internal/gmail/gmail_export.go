package gmail

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// HandleGmailExport is the MCP handler for gmail_export.
var HandleGmailExport = common.WrapHandler[GmailService](TestableGmailExport)

const (
	// exportListPageSize is the messages.list page size (the Gmail maximum).
	exportListPageSize = 500
	// exportMaxMessages bounds one export; larger selections must be narrowed.
	exportMaxMessages = 50000
	// exportMaxMessageIDs and exportMaxThreadIDs bound the explicit selectors.
	exportMaxMessageIDs = 10000
	exportMaxThreadIDs  = 1000
	// exportFetchConcurrency bounds concurrent Gmail reads.
	exportFetchConcurrency = 4
	// exportMaxAttempts is the total number of tries per Gmail call.
	exportMaxAttempts = 4
	// exportMaxReportedErrors bounds the per-item errors returned in the summary.
	exportMaxReportedErrors = 50
)

// exportRetryBaseDelay is the first retry backoff; it doubles per attempt.
// Tests shorten it.
var exportRetryBaseDelay = 250 * time.Millisecond

// archiveSafeIDPattern accepts Gmail message/thread IDs that are safe to use
// verbatim as a file name: no separators, dots or other special characters.
var archiveSafeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func isArchiveSafeID(id string) bool {
	return archiveSafeIDPattern.MatchString(id)
}

// exportOptions are the validated gmail_export arguments.
type exportOptions struct {
	outputDir        string
	query            string
	threadIDs        []string
	messageIDs       []string
	expandThreads    bool
	includeSpamTrash bool
}

// exportItemError is one per-item (or per-phase) failure in the export summary.
// Error is always a sanitized reason, never a raw API body, query or mail content.
type exportItemError struct {
	ID    string `json:"id,omitempty"`
	Op    string `json:"op"`
	Error string `json:"error"`
}

// TestableGmailExport exports selected Gmail messages as raw RFC 822 .eml
// files into a new private directory, with a SHA-256 MANIFEST.json published
// last and only when the export is complete.
func TestableGmailExport(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	opts, errResult := parseExportOptions(common.Args(request))
	if errResult != nil {
		return errResult, nil
	}
	if err := precheckExportOutputDir(opts.outputDir); err != nil {
		return common.NewToolResultError(err.Error()), nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	disc, err := discoverExportMessages(ctx, svc, opts)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}

	root, err := createExportRoot(opts.outputDir)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	defer func() {
		if cerr := root.Close(); cerr != nil {
			log.Printf("gmail_export: closing output_dir %s: %v", opts.outputDir, cerr)
		}
	}()

	summary := runExport(ctx, svc, opts, disc, newExportWriter(root))
	result, err := common.MarshalToolResult(summary.toMap())
	if err != nil {
		return result, err
	}
	if !summary.complete() {
		result.IsError = true
	}
	return result, nil
}

// parseStrictBoolArg returns def when key is absent or null, and rejects any
// non-boolean value instead of silently falling back to the default.
func parseStrictBoolArg(args map[string]any, key string, def bool) (bool, *mcp.CallToolResult) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, common.NewToolResultError(fmt.Sprintf("%s must be a boolean, got %T", key, v))
	}
	return b, nil
}

func parseExportOptions(args map[string]any) (exportOptions, *mcp.CallToolResult) {
	var opts exportOptions

	rawDir, ok := args["output_dir"].(string)
	if !ok || strings.TrimSpace(rawDir) == "" {
		return opts, common.NewToolResultError("output_dir parameter is required and must be a non-empty string")
	}
	dir, err := resolveExportOutputDir(rawDir)
	if err != nil {
		return opts, common.NewToolResultError(err.Error())
	}
	opts.outputDir = dir

	if v, present := args["query"]; present && v != nil {
		q, ok := v.(string)
		if !ok {
			return opts, common.NewToolResultError(fmt.Sprintf("query must be a string, got %T", v))
		}
		q = strings.TrimSpace(q)
		if q == "" {
			return opts, common.NewToolResultError("query must not be blank when provided")
		}
		opts.query = q
	}

	var errResult *mcp.CallToolResult
	if v, present := args["message_ids"]; present && v != nil {
		if opts.messageIDs, errResult = parseExportIDs(args, "message_ids", exportMaxMessageIDs); errResult != nil {
			return opts, errResult
		}
	}
	if v, present := args["thread_ids"]; present && v != nil {
		if opts.threadIDs, errResult = parseExportIDs(args, "thread_ids", exportMaxThreadIDs); errResult != nil {
			return opts, errResult
		}
	}
	if opts.query == "" && len(opts.messageIDs) == 0 && len(opts.threadIDs) == 0 {
		return opts, common.NewToolResultError("at least one of query, message_ids or thread_ids is required")
	}

	if opts.expandThreads, errResult = parseStrictBoolArg(args, "expand_threads", true); errResult != nil {
		return opts, errResult
	}
	if opts.includeSpamTrash, errResult = parseStrictBoolArg(args, "include_spam_trash", false); errResult != nil {
		return opts, errResult
	}
	return opts, nil
}

// parseExportIDs validates an ID array strictly and requires every ID to be
// archive-safe, since message IDs become file names.
func parseExportIDs(args map[string]any, key string, maxItems int) ([]string, *mcp.CallToolResult) {
	ids, errResult := parseStrictIDArray(args, key, maxItems)
	if errResult != nil {
		return nil, errResult
	}
	for _, id := range ids {
		if !isArchiveSafeID(id) {
			shown := id
			if len(shown) > 64 {
				shown = shown[:64] + "..."
			}
			return nil, common.NewToolResultError(fmt.Sprintf("%s contains an invalid Gmail ID %q (IDs must be 1-128 characters of A-Z, a-z, 0-9, '-' or '_')", key, shown))
		}
	}
	return ids, nil
}

// === Discovery ===

type exportCandidate struct {
	threadID string
}

// exportDiscovery is the deduplicated set of message IDs to export.
type exportDiscovery struct {
	candidates       map[string]*exportCandidate
	skippedSpamTrash int
	errors           []exportItemError
}

func (d *exportDiscovery) add(id, threadID string) {
	if c, ok := d.candidates[id]; ok {
		if c.threadID == "" {
			c.threadID = threadID
		}
		return
	}
	d.candidates[id] = &exportCandidate{threadID: threadID}
}

func (d *exportDiscovery) fail(id, op string, err error) {
	reason := sanitizeExportError(err)
	log.Printf("gmail_export: %s failed id=%s: %s", op, id, reason)
	d.errors = append(d.errors, exportItemError{ID: id, Op: op, Error: reason})
}

func (d *exportDiscovery) sortedIDs() []string {
	ids := make([]string, 0, len(d.candidates))
	for id := range d.candidates {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func exportTooLargeError(n int) error {
	return fmt.Errorf("selection has more than %d messages (found at least %d); narrow the query or selectors and export in parts", exportMaxMessages, n)
}

// discoverExportMessages resolves the selectors to a deduplicated message set.
// Incomplete coverage (failed pages, repeated page tokens, failed threads) is
// recorded in the returned discovery errors; only an oversized selection is a
// hard error.
func discoverExportMessages(ctx context.Context, svc GmailService, opts exportOptions) (*exportDiscovery, error) {
	disc := &exportDiscovery{candidates: make(map[string]*exportCandidate)}

	// Explicit message IDs are always exported, even when in SPAM or TRASH.
	for _, id := range opts.messageIDs {
		disc.add(id, "")
	}

	if opts.query != "" {
		if err := discoverQueryPages(ctx, svc, opts, disc); err != nil {
			return nil, err
		}
	}

	threadIDs := append([]string(nil), opts.threadIDs...)
	if opts.expandThreads {
		threadIDs = append(threadIDs, explicitMessageThreadIDs(ctx, svc, opts.messageIDs, disc)...)
		for _, id := range disc.sortedIDs() {
			if tid := disc.candidates[id].threadID; tid != "" {
				threadIDs = append(threadIDs, tid)
			}
		}
	}
	threadIDs = dedupeStrings(threadIDs)

	if err := expandExportThreads(ctx, svc, threadIDs, opts.includeSpamTrash, disc); err != nil {
		return nil, err
	}
	return disc, nil
}

// discoverQueryPages exhausts messages.list pages for the query.
func discoverQueryPages(ctx context.Context, svc GmailService, opts exportOptions, disc *exportDiscovery) error {
	seenTokens := make(map[string]struct{})
	token := ""
	for {
		resp, err := exportWithRetry(ctx, "list", "", func() (*gmail.ListMessagesResponse, error) {
			return svc.ListMessagesForExport(ctx, opts.query, opts.includeSpamTrash, exportListPageSize, token)
		})
		if err != nil {
			disc.fail("", "list", err)
			return nil
		}
		for _, m := range resp.Messages {
			if m == nil || m.Id == "" {
				disc.fail("", "list", exportLocalError("Gmail returned a list entry without a message id"))
				continue
			}
			disc.add(m.Id, m.ThreadId)
		}
		if len(disc.candidates) > exportMaxMessages {
			return exportTooLargeError(len(disc.candidates))
		}
		next := resp.NextPageToken
		if next == "" {
			return nil
		}
		if _, repeated := seenTokens[next]; repeated || next == token {
			disc.fail("", "list", exportLocalError("Gmail returned a repeated page token; pagination stopped before the end of the results"))
			return nil
		}
		seenTokens[next] = struct{}{}
		token = next
	}
}

// explicitMessageThreadIDs looks up the thread of each explicit message ID so
// expand_threads can include its conversation.
func explicitMessageThreadIDs(ctx context.Context, svc GmailService, messageIDs []string, disc *exportDiscovery) []string {
	type lookup struct {
		threadID string
		err      error
	}
	results := make([]lookup, len(messageIDs))
	forEachBounded(ctx, len(messageIDs), exportFetchConcurrency, func(i int) {
		id := messageIDs[i]
		msg, err := exportWithRetry(ctx, "metadata", id, func() (*gmail.Message, error) {
			return svc.GetMessage(ctx, id, "minimal")
		})
		if err != nil {
			results[i].err = err
			return
		}
		results[i].threadID = msg.ThreadId
	})

	var threadIDs []string
	for i, r := range results {
		id := messageIDs[i]
		switch {
		case r.err != nil:
			disc.fail(id, "metadata", r.err)
		case ctx.Err() != nil && r.threadID == "":
			disc.fail(id, "metadata", ctx.Err())
		case r.threadID != "":
			disc.add(id, r.threadID)
			threadIDs = append(threadIDs, r.threadID)
		}
	}
	return threadIDs
}

// expandExportThreads adds every member of each thread. Members labelled SPAM
// or TRASH are skipped unless includeSpamTrash is set; message IDs already
// selected (for example explicit message_ids) are never removed.
func expandExportThreads(ctx context.Context, svc GmailService, threadIDs []string, includeSpamTrash bool, disc *exportDiscovery) error {
	type fetched struct {
		thread *gmail.Thread
		err    error
	}
	results := make([]fetched, len(threadIDs))
	forEachBounded(ctx, len(threadIDs), exportFetchConcurrency, func(i int) {
		tid := threadIDs[i]
		results[i].thread, results[i].err = exportWithRetry(ctx, "thread", tid, func() (*gmail.Thread, error) {
			return svc.GetThread(ctx, tid, "minimal")
		})
	})

	for i, r := range results {
		tid := threadIDs[i]
		if r.err == nil && r.thread == nil {
			r.err = ctx.Err()
			if r.err == nil {
				r.err = exportLocalError("Gmail returned no thread")
			}
		}
		if r.err != nil {
			disc.fail(tid, "thread", r.err)
			continue
		}
		for _, m := range r.thread.Messages {
			if m == nil || m.Id == "" {
				disc.fail(tid, "thread", exportLocalError("Gmail returned a thread member without a message id"))
				continue
			}
			if _, selected := disc.candidates[m.Id]; selected {
				disc.add(m.Id, tid)
				continue
			}
			if !includeSpamTrash && (labelListHas(m.LabelIds, "SPAM") || labelListHas(m.LabelIds, "TRASH")) {
				disc.skippedSpamTrash++
				log.Printf("gmail_export: skipping thread member id=%s thread=%s: labelled SPAM or TRASH and include_spam_trash=false", m.Id, tid)
				continue
			}
			disc.add(m.Id, tid)
		}
		if len(disc.candidates) > exportMaxMessages {
			return exportTooLargeError(len(disc.candidates))
		}
	}
	return nil
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// forEachBounded calls fn(i) for i in [0,n) with at most limit concurrent
// calls. It stops starting new calls once ctx is done; callers detect the
// skipped indexes from their zero-valued results.
func forEachBounded(ctx context.Context, n, limit int, fn func(i int)) {
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := range n {
		if ctx.Err() != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}()
	}
	wg.Wait()
}

// === Retry & error sanitizing ===

// exportWithRetry runs call, retrying transient failures with bounded,
// context-aware exponential backoff. Every retry and final failure is logged
// with the operation, item ID, attempt count and a sanitized reason.
func exportWithRetry[T any](ctx context.Context, op, id string, call func() (T, error)) (T, error) {
	var zero T
	delay := exportRetryBaseDelay
	for attempt := 1; ; attempt++ {
		v, err := call()
		if err == nil {
			return v, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return zero, ctxErr
		}
		if attempt >= exportMaxAttempts || !isRetryableExportError(err) {
			log.Printf("gmail_export: %s id=%s failed after %d attempt(s): %s", op, id, attempt, sanitizeExportError(err))
			return zero, err
		}
		log.Printf("gmail_export: retry %d/%d op=%s id=%s after %s: %s", attempt, exportMaxAttempts-1, op, id, delay, sanitizeExportError(err))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()
		case <-timer.C:
		}
		delay *= 2
	}
}

// isRetryableExportError reports whether a Gmail call failure is transient.
func isRetryableExportError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var gerr *googleapi.Error
	if errors.As(err, &gerr) {
		switch gerr.Code {
		case 429, 500, 502, 503, 504:
			return true
		case 403:
			for _, item := range gerr.Errors {
				if item.Reason == "rateLimitExceeded" || item.Reason == "userRateLimitExceeded" {
					return true
				}
			}
		}
		return false
	}
	// Transport-level failures (resets, timeouts) are worth retrying.
	return true
}

// sanitizeExportError reduces an error to a reason that is safe to log and
// return: HTTP status and Gmail reason codes only, never request URLs (which
// carry the query), response bodies or message content.
func sanitizeExportError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded"
	}
	var gerr *googleapi.Error
	if errors.As(err, &gerr) {
		reason := fmt.Sprintf("Gmail API HTTP %d", gerr.Code)
		if len(gerr.Errors) > 0 && gerr.Errors[0].Reason != "" {
			reason += " " + gerr.Errors[0].Reason
		}
		return reason
	}
	var exportErr exportLocalError
	if errors.As(err, &exportErr) {
		return string(exportErr)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "network timeout"
	}
	return fmt.Sprintf("request failed (%T)", err)
}

// exportLocalError is an error raised by gmail_export itself whose text is
// known to be safe to surface verbatim.
type exportLocalError string

func (e exportLocalError) Error() string { return string(e) }
