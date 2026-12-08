package gmail

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sync/errgroup"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// gmailThreadFetchConcurrency bounds parallel users.threads.get calls.
// gmail_get_messages walks IDs in request order and reports per-ID failures
// without dropping successes. This batch does the same for threads, with at
// most this many Gets in flight. Four matches the Gmail read bound already
// used by gmail_export.
const gmailThreadFetchConcurrency = 4

// threadBatchError is one failed thread in a gmail_get_threads response.
// ThreadID is the ID the caller asked for.
type threadBatchError struct {
	ThreadID string `json:"thread_id"`
	Error    string `json:"error"`
}

// TestableGmailGetThread retrieves a thread using the provided service.
func TestableGmailGetThread(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	threadID, errResult := common.RequireStringArg(common.Args(request), "thread_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	format := common.ParseStringArg(common.Args(request), "format", "full")

	headerMode, errResult := parseHeaderMode(common.Args(request))
	if errResult != nil {
		return errResult, nil
	}
	bodyFormat, errResult := parseBodyFormat(common.Args(request))
	if errResult != nil {
		return errResult, nil
	}

	thread, err := svc.GetThread(ctx, threadID, format)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	opts := FormatMessageOptions{BodyFormat: bodyFormat, HeaderMode: headerMode}
	return common.MarshalToolResult(formatThreadPayload(thread, opts))
}

// TestableGmailGetThreads retrieves up to common.GmailMaxBatchMessages threads.
// Each successful item has the same shape as gmail_get_thread. Threads are
// fetched concurrently and returned in first-seen request order. A per-thread
// failure identifies its thread_id and does not discard threads that succeeded.
func TestableGmailGetThreads(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	args := common.Args(request)
	threadIDs, errResult := parseThreadIDs(args)
	if errResult != nil {
		return errResult, nil
	}

	format, errResult := parseThreadFormat(args)
	if errResult != nil {
		return errResult, nil
	}
	headerMode, errResult := parseHeaderMode(args)
	if errResult != nil {
		return errResult, nil
	}
	bodyFormat, errResult := parseBodyFormat(args)
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	fetched := fetchThreadsBounded(ctx, svc, threadIDs, format)
	opts := FormatMessageOptions{BodyFormat: bodyFormat, HeaderMode: headerMode}

	threads := make([]map[string]any, 0, len(threadIDs))
	var failures []threadBatchError
	for i, threadID := range threadIDs {
		item := fetched[i]
		switch {
		case item.err != nil:
			failures = append(failures, threadBatchError{ThreadID: threadID, Error: item.err.Error()})
			continue
		case item.thread == nil:
			failures = append(failures, threadBatchError{ThreadID: threadID, Error: "Gmail returned no thread"})
			continue
		}
		threads = append(threads, formatThreadPayload(item.thread, opts))
	}

	result := map[string]any{
		"threads": threads,
		"count":   len(threads),
	}
	if len(failures) > 0 {
		result["errors"] = failures
	}
	return common.MarshalToolResult(result)
}

// parseThreadIDs validates thread_ids. The raw array is capped at
// common.GmailMaxBatchMessages, matching gmail_get_messages. Unlike that
// tool, non-string and blank elements are rejected instead of skipped, and
// duplicates are removed while keeping the first occurrence.
func parseThreadIDs(args map[string]any) ([]string, *mcp.CallToolResult) {
	raw, ok := args["thread_ids"].([]any)
	if !ok || len(raw) == 0 {
		return nil, common.NewToolResultError("thread_ids parameter is required (array of thread IDs)")
	}
	if len(raw) > common.GmailMaxBatchMessages {
		return nil, common.NewToolResultError(fmt.Sprintf("maximum %d threads per request", common.GmailMaxBatchMessages))
	}

	seen := make(map[string]struct{}, len(raw))
	ids := make([]string, 0, len(raw))
	for i, item := range raw {
		id, ok := item.(string)
		if !ok {
			return nil, common.NewToolResultError(fmt.Sprintf("thread_ids[%d] must be a string, got %T", i, item))
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, common.NewToolResultError(fmt.Sprintf("thread_ids[%d] must not be blank", i))
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

// parseThreadFormat validates the thread format enum. Missing or empty
// defaults to full, matching gmail_get_thread. full, metadata, and minimal
// are the formats users.threads.get accepts.
func parseThreadFormat(args map[string]any) (string, *mcp.CallToolResult) {
	raw, present := args["format"]
	if !present || raw == nil {
		return "full", nil
	}
	format, ok := raw.(string)
	if !ok {
		return "", common.NewToolResultError(fmt.Sprintf("format: expected a string (%q, %q, or %q), got %T", "full", "metadata", "minimal", raw))
	}
	switch format {
	case "", "full":
		return "full", nil
	case "metadata", "minimal":
		return format, nil
	default:
		return "", common.NewToolResultError(fmt.Sprintf("format: unsupported value %q (expected %q, %q, or %q)", format, "full", "metadata", "minimal"))
	}
}

// formatThreadPayload is the gmail_get_thread response object. Message order
// is the order Gmail returned in thread.Messages.
func formatThreadPayload(thread *gmail.Thread, opts FormatMessageOptions) map[string]any {
	messages := make([]map[string]any, 0, len(thread.Messages))
	for _, msg := range thread.Messages {
		messages = append(messages, FormatMessageWithOptions(msg, opts))
	}
	return map[string]any{
		"thread_id": thread.Id,
		"messages":  messages,
		"count":     len(messages),
	}
}

type threadFetch struct {
	thread *gmail.Thread
	err    error
}

// fetchThreadsBounded fetches ids[i] into results[i]. A failure in one slot
// does not cancel the others. Wait's error is only a group failure; per-thread
// errors stay on the slot so a later success is not dropped.
func fetchThreadsBounded(ctx context.Context, svc GmailService, ids []string, format string) []threadFetch {
	results := make([]threadFetch, len(ids))
	var group errgroup.Group
	group.SetLimit(gmailThreadFetchConcurrency)
	for i := range ids {
		group.Go(func() error {
			if err := ctx.Err(); err != nil {
				results[i].err = err
				return nil
			}
			results[i].thread, results[i].err = svc.GetThread(ctx, ids[i], format)
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		for i := range results {
			if results[i].err == nil && results[i].thread == nil {
				results[i].err = err
			}
		}
	}
	return results
}

// TestableGmailThreadArchive archives all messages in a thread (removes INBOX label).
func TestableGmailThreadArchive(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	threadID, errResult := common.RequireStringArg(common.Args(request), "thread_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	modifyRequest := &gmail.ModifyThreadRequest{
		RemoveLabelIds: []string{"INBOX"},
	}

	thread, err := svc.ModifyThread(ctx, threadID, modifyRequest)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	return threadResult(thread)
}

// TestableGmailThreadTrash moves an entire thread to trash.
func TestableGmailThreadTrash(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	threadID, errResult := common.RequireStringArg(common.Args(request), "thread_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	thread, err := svc.TrashThread(ctx, threadID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	return threadResult(thread)
}

// TestableGmailThreadUntrash restores an entire thread from trash.
func TestableGmailThreadUntrash(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	threadID, errResult := common.RequireStringArg(common.Args(request), "thread_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	thread, err := svc.UntrashThread(ctx, threadID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	return threadResult(thread)
}
