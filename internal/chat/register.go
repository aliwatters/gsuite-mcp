package chat

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Chat tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// === Spaces ===

	// chat_list_spaces - List Chat spaces
	s.AddTool(common.NewTool("chat_list_spaces",
		common.WithDescription("List Google Chat spaces the authenticated user is a member of."),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleChatListSpaces))

	// chat_get_space - Get space details
	s.AddTool(common.NewTool("chat_get_space",
		common.WithDescription("Get details about a Google Chat space including display name, type, and threading state."),
		common.WithString("space_name", common.Required(), common.Description("Space resource name (e.g., 'spaces/AAAA1234')")),
		common.WithAccountParam(),
	), common.Guard(HandleChatGetSpace))

	// chat_create_space - Create a new space
	s.AddTool(common.NewTool("chat_create_space",
		common.WithDescription("Create a new Google Chat space."),
		common.WithString("display_name", common.Required(), common.Description("Display name for the space")),
		common.WithString("space_type", common.Description("Space type: SPACE (default) or GROUP_CHAT")),
		common.WithAccountParam(),
	), common.Guard(HandleChatCreateSpace))

	// === Messages ===

	// chat_list_messages - List messages in a space
	s.AddTool(common.NewTool("chat_list_messages",
		common.WithDescription("List messages in a Google Chat space. Returns messages in reverse chronological order."),
		common.WithString("space_name", common.Required(), common.Description("Space resource name (e.g., 'spaces/AAAA1234')")),
		common.WithString("filter", common.Description("Filter messages (e.g., 'createTime > \"2024-01-01T00:00:00Z\"')")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleChatListMessages))

	// chat_get_message - Get a specific message
	s.AddTool(common.NewTool("chat_get_message",
		common.WithDescription("Get a specific Google Chat message by its resource name."),
		common.WithString("message_name", common.Required(), common.Description("Message resource name (e.g., 'spaces/AAAA1234/messages/msg123')")),
		common.WithAccountParam(),
	), common.Guard(HandleChatGetMessage))

	// chat_send_message - Send a message to a space
	s.AddTool(common.NewTool("chat_send_message",
		common.WithDescription("Send a text message to a Google Chat space. Optionally reply in a thread."),
		common.WithString("space_name", common.Required(), common.Description("Space resource name (e.g., 'spaces/AAAA1234')")),
		common.WithString("text", common.Required(), common.Description("Message text content")),
		common.WithString("thread_name", common.Description("Thread resource name to reply in (e.g., 'spaces/AAAA1234/threads/thread123')")),
		common.WithAccountParam(),
	), common.Guard(HandleChatSendMessage))

	// === Reactions ===

	// chat_create_reaction - Add a reaction to a message
	s.AddTool(common.NewTool("chat_create_reaction",
		common.WithDescription("Add a Unicode emoji reaction to a Google Chat message."),
		common.WithString("message_name", common.Required(), common.Description("Message resource name (e.g., 'spaces/AAAA1234/messages/msg123')")),
		common.WithString("emoji", common.Required(), common.Description("Unicode emoji (e.g., '\U0001F44D', '\u2764\uFE0F')")),
		common.WithAccountParam(),
	), common.Guard(HandleChatCreateReaction))

	// chat_delete_reaction - Remove a reaction
	s.AddTool(common.NewTool("chat_delete_reaction",
		common.WithDescription("Remove a reaction from a Google Chat message."),
		common.WithString("reaction_name", common.Required(), common.Description("Reaction resource name (e.g., 'spaces/AAAA1234/messages/msg123/reactions/react456')")),
		common.WithAccountParam(),
	), common.Guard(HandleChatDeleteReaction))

	// === Members ===

	// chat_list_members - List members of a space
	s.AddTool(common.NewTool("chat_list_members",
		common.WithDescription("List members of a Google Chat space including their roles."),
		common.WithString("space_name", common.Required(), common.Description("Space resource name (e.g., 'spaces/AAAA1234')")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleChatListMembers))
}
