package gmail

import (
	"context"
	"fmt"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableGmailListFilters lists all filters.
func TestableGmailListFilters(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	resp, err := svc.ListFilters(ctx)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	filters := make([]map[string]any, 0, len(resp.Filter))
	for _, f := range resp.Filter {
		filter := map[string]any{
			"id": f.Id,
		}
		if f.Criteria != nil {
			criteria := map[string]any{}
			if f.Criteria.From != "" {
				criteria["from"] = f.Criteria.From
			}
			if f.Criteria.To != "" {
				criteria["to"] = f.Criteria.To
			}
			if f.Criteria.Subject != "" {
				criteria["subject"] = f.Criteria.Subject
			}
			if f.Criteria.Query != "" {
				criteria["query"] = f.Criteria.Query
			}
			if f.Criteria.NegatedQuery != "" {
				criteria["negated_query"] = f.Criteria.NegatedQuery
			}
			if f.Criteria.HasAttachment {
				criteria["has_attachment"] = true
			}
			filter["criteria"] = criteria
		}
		if f.Action != nil {
			action := map[string]any{}
			if len(f.Action.AddLabelIds) > 0 {
				action["add_labels"] = f.Action.AddLabelIds
			}
			if len(f.Action.RemoveLabelIds) > 0 {
				action["remove_labels"] = f.Action.RemoveLabelIds
			}
			if f.Action.Forward != "" {
				action["forward"] = f.Action.Forward
			}
			filter["action"] = action
		}
		filters = append(filters, filter)
	}

	result := map[string]any{
		"filters": filters,
		"count":   len(filters),
	}

	return common.MarshalToolResult(result)
}

// TestableGmailCreateFilter creates a new filter.
func TestableGmailCreateFilter(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	args := common.Args(request)
	addLabels, removeLabels, errResult := parseAddRemoveLabels(args, "add_label_ids", "remove_label_ids")
	if errResult != nil {
		log.Printf("gmail_create_filter: rejecting label arguments: %s", toolResultText(errResult))
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	resolvedAdd, resolvedRemove, errResult := resolveAddRemoveLabels(ctx, svc, "gmail_create_filter", "add_label_ids", addLabels, "remove_label_ids", removeLabels)
	if errResult != nil {
		return errResult, nil
	}

	filter := &gmail.Filter{
		Criteria: &gmail.FilterCriteria{},
		Action:   &gmail.FilterAction{},
	}

	// Criteria
	if val := common.ParseStringArg(args, "from", ""); val != "" {
		filter.Criteria.From = val
	}
	if val := common.ParseStringArg(args, "to", ""); val != "" {
		filter.Criteria.To = val
	}
	if val := common.ParseStringArg(args, "subject", ""); val != "" {
		filter.Criteria.Subject = val
	}
	if val := common.ParseStringArg(args, "query", ""); val != "" {
		filter.Criteria.Query = val
	}
	if val := common.ParseBoolArg(args, "has_attachment", false); val {
		filter.Criteria.HasAttachment = true
	}

	// Action
	filter.Action.AddLabelIds = resolvedAdd
	filter.Action.RemoveLabelIds = resolvedRemove
	if val := common.ParseStringArg(args, "forward", ""); val != "" {
		filter.Action.Forward = val
	}

	created, err := svc.CreateFilter(ctx, filter)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id": created.Id,
	}

	return common.MarshalToolResult(result)
}

// TestableGmailDeleteFilter deletes a filter.
func TestableGmailDeleteFilter(ctx context.Context, request *mcp.CallToolRequest, deps *GmailHandlerDeps) (*mcp.CallToolResult, error) {
	filterID, errResult := common.RequireStringArg(common.Args(request), "filter_id")
	if errResult != nil {
		return errResult, nil
	}

	svc, errResult, ok := ResolveGmailServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	err := svc.DeleteFilter(ctx, filterID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Gmail API error: %v", err)), nil
	}

	result := map[string]any{
		"id":      filterID,
		"deleted": true,
	}

	return common.MarshalToolResult(result)
}
