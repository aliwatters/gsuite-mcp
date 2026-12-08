package citation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableCitationCreateIndex creates a new citation index.
func TestableCitationCreateIndex(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	name := common.ParseStringArg(common.Args(request), "name", "")
	if name == "" {
		return common.NewToolResultError("name is required"), nil
	}
	folderID := common.ParseStringArg(common.Args(request), "folder_id", "")

	info, err := srv.CreateIndex(ctx, name, folderID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(info)
}

// TestableCitationAddDocuments adds documents to an index.
func TestableCitationAddDocuments(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}

	fileIDsRaw := common.ParseStringArg(common.Args(request), "file_ids", "")
	if fileIDsRaw == "" {
		return common.NewToolResultError("file_ids is required (comma-separated or JSON array)"), nil
	}

	fileIDs := parseStringList(fileIDsRaw)
	if len(fileIDs) == 0 {
		return common.NewToolResultError("file_ids must contain at least one file ID"), nil
	}

	count, err := srv.AddDocuments(ctx, indexID, fileIDs)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(map[string]any{
		"chunks_created":  count,
		"files_processed": len(fileIDs),
	})
}

// TestableCitationSaveConcepts saves LLM-extracted concepts.
func TestableCitationSaveConcepts(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}

	mappingsJSON := common.ParseStringArg(common.Args(request), "mappings", "")
	if mappingsJSON == "" {
		return common.NewToolResultError("mappings is required (JSON array of {concept, chunk_ids})"), nil
	}

	var mappings []ConceptMapping
	if err := json.Unmarshal([]byte(mappingsJSON), &mappings); err != nil {
		return common.NewToolResultError(fmt.Sprintf("invalid mappings JSON: %v", err)), nil
	}

	if err := srv.SaveConcepts(ctx, indexID, mappings); err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(map[string]any{"saved": len(mappings)})
}

// TestableCitationSaveSummary saves an LLM-generated summary.
func TestableCitationSaveSummary(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}

	args := common.Args(request)
	level := 0
	if v, ok := args["level"].(float64); ok {
		level = int(v)
	}
	parentID := common.ParseStringArg(args, "parent_id", "")
	summary := common.ParseStringArg(args, "summary", "")
	if summary == "" {
		return common.NewToolResultError("summary is required"), nil
	}

	if err := srv.SaveSummary(ctx, indexID, LevelSummary{Level: level, ParentID: parentID, Summary: summary}); err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(map[string]any{"saved": true})
}

// TestableCitationListIndexes lists known indexes.
func TestableCitationListIndexes(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexes, err := srv.ListIndexes(ctx)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(indexes)
}

// TestableCitationGetOverview returns index overview.
func TestableCitationGetOverview(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}

	overview, err := srv.GetOverview(ctx, indexID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(overview)
}

// TestableCitationLookup searches chunks by keyword/concept.
func TestableCitationLookup(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}
	query := common.ParseStringArg(common.Args(request), "query", "")
	if query == "" {
		return common.NewToolResultError("query is required"), nil
	}

	limit := 10
	if v, ok := common.Args(request)["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}

	// Token efficiency: return compact results
	chunks, err := srv.Lookup(ctx, indexID, query, limit)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	// Return compact representation — omit full content, include snippet
	results := make([]map[string]any, len(chunks))
	for i, c := range chunks {
		snippet := c.Content
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		results[i] = map[string]any{
			"id":       c.ID,
			"file":     c.FileName,
			"snippet":  snippet,
			"location": c.Location,
		}
	}

	return common.MarshalToolResult(map[string]any{
		"count":   len(results),
		"results": results,
	})
}

// TestableCitationGetChunks retrieves full chunk data.
func TestableCitationGetChunks(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}

	chunkIDsRaw := common.ParseStringArg(common.Args(request), "chunk_ids", "")
	if chunkIDsRaw == "" {
		return common.NewToolResultError("chunk_ids is required"), nil
	}

	chunkIDs := parseStringList(chunkIDsRaw)
	chunks, err := srv.GetChunks(ctx, indexID, chunkIDs)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(chunks)
}

// TestableCitationVerifyClaim finds chunks supporting a claim.
func TestableCitationVerifyClaim(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}
	claim := common.ParseStringArg(common.Args(request), "claim", "")
	if claim == "" {
		return common.NewToolResultError("claim is required"), nil
	}

	limit := 5
	if v, ok := common.Args(request)["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}

	chunks, err := srv.VerifyClaim(ctx, indexID, claim, limit)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	// Token-efficient: compact results with citation formatting
	results := make([]map[string]any, len(chunks))
	for i, c := range chunks {
		results[i] = map[string]any{
			"id":       c.ID,
			"citation": srv.FormatCitation(ctx, c),
			"snippet":  truncate(c.Content, 300),
		}
	}

	return common.MarshalToolResult(map[string]any{
		"claim":      claim,
		"candidates": len(results),
		"results":    results,
	})
}

// TestableCitationFormatCitation formats a chunk as a citation string.
func TestableCitationFormatCitation(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}
	chunkID := common.ParseStringArg(common.Args(request), "chunk_id", "")
	if chunkID == "" {
		return common.NewToolResultError("chunk_id is required"), nil
	}

	chunks, err := srv.GetChunks(ctx, indexID, []string{chunkID})
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}
	if len(chunks) == 0 {
		return common.NewToolResultError("chunk not found"), nil
	}

	citation := srv.FormatCitation(ctx, chunks[0])
	return common.NewToolResultText(citation), nil
}

// parseStringList parses a comma-separated string or JSON array into a string slice.
func parseStringList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "[") {
		var list []string
		if err := json.Unmarshal([]byte(raw), &list); err == nil {
			return list
		}
	}
	parts := strings.Split(raw, ",")
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// TestableCitationRefresh checks for updated/removed files and re-indexes.
func TestableCitationRefresh(ctx context.Context, request *mcp.CallToolRequest, deps *CitationHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCitationServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	indexID := common.ParseStringArg(common.Args(request), "index_id", "")
	if indexID == "" {
		return common.NewToolResultError("index_id is required"), nil
	}

	result, err := srv.RefreshIndex(ctx, indexID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("error: %v", err)), nil
	}

	return common.MarshalToolResult(result)
}

// truncate shortens a string to maxLen, appending "..." if truncated.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
