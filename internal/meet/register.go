package meet

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Meet tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// meet_list_conference_records - List recent conferences
	s.AddTool(common.NewTool("meet_list_conference_records",
		common.WithDescription("List Google Meet conference records visible to the authenticated user. Returns meeting metadata including space, start/end times."),
		common.WithNumber("max_results", common.Description("Maximum number of results to return (default 25, max 100)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleListConferenceRecords))

	// meet_get_conference_record - Get a specific conference record
	s.AddTool(common.NewTool("meet_get_conference_record",
		common.WithDescription("Get details of a specific Google Meet conference record by name."),
		common.WithString("name", common.Required(), common.Description("Conference record resource name (e.g., 'conferenceRecords/abc-123' or just 'abc-123')")),
		common.WithAccountParam(),
	), common.Guard(HandleGetConferenceRecord))

	// meet_list_participants - List conference participants
	s.AddTool(common.NewTool("meet_list_participants",
		common.WithDescription("List participants of a Google Meet conference. Shows signed-in users, anonymous users, and phone users with join/leave times."),
		common.WithString("conference_record", common.Required(), common.Description("Conference record resource name (e.g., 'conferenceRecords/abc-123' or just 'abc-123')")),
		common.WithNumber("max_results", common.Description("Maximum number of results to return (default 25, max 100)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleListParticipants))

	// meet_list_transcripts - List transcripts for a conference
	s.AddTool(common.NewTool("meet_list_transcripts",
		common.WithDescription("List transcripts for a Google Meet conference. Shows transcript state and Google Docs destination when available."),
		common.WithString("conference_record", common.Required(), common.Description("Conference record resource name (e.g., 'conferenceRecords/abc-123' or just 'abc-123')")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleListTranscripts))

	// meet_get_transcript - Get transcript details
	s.AddTool(common.NewTool("meet_get_transcript",
		common.WithDescription("Get details of a specific Google Meet transcript including state and Google Docs destination."),
		common.WithString("name", common.Required(), common.Description("Transcript resource name (e.g., 'conferenceRecords/abc-123/transcripts/t1')")),
		common.WithAccountParam(),
	), common.Guard(HandleGetTranscript))

	// meet_list_transcript_entries - Get transcript text entries
	s.AddTool(common.NewTool("meet_list_transcript_entries",
		common.WithDescription("Get transcript text entries for a Google Meet transcript. Returns speaker, text, and timestamps — useful for meeting summarization."),
		common.WithString("transcript", common.Required(), common.Description("Transcript resource name (e.g., 'conferenceRecords/abc-123/transcripts/t1')")),
		common.WithNumber("max_results", common.Description("Maximum number of entries to return (default 25, max 250)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleListTranscriptEntries))
}
