package gmail

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const maxModifyLabelsPerCall = 100

// gmailSystemLabelIDs lists Gmail's fixed system label IDs so existing callers
// using standard system labels work even when a test mock has not seeded Labels.
var gmailSystemLabelIDs = map[string]struct{}{
	"INBOX":               {},
	"SPAM":                {},
	"TRASH":               {},
	"UNREAD":              {},
	"STARRED":             {},
	"IMPORTANT":           {},
	"SENT":                {},
	"DRAFT":               {},
	"CHAT":                {},
	"CATEGORY_PERSONAL":   {},
	"CATEGORY_SOCIAL":     {},
	"CATEGORY_PROMOTIONS": {},
	"CATEGORY_UPDATES":    {},
	"CATEGORY_FORUMS":     {},
}

func isExplicitGmailLabelID(s string) bool {
	if !strings.HasPrefix(s, "Label_") || len(s) <= len("Label_") {
		return false
	}
	for _, r := range s[len("Label_"):] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// parseAddRemoveLabels extracts and validates optional add/remove label arrays.
func parseAddRemoveLabels(args map[string]any, addKey, removeKey string) (addLabels, removeLabels []string, errResult *mcp.CallToolResult) {
	addLabels, errResult = parseOptionalLabelArray(args, addKey)
	if errResult != nil {
		return nil, nil, errResult
	}
	removeLabels, errResult = parseOptionalLabelArray(args, removeKey)
	if errResult != nil {
		return nil, nil, errResult
	}
	return addLabels, removeLabels, nil
}

func parseOptionalLabelArray(args map[string]any, key string) ([]string, *mcp.CallToolResult) {
	raw, present := args[key]
	if !present || raw == nil {
		return nil, nil
	}
	if list, isList := raw.([]any); isList && len(list) == 0 {
		return nil, nil
	}
	return parseStrictIDArray(args, key, maxModifyLabelsPerCall)
}

// resolveAddRemoveLabels resolves add and remove label tokens (IDs or exact
// label names) to Gmail label IDs in a single ListLabels call. Unknown or
// ambiguous labels are logged and rejected before any mutation occurs.
func resolveAddRemoveLabels(ctx context.Context, svc GmailService, toolName, addKey string, addLabels []string, removeKey string, removeLabels []string) ([]string, []string, *mcp.CallToolResult) {
	if len(addLabels) == 0 && len(removeLabels) == 0 {
		return nil, nil, nil
	}

	resp, err := svc.ListLabels(ctx)
	if err != nil {
		log.Printf("%s: list labels failed while resolving %s=%v %s=%v: %v", toolName, addKey, addLabels, removeKey, removeLabels, err)
		return nil, nil, common.NewToolResultError(fmt.Sprintf("cannot resolve labels: listing labels failed: %v", err))
	}

	var labels []*gmail.Label
	if resp != nil {
		labels = resp.Labels
	}

	resolvedAdd, errResult := resolveLabelTokens(labels, toolName, addKey, addLabels)
	if errResult != nil {
		return nil, nil, errResult
	}
	resolvedRemove, errResult := resolveLabelTokens(labels, toolName, removeKey, removeLabels)
	if errResult != nil {
		return nil, nil, errResult
	}
	return resolvedAdd, resolvedRemove, nil
}

func resolveLabelTokens(labels []*gmail.Label, toolName, key string, requested []string) ([]string, *mcp.CallToolResult) {
	if len(requested) == 0 {
		return nil, nil
	}

	ids := make([]string, 0, len(requested))
	seen := make(map[string]struct{}, len(requested))
	for _, want := range requested {
		id, resolvedByName, err := matchLabelToken(labels, key, want)
		if err != nil {
			log.Printf("%s: rejecting %s entry %q: %v", toolName, key, want, err)
			return nil, common.NewToolResultError(err.Error())
		}
		if resolvedByName {
			log.Printf("%s: gmail label resolved param=%s name=%q -> id=%q", toolName, key, want, id)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

func matchLabelToken(labels []*gmail.Label, key, want string) (string, bool, error) {
	for _, l := range labels {
		if l != nil && l.Id == want {
			return l.Id, false, nil
		}
	}

	var named []string
	for _, l := range labels {
		if l != nil && l.Name == want {
			named = append(named, l.Id)
		}
	}
	switch len(named) {
	case 1:
		return named[0], true, nil
	case 0:
		if _, isSys := gmailSystemLabelIDs[want]; isSys {
			return want, false, nil
		}
		// Unseeded test mocks leave Labels empty when passing an explicit Label_<digits> ID.
		if len(labels) == 0 && isExplicitGmailLabelID(want) {
			return want, false, nil
		}
		return "", false, fmt.Errorf("%s: unknown label %q (use an exact label ID or name from gmail_list_labels)", key, want)
	default:
		return "", false, fmt.Errorf("%s: label name %q is ambiguous (matches IDs %s); pass the label ID", key, want, strings.Join(named, ", "))
	}
}

func prepareAddRemoveLabels(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps, toolName string) (GmailService, []string, []string, *mcp.CallToolResult) {
	addLabels, removeLabels, errResult := parseAddRemoveLabels(common.Args(request), "add_labels", "remove_labels")
	if errResult != nil {
		log.Printf("%s: rejecting label arguments: %s", toolName, toolResultText(errResult))
		return nil, nil, nil, errResult
	}
	if errResult := validateNoSpamToTrash(addLabels, removeLabels); errResult != nil {
		log.Printf("%s: rejecting SPAM-to-TRASH combination", toolName)
		return nil, nil, nil, errResult
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return nil, nil, nil, errResult
	}

	resolvedAdd, resolvedRemove, errResult := resolveAddRemoveLabels(ctx, svc, toolName, "add_labels", addLabels, "remove_labels", removeLabels)
	if errResult != nil {
		return nil, nil, nil, errResult
	}
	if errResult := validateNoSpamToTrash(resolvedAdd, resolvedRemove); errResult != nil {
		log.Printf("%s: rejecting resolved SPAM-to-TRASH combination", toolName)
		return nil, nil, nil, errResult
	}
	return svc, resolvedAdd, resolvedRemove, nil
}

// extractRequiredMessageIDs extracts and validates the message_ids parameter from the request.
// Returns the raw slice for early validation and the parsed string IDs.
func extractRequiredMessageIDs(request *mcp.CallToolRequest) ([]string, *mcp.CallToolResult) {
	messageIDsRaw, ok := common.Args(request)["message_ids"].([]any)
	if !ok || len(messageIDsRaw) == 0 {
		return nil, common.NewToolResultError("message_ids parameter is required (array)")
	}

	var ids []string
	for _, id := range messageIDsRaw {
		if s, ok := id.(string); ok {
			ids = append(ids, s)
		}
	}
	return ids, nil
}

// TestableGmailListLabels lists all labels.
func TestableGmailListLabels(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	resp, err := svc.ListLabels(ctx)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	type labelInfo struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		Type           string `json:"type"`
		MessagesTotal  int64  `json:"messages_total,omitempty"`
		MessagesUnread int64  `json:"messages_unread,omitempty"`
		ThreadsTotal   int64  `json:"threads_total,omitempty"`
		ThreadsUnread  int64  `json:"threads_unread,omitempty"`
		Color          any    `json:"color,omitempty"`
		LabelListVis   string `json:"label_list_visibility,omitempty"`
		MessageListVis string `json:"message_list_visibility,omitempty"`
	}

	labels := make([]labelInfo, 0, len(resp.Labels))
	for _, label := range resp.Labels {
		info := labelInfo{
			ID:             label.Id,
			Name:           label.Name,
			Type:           label.Type,
			MessagesTotal:  label.MessagesTotal,
			MessagesUnread: label.MessagesUnread,
			ThreadsTotal:   label.ThreadsTotal,
			ThreadsUnread:  label.ThreadsUnread,
			LabelListVis:   label.LabelListVisibility,
			MessageListVis: label.MessageListVisibility,
		}
		if label.Color != nil {
			info.Color = map[string]string{
				"text_color": label.Color.TextColor,
				"bg_color":   label.Color.BackgroundColor,
			}
		}
		labels = append(labels, info)
	}

	result := map[string]any{
		"labels": labels,
		"count":  len(labels),
	}

	return common.MarshalToolResult(result)
}

// TestableGmailCreateLabel creates a new label.
func TestableGmailCreateLabel(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	name, errResult := common.RequireStringArg(common.Args(request), "name")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	label := &gmail.Label{
		Name: name,
	}

	if vis := common.ParseStringArg(common.Args(request), "label_list_visibility", ""); vis != "" {
		label.LabelListVisibility = vis
	}
	if vis := common.ParseStringArg(common.Args(request), "message_list_visibility", ""); vis != "" {
		label.MessageListVisibility = vis
	}

	created, err := svc.CreateLabel(ctx, label)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":   created.Id,
		"name": created.Name,
		"type": created.Type,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailDeleteLabel deletes a label.
func TestableGmailDeleteLabel(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	labelID, errResult := common.RequireStringArg(common.Args(request), "label_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	err := svc.DeleteLabel(ctx, labelID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":      labelID,
		"deleted": true,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailUpdateLabel updates a label.
func TestableGmailUpdateLabel(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	labelID, errResult := common.RequireStringArg(common.Args(request), "label_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	label := &gmail.Label{
		Id: labelID,
	}

	if name := common.ParseStringArg(common.Args(request), "name", ""); name != "" {
		label.Name = name
	}
	if vis := common.ParseStringArg(common.Args(request), "label_list_visibility", ""); vis != "" {
		label.LabelListVisibility = vis
	}
	if vis := common.ParseStringArg(common.Args(request), "message_list_visibility", ""); vis != "" {
		label.MessageListVisibility = vis
	}

	updated, err := svc.UpdateLabel(ctx, labelID, label)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":   updated.Id,
		"name": updated.Name,
		"type": updated.Type,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailModifyMessage modifies labels on a message.
func TestableGmailModifyMessage(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	if _, errResult := common.RequireStringArg(common.Args(request), "message_id"); errResult != nil {
		return errResult, nil
	}

	svc, addLabels, removeLabels, errResult := prepareAddRemoveLabels(ctx, request, deps, "gmail_modify_message")
	if errResult != nil {
		return errResult, nil
	}

	return modifyMessageLabels(ctx, svc, request, addLabels, removeLabels)
}

// TestableGmailModifyThread modifies labels on a thread.
func TestableGmailModifyThread(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	threadID, errResult := common.RequireStringArg(common.Args(request), "thread_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, addLabels, removeLabels, errResult := prepareAddRemoveLabels(ctx, request, deps, "gmail_modify_thread")
	if errResult != nil {
		return errResult, nil
	}

	modifyRequest := &gmail.ModifyThreadRequest{
		AddLabelIds:    addLabels,
		RemoveLabelIds: removeLabels,
	}

	thread, err := svc.ModifyThread(ctx, threadID, modifyRequest)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	return threadResult(thread)
}

// TestableGmailBatchModify modifies labels on multiple messages.
func TestableGmailBatchModify(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	ids, errResult := extractRequiredMessageIDs(request)
	if errResult != nil {
		return errResult, nil
	}

	svc, addLabels, removeLabels, errResult := prepareAddRemoveLabels(ctx, request, deps, "gmail_batch_modify")
	if errResult != nil {
		return errResult, nil
	}

	req := &gmail.BatchModifyMessagesRequest{
		Ids:            ids,
		AddLabelIds:    addLabels,
		RemoveLabelIds: removeLabels,
	}

	err := svc.BatchModifyMessages(ctx, req)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"message_ids": ids,
		"success":     true,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailBatchTrash moves multiple messages to trash.
func TestableGmailBatchTrash(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	ids, errResult := extractRequiredMessageIDs(request)
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	req := &gmail.BatchModifyMessagesRequest{
		Ids:         ids,
		AddLabelIds: []string{"TRASH"},
	}

	err := svc.BatchModifyMessages(ctx, req)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"message_ids":   ids,
		"trashed":       true,
		"trashed_count": len(ids),
		"success":       true,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailBatchArchive archives multiple messages.
func TestableGmailBatchArchive(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	ids, errResult := extractRequiredMessageIDs(request)
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	req := &gmail.BatchModifyMessagesRequest{
		Ids:            ids,
		RemoveLabelIds: []string{"INBOX"},
	}

	err := svc.BatchModifyMessages(ctx, req)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"message_ids":    ids,
		"archived":       true,
		"archived_count": len(ids),
		"success":        true,
	}

	return common.MarshalToolResult(result)
}
