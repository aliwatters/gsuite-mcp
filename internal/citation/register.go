package citation

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// experimentalPrefix is prepended to all citation tool descriptions to clearly mark
// the feature as experimental. It warns users that the API may change without notice.
const experimentalPrefix = "[EXPERIMENTAL] "

// RegisterTools registers all citation tools with the MCP server.
// Tool descriptions are kept concise to minimize token usage per tool listing.
func RegisterTools(s *mcp.Server) {
	s.AddTool(common.NewTool("citation_create_index",
		common.WithDescription(experimentalPrefix+"Create a citation index Sheet in a Drive folder for document tracing."),
		common.WithString("name", common.Required(), common.Description("Index name")),
		common.WithString("folder_id", common.Description("Drive folder ID for source docs")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationCreateIndex))

	s.AddTool(common.NewTool("citation_add_documents",
		common.WithDescription(experimentalPrefix+"Extract and chunk documents into a citation index."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithString("file_ids", common.Required(), common.Description("Comma-separated Drive file IDs")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationAddDocuments))

	s.AddTool(common.NewTool("citation_save_concepts",
		common.WithDescription(experimentalPrefix+"Save extracted concepts for chunks (from LLM analysis)."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithString("mappings", common.Required(), common.Description("JSON: [{concept, chunk_ids}]")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationSaveConcepts))

	s.AddTool(common.NewTool("citation_save_summary",
		common.WithDescription(experimentalPrefix+"Save a hierarchical summary (level 0=chunk, 1=doc, 2=corpus)."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithNumber("level", common.Required(), common.Description("0=chunk, 1=doc, 2=corpus")),
		common.WithString("parent_id", common.Required(), common.Description("Chunk/file/index ID being summarized")),
		common.WithString("summary", common.Required(), common.Description("Summary text")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationSaveSummary))

	s.AddTool(common.NewTool("citation_list_indexes",
		common.WithDescription(experimentalPrefix+"List configured citation indexes."),
		common.WithAccountParam(),
	), common.Guard(HandleCitationListIndexes))

	s.AddTool(common.NewTool("citation_get_overview",
		common.WithDescription(experimentalPrefix+"Get index summary: doc count, concepts, corpus summary."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationGetOverview))

	s.AddTool(common.NewTool("citation_lookup",
		common.WithDescription(experimentalPrefix+"Search chunks by keyword (FTS5). Returns snippets, not full text."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithString("query", common.Required(), common.Description("Search query")),
		common.WithNumber("limit", common.Description("Max results (default 10)")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationLookup))

	s.AddTool(common.NewTool("citation_get_chunks",
		common.WithDescription(experimentalPrefix+"Get full chunk text + location by IDs."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithString("chunk_ids", common.Required(), common.Description("Comma-separated chunk IDs")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationGetChunks))

	s.AddTool(common.NewTool("citation_verify_claim",
		common.WithDescription(experimentalPrefix+"Find chunks supporting a claim. Returns candidates with citations."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithString("claim", common.Required(), common.Description("Claim text to verify")),
		common.WithNumber("limit", common.Description("Max candidates (default 5)")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationVerifyClaim))

	s.AddTool(common.NewTool("citation_format_citation",
		common.WithDescription(experimentalPrefix+"Format a chunk as a human-readable citation string."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithString("chunk_id", common.Required(), common.Description("Chunk ID")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationFormatCitation))

	s.AddTool(common.NewTool("citation_refresh",
		common.WithDescription(experimentalPrefix+"Refresh index: detect updated/removed/renamed files and re-index."),
		common.WithString("index_id", common.Required(), common.Description("Index name")),
		common.WithAccountParam(),
	), common.Guard(HandleCitationRefresh))
}
