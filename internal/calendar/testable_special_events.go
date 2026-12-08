package calendar

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/calendar/v3"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableCalendarCreateFocusTime creates a Focus Time event with auto-decline.
func TestableCalendarCreateFocusTime(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	summary := common.ParseStringArg(common.Args(request), "summary", "Focus Time")
	calendarID := common.ParseStringArg(common.Args(request), "calendar_id", common.DefaultCalendarID)

	event := &calendar.Event{
		Summary:   summary,
		EventType: "focusTime",
	}

	if desc := common.ParseStringArg(common.Args(request), "description", ""); desc != "" {
		event.Description = desc
	}

	// Set start/end times
	if errResult := setNewEventTimes(event, common.Args(request)); errResult != nil {
		return errResult, nil
	}

	// Focus Time uses FocusTimeProperties for auto-decline
	autoDecline := common.ParseBoolArg(common.Args(request), "auto_decline", true)
	declineMessage := common.ParseStringArg(common.Args(request), "decline_message", "Declined because I am in focus time.")
	chatStatus := common.ParseStringArg(common.Args(request), "chat_status", "doNotDisturb")

	event.FocusTimeProperties = &calendar.EventFocusTimeProperties{
		AutoDeclineMode: boolToDeclineMode(autoDecline),
		DeclineMessage:  declineMessage,
		ChatStatus:      chatStatus,
	}

	// Recurrence
	if rrule := common.ParseStringArg(common.Args(request), "recurrence", ""); rrule != "" {
		event.Recurrence = []string{rrule}
	}

	created, err := srv.CreateEvent(ctx, calendarID, event, 0)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	result := formatEvent(created)
	result["html_link"] = created.HtmlLink
	result["event_type"] = "focusTime"

	return common.MarshalToolResult(result)
}

// TestableCalendarCreateOutOfOffice creates an Out of Office event.
func TestableCalendarCreateOutOfOffice(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	summary := common.ParseStringArg(common.Args(request), "summary", "Out of office")
	calendarID := common.ParseStringArg(common.Args(request), "calendar_id", common.DefaultCalendarID)

	event := &calendar.Event{
		Summary:   summary,
		EventType: "outOfOffice",
	}

	if desc := common.ParseStringArg(common.Args(request), "description", ""); desc != "" {
		event.Description = desc
	}

	// Set start/end times
	if errResult := setNewEventTimes(event, common.Args(request)); errResult != nil {
		return errResult, nil
	}

	// Out of Office uses OutOfOfficeProperties for auto-decline
	autoDecline := common.ParseBoolArg(common.Args(request), "auto_decline", true)
	declineMessage := common.ParseStringArg(common.Args(request), "decline_message", "I am out of office and unable to attend.")

	event.OutOfOfficeProperties = &calendar.EventOutOfOfficeProperties{
		AutoDeclineMode: boolToDeclineMode(autoDecline),
		DeclineMessage:  declineMessage,
	}

	// Recurrence
	if rrule := common.ParseStringArg(common.Args(request), "recurrence", ""); rrule != "" {
		event.Recurrence = []string{rrule}
	}

	created, err := srv.CreateEvent(ctx, calendarID, event, 0)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	result := formatEvent(created)
	result["html_link"] = created.HtmlLink
	result["event_type"] = "outOfOffice"

	return common.MarshalToolResult(result)
}

// boolToDeclineMode converts a boolean auto_decline flag to the Google Calendar API decline mode string.
func boolToDeclineMode(autoDecline bool) string {
	if autoDecline {
		return "declineAllConflictingInvitations"
	}
	return "declineNone"
}
