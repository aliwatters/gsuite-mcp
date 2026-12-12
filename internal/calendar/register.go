package calendar

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Calendar tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	// === Calendar Core (Phase 1) ===

	// calendar_list_events - List upcoming events
	s.AddTool(common.NewTool("calendar_list_events",
		common.WithDescription("List upcoming calendar events with optional date/time filtering."),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary' for main calendar)")),
		common.WithString("time_min", common.Description("Start of time range (RFC3339, e.g., 2024-01-15T00:00:00Z). Defaults to now.")),
		common.WithString("time_max", common.Description("End of time range (RFC3339)")),
		common.WithNumber("max_results", common.Description("Maximum events to return (1-250, default 25)")),
		common.WithPageToken(),
		common.WithString("query", common.Description("Free text search query")),
		common.WithBoolean("single_events", common.Description("Expand recurring events into instances (default: false)")),
		common.WithArray("event_types", common.Description("Filter by event types: 'default', 'focusTime', 'outOfOffice', 'workingLocation'")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarListEvents))

	// calendar_get_event - Get full event details
	s.AddTool(common.NewTool("calendar_get_event",
		common.WithDescription("Get full details for a calendar event."),
		common.WithString("event_id", common.Required(), common.Description("Calendar event ID")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarGetEvent))

	// calendar_create_event - Create new calendar event
	s.AddTool(common.NewTool("calendar_create_event",
		common.WithDescription("Create a new calendar event."),
		common.WithString("summary", common.Required(), common.Description("Event title")),
		common.WithString("start_time", common.Required(), common.Description("Start time (RFC3339, e.g., 2024-01-15T09:00:00-08:00)")),
		common.WithString("end_time", common.Description("End time (RFC3339). Defaults to 1 hour after start.")),
		common.WithString("description", common.Description("Event description")),
		common.WithString("location", common.Description("Event location")),
		common.WithString("color_id", common.Description("Event color ID (valid values: 1-11). Omit or leave empty to use the default color.")),
		common.WithString("timezone", common.Description("Timezone (e.g., America/Los_Angeles)")),
		common.WithBoolean("all_day", common.Description("Create all-day event (use YYYY-MM-DD for start/end)")),
		common.WithBoolean("add_conferencing", common.Description("Add Google Meet video conferencing to the event")),
		common.WithArray("attendees", common.Description("List of attendee email addresses")),
		common.WithArray("reminders", common.Description("List of reminder times in minutes before event")),
		common.WithArray("recurrence", common.Description("RFC 5545 recurrence lines (e.g., ['RRULE:FREQ=WEEKLY;BYDAY=MO', 'EXDATE;TZID=America/Los_Angeles:20261228T090000'])"), common.WithStringItems()),
		common.WithString("transparency", common.Enum("transparent", "opaque"), common.Description("Whether the event blocks time on the calendar: 'transparent' (Free) or 'opaque' (Busy)")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarCreateEvent))

	// calendar_update_event - Modify existing event
	s.AddTool(common.NewTool("calendar_update_event",
		common.WithDescription("Update an existing calendar event. Only provided fields are updated."),
		common.WithString("event_id", common.Required(), common.Description("Calendar event ID")),
		common.WithString("summary", common.Description("Event title")),
		common.WithString("start_time", common.Description("Start time (RFC3339)")),
		common.WithString("end_time", common.Description("End time (RFC3339)")),
		common.WithString("description", common.Description("Event description")),
		common.WithString("location", common.Description("Event location")),
		common.WithString("color_id", common.Description("Event color ID (valid values: 1-11). Omit or leave empty to preserve the existing color.")),
		common.WithArray("attendees", common.Description("List of attendee email addresses (replaces existing)")),
		common.WithArray("recurrence", common.Description("RFC 5545 recurrence lines (replaces existing)"), common.WithStringItems()),
		common.WithString("transparency", common.Enum("transparent", "opaque"), common.Description("Whether the event blocks time on the calendar: 'transparent' (Free) or 'opaque' (Busy)")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarUpdateEvent))

	// calendar_delete_event - Remove calendar event
	s.AddTool(common.NewTool("calendar_delete_event",
		common.WithDescription("Delete a calendar event."),
		common.WithString("event_id", common.Required(), common.Description("Calendar event ID")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarDeleteEvent))

	// === Calendar Extended (Phase 2) ===

	// calendar_list_calendars - List all calendars
	s.AddTool(common.NewTool("calendar_list_calendars",
		common.WithDescription("List all calendars the user has access to."),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarListCalendars))

	// calendar_create_calendar - Create a secondary calendar
	s.AddTool(common.NewTool("calendar_create_calendar",
		common.WithDescription("Create a new secondary calendar."),
		common.WithString("summary", common.Required(), common.Description("Calendar title")),
		common.WithString("description", common.Description("Calendar description")),
		common.WithString("time_zone", common.Description("IANA time zone (e.g., America/Los_Angeles)")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarCreateCalendar))

	// calendar_quick_add - Create event from natural language
	s.AddTool(common.NewTool("calendar_quick_add",
		common.WithDescription("Create a calendar event from a natural language string (e.g., 'Lunch with Bob tomorrow at noon')."),
		common.WithString("text", common.Required(), common.Description("Natural language event description")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarQuickAdd))

	// calendar_free_busy - Query free/busy information
	s.AddTool(common.NewTool("calendar_free_busy",
		common.WithDescription("Query free/busy information for one or more calendars."),
		common.WithString("time_min", common.Required(), common.Description("Start of time range (RFC3339)")),
		common.WithString("time_max", common.Required(), common.Description("End of time range (RFC3339)")),
		common.WithArray("calendar_ids", common.Description("Calendar IDs to query (default: ['primary'])")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarFreeBusy))

	// calendar_list_instances - List recurring event instances
	s.AddTool(common.NewTool("calendar_list_instances",
		common.WithDescription("List instances of a recurring event."),
		common.WithString("event_id", common.Required(), common.Description("Recurring event ID")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithString("time_min", common.Description("Start of time range (RFC3339)")),
		common.WithString("time_max", common.Description("End of time range (RFC3339)")),
		common.WithNumber("max_results", common.Description("Maximum instances to return (1-250, default 25)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarListInstances))

	// calendar_update_instance - Update single recurring event instance
	s.AddTool(common.NewTool("calendar_update_instance",
		common.WithDescription("Update a single instance of a recurring event."),
		common.WithString("instance_id", common.Required(), common.Description("Instance ID (from calendar_list_instances)")),
		common.WithString("summary", common.Description("Event title")),
		common.WithString("start_time", common.Description("Start time (RFC3339)")),
		common.WithString("end_time", common.Description("End time (RFC3339)")),
		common.WithString("description", common.Description("Event description")),
		common.WithString("location", common.Description("Event location")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarUpdateInstance))

	// === Calendar Special Events (Phase 3) ===

	// calendar_create_focus_time - Create Focus Time event
	s.AddTool(common.NewTool("calendar_create_focus_time",
		common.WithDescription("Create a Focus Time event that auto-declines conflicting meetings."),
		common.WithString("start_time", common.Required(), common.Description("Start time (RFC3339, e.g., 2024-01-15T09:00:00-08:00)")),
		common.WithString("end_time", common.Description("End time (RFC3339). Defaults to 1 hour after start.")),
		common.WithString("summary", common.Description("Event title (default: 'Focus Time')")),
		common.WithString("description", common.Description("Event description")),
		common.WithString("timezone", common.Description("Timezone (e.g., America/Los_Angeles)")),
		common.WithBoolean("auto_decline", common.Description("Auto-decline conflicting invitations (default: true)")),
		common.WithString("decline_message", common.Description("Message sent when declining (default: 'Declined because I am in focus time.')")),
		common.WithString("chat_status", common.Description("Chat status during focus time: 'doNotDisturb' or 'available' (default: 'doNotDisturb')")),
		common.WithString("recurrence", common.Description("RRULE for recurring focus time (e.g., 'RRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR')")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarCreateFocusTime))

	// calendar_create_out_of_office - Create Out of Office event
	s.AddTool(common.NewTool("calendar_create_out_of_office",
		common.WithDescription("Create an Out of Office event that auto-declines meetings."),
		common.WithString("start_time", common.Required(), common.Description("Start time (RFC3339, e.g., 2024-01-15T09:00:00-08:00)")),
		common.WithString("end_time", common.Description("End time (RFC3339). Defaults to 1 hour after start.")),
		common.WithString("summary", common.Description("Event title (default: 'Out of office')")),
		common.WithString("description", common.Description("Event description")),
		common.WithString("timezone", common.Description("Timezone (e.g., America/Los_Angeles)")),
		common.WithBoolean("all_day", common.Description("Create all-day OOO event (use YYYY-MM-DD for start/end)")),
		common.WithBoolean("auto_decline", common.Description("Auto-decline conflicting invitations (default: true)")),
		common.WithString("decline_message", common.Description("Message sent when declining (default: 'I am out of office and unable to attend.')")),
		common.WithString("recurrence", common.Description("RRULE for recurring OOO (e.g., 'RRULE:FREQ=WEEKLY;BYDAY=FR')")),
		common.WithString("calendar_id", common.Description("Calendar ID (default: 'primary')")),
		common.WithAccountParam(),
	), common.Guard(HandleCalendarCreateOOO))
}
