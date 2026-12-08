package gmail

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const (
	// maxSpamBatchMessageIDs matches the Gmail messages.batchModify limit.
	maxSpamBatchMessageIDs = 1000
	// maxSpamThreadIDs bounds the number of sequential threads.modify calls per request.
	maxSpamThreadIDs = 100
)

// parseStrictIDArray validates an array-of-strings argument. It rejects a wrong
// type, an empty array, non-string elements and blank IDs instead of dropping
// them silently, trims whitespace, and removes duplicates (order preserved).
func parseStrictIDArray(args map[string]any, key string, maxItems int) ([]string, *mcp.CallToolResult) {
	raw, ok := args[key].([]any)
	if !ok {
		return nil, common.NewToolResultError(fmt.Sprintf("%s must be an array of strings", key))
	}
	if len(raw) == 0 {
		return nil, common.NewToolResultError(fmt.Sprintf("%s must not be empty", key))
	}

	seen := make(map[string]struct{}, len(raw))
	ids := make([]string, 0, len(raw))
	for i, item := range raw {
		s, ok := item.(string)
		if !ok {
			return nil, common.NewToolResultError(fmt.Sprintf("%s[%d] must be a string, got %T", key, i, item))
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, common.NewToolResultError(fmt.Sprintf("%s[%d] must not be blank", key, i))
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		ids = append(ids, s)
	}
	if len(ids) > maxItems {
		return nil, common.NewToolResultError(fmt.Sprintf("%s has %d unique IDs; at most %d are allowed per call", key, len(ids), maxItems))
	}
	return ids, nil
}

// validateNoSpamToTrash refuses a single label-modify call that removes SPAM
// and adds TRASH. Label IDs are compared trimmed and case-insensitively.
func validateNoSpamToTrash(addLabels, removeLabels []string) *mcp.CallToolResult {
	if labelListHas(removeLabels, "SPAM") && labelListHas(addLabels, "TRASH") {
		return common.NewToolResultError("refusing to remove SPAM and add TRASH in one call: " +
			"call gmail_not_spam first, then trash the item in a separate call (gmail_trash, gmail_batch_trash or gmail_thread_trash)")
	}
	return nil
}

func labelListHas(labels []string, want string) bool {
	for _, l := range labels {
		if strings.EqualFold(strings.TrimSpace(l), want) {
			return true
		}
	}
	return false
}

// spamSelectors are the mutually exclusive selector arguments of gmail_spam / gmail_not_spam.
var spamSelectors = []string{"message_id", "message_ids", "thread_ids"}

// modifySpamLabels implements gmail_spam / gmail_not_spam. Exactly one of
// message_id, message_ids or thread_ids must be supplied.
func modifySpamLabels(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps, addLabels, removeLabels []string) (*mcp.CallToolResult, error) {
	args := common.Args(request)

	var present []string
	for _, k := range spamSelectors {
		if v, ok := args[k]; ok && v != nil {
			present = append(present, k)
		}
	}
	switch len(present) {
	case 0:
		return common.NewToolResultError("one of message_id, message_ids or thread_ids is required"), nil
	case 1:
	default:
		return common.NewToolResultError(fmt.Sprintf("message_id, message_ids and thread_ids are mutually exclusive; got %s", strings.Join(present, ", "))), nil
	}

	var (
		messageIDs []string
		threadIDs  []string
		errResult  *mcp.CallToolResult
	)
	switch present[0] {
	case "message_ids":
		messageIDs, errResult = parseStrictIDArray(args, "message_ids", maxSpamBatchMessageIDs)
	case "thread_ids":
		threadIDs, errResult = parseStrictIDArray(args, "thread_ids", maxSpamThreadIDs)
	}
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	switch present[0] {
	case "message_ids":
		err := svc.BatchModifyMessages(ctx, &gmail.BatchModifyMessagesRequest{
			Ids:            messageIDs,
			AddLabelIds:    addLabels,
			RemoveLabelIds: removeLabels,
		})
		if err != nil {
			return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
		}
		return common.MarshalToolResult(map[string]any{
			"success":        true,
			"modified_count": len(messageIDs),
			"message_ids":    messageIDs,
		})
	case "thread_ids":
		return modifyThreadsLabels(ctx, svc, threadIDs, addLabels, removeLabels)
	default:
		return modifyMessageLabels(ctx, svc, request, addLabels, removeLabels)
	}
}

// modifyThreadsLabels applies the label change to each thread, continuing past
// failures, and reports a per-thread outcome. Any failure makes the result an error.
func modifyThreadsLabels(ctx context.Context, svc GmailService, threadIDs, addLabels, removeLabels []string) (*mcp.CallToolResult, error) {
	type threadOutcome struct {
		ThreadID string `json:"thread_id"`
		Success  bool   `json:"success"`
		Error    string `json:"error,omitempty"`
	}

	outcomes := make([]threadOutcome, 0, len(threadIDs))
	var modified, failed []string
	for _, id := range threadIDs {
		_, err := svc.ModifyThread(ctx, id, &gmail.ModifyThreadRequest{
			AddLabelIds:    addLabels,
			RemoveLabelIds: removeLabels,
		})
		if err != nil {
			outcomes = append(outcomes, threadOutcome{ThreadID: id, Error: err.Error()})
			failed = append(failed, id)
			continue
		}
		outcomes = append(outcomes, threadOutcome{ThreadID: id, Success: true})
		modified = append(modified, id)
	}

	result, err := common.MarshalToolResult(map[string]any{
		"success":          len(failed) == 0,
		"modified_count":   len(modified),
		"failed_count":     len(failed),
		"modified_threads": modified,
		"failed_threads":   failed,
		"threads":          outcomes,
	})
	if err != nil {
		return result, err
	}
	if len(failed) > 0 {
		result.IsError = true
	}
	return result, nil
}
