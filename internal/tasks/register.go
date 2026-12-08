package tasks

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Tasks tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// === Tasks Core (Phase 1) ===

	// tasks_list_tasklists - List all task lists
	s.AddTool(common.NewTool("tasks_list_tasklists",
		common.WithDescription("List all Google Tasks task lists."),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 100)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleTasksListTasklists))

	// tasks_list - List tasks in a task list
	s.AddTool(common.NewTool("tasks_list",
		common.WithDescription("List tasks in a Google Tasks task list."),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default' for primary list)")),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 100)")),
		common.WithPageToken(),
		common.WithBoolean("show_completed", common.Description("Include completed tasks (default: true)")),
		common.WithBoolean("show_hidden", common.Description("Include hidden tasks (default: false)")),
		common.WithString("due_min", common.Description("Filter tasks due on or after this date (RFC3339)")),
		common.WithString("due_max", common.Description("Filter tasks due on or before this date (RFC3339)")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksList))

	// tasks_get - Get task details
	s.AddTool(common.NewTool("tasks_get",
		common.WithDescription("Get full details of a Google Task."),
		common.WithString("task_id", common.Required(), common.Description("Task ID")),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default')")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksGet))

	// tasks_create - Create a new task
	s.AddTool(common.NewTool("tasks_create",
		common.WithDescription("Create a new Google Task."),
		common.WithString("title", common.Required(), common.Description("Task title")),
		common.WithString("notes", common.Description("Task notes/description")),
		common.WithString("due", common.Description("Due date (RFC3339 format, e.g., 2024-02-15T00:00:00Z)")),
		common.WithString("parent", common.Description("Parent task ID (creates as subtask)")),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default')")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksCreate))

	// tasks_update - Update task
	s.AddTool(common.NewTool("tasks_update",
		common.WithDescription("Update a Google Task (title, notes, due date)."),
		common.WithString("task_id", common.Required(), common.Description("Task ID")),
		common.WithString("title", common.Description("New task title")),
		common.WithString("notes", common.Description("New task notes/description")),
		common.WithString("due", common.Description("New due date (RFC3339 format)")),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default')")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksUpdate))

	// tasks_complete - Mark task as completed
	s.AddTool(common.NewTool("tasks_complete",
		common.WithDescription("Mark a Google Task as completed."),
		common.WithString("task_id", common.Required(), common.Description("Task ID")),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default')")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksComplete))

	// tasks_delete - Delete a task
	s.AddTool(common.NewTool("tasks_delete",
		common.WithDescription("Delete a Google Task."),
		common.WithString("task_id", common.Required(), common.Description("Task ID")),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default')")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksDelete))

	// === Tasks Extended (Phase 2) ===

	// tasks_create_tasklist - Create a new task list
	s.AddTool(common.NewTool("tasks_create_tasklist",
		common.WithDescription("Create a new Google Tasks task list."),
		common.WithString("title", common.Required(), common.Description("Title for the new task list")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksCreateTasklist))

	// tasks_update_tasklist - Rename a task list
	s.AddTool(common.NewTool("tasks_update_tasklist",
		common.WithDescription("Rename a Google Tasks task list."),
		common.WithString("tasklist_id", common.Required(), common.Description("Task list ID to update")),
		common.WithString("title", common.Required(), common.Description("New title for the task list")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksUpdateTasklist))

	// tasks_delete_tasklist - Delete a task list
	s.AddTool(common.NewTool("tasks_delete_tasklist",
		common.WithDescription("Delete a Google Tasks task list."),
		common.WithString("tasklist_id", common.Required(), common.Description("Task list ID to delete")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksDeleteTasklist))

	// tasks_move - Reorder task or move to different position/parent
	s.AddTool(common.NewTool("tasks_move",
		common.WithDescription("Move a Google Task to a different position or parent. Use to reorder tasks or create subtasks."),
		common.WithString("task_id", common.Required(), common.Description("Task ID to move")),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default')")),
		common.WithString("parent", common.Description("Parent task ID (makes this task a subtask)")),
		common.WithString("previous", common.Description("Previous sibling task ID (positions task after this one)")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksMove))

	// tasks_clear_completed - Clear all completed tasks from a list
	s.AddTool(common.NewTool("tasks_clear_completed",
		common.WithDescription("Clear all completed tasks from a Google Tasks task list."),
		common.WithString("tasklist_id", common.Description("Task list ID (default: '@default' for primary list)")),
		common.WithAccountParam(),
	), common.Guard(HandleTasksClearCompleted))
}
