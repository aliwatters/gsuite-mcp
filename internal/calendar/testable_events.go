package calendar

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/calendar/v3"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// TestableCalendarListEvents is the testable version of handleCalendarListEvents.
func TestableCalendarListEvents(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	calendarID := common.ParseStringArg(common.Args(request), "calendar_id", "primary")

	opts := &ListEventsOptions{
		Fields: CalendarEventListFields,
	}

	// Default to showing future events if no time range specified
	if timeMin := common.ParseStringArg(common.Args(request), "time_min", ""); timeMin != "" {
		opts.TimeMin = timeMin
	} else {
		// Default to now
		opts.TimeMin = time.Now().Format(time.RFC3339)
	}

	if timeMax := common.ParseStringArg(common.Args(request), "time_max", ""); timeMax != "" {
		opts.TimeMax = timeMax
	}

	opts.MaxResults = common.ParseMaxResults(common.Args(request), common.CalendarDefaultMaxResults, common.CalendarMaxResultsLimit)

	if pageToken := common.ParseStringArg(common.Args(request), "page_token", ""); pageToken != "" {
		opts.PageToken = pageToken
	}

	if query := common.ParseStringArg(common.Args(request), "query", ""); query != "" {
		opts.Query = query
	}

	// Expand recurring events into individual instances
	if common.ParseBoolArg(common.Args(request), "single_events", false) {
		opts.SingleEvents = true
		opts.OrderBy = "startTime"
	}

	// Filter by event types (e.g., "focusTime", "outOfOffice")
	if eventTypesRaw, ok := common.Args(request)["event_types"].([]any); ok && len(eventTypesRaw) > 0 {
		eventTypes := make([]string, 0, len(eventTypesRaw))
		for _, et := range eventTypesRaw {
			if etStr, ok := et.(string); ok && etStr != "" {
				eventTypes = append(eventTypes, etStr)
			}
		}
		if len(eventTypes) > 0 {
			opts.EventTypes = eventTypes
		}
	}

	resp, err := srv.ListEvents(ctx, calendarID, opts)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	events := make([]map[string]any, 0, len(resp.Items))
	for _, event := range resp.Items {
		events = append(events, formatEvent(event))
	}

	result := map[string]any{
		"calendar_id":     calendarID,
		"events":          events,
		"count":           len(events),
		"next_page_token": resp.NextPageToken,
	}

	return common.MarshalToolResult(result)
}

// TestableCalendarGetEvent is the testable version of handleCalendarGetEvent.
func TestableCalendarGetEvent(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	eventID, errResult := common.RequireStringArg(common.Args(request), "event_id")
	if errResult != nil {
		return errResult, nil
	}

	calendarID := common.ParseStringArg(common.Args(request), "calendar_id", common.DefaultCalendarID)

	event, err := srv.GetEvent(ctx, calendarID, eventID, CalendarEventGetFields)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	result := formatEventFull(event)
	result["calendar_id"] = calendarID

	return common.MarshalToolResult(result)
}

// TestableCalendarCreateEvent is the testable version of handleCalendarCreateEvent.
func TestableCalendarCreateEvent(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	args := common.Args(request)
	summary, errResult := common.RequireStringArg(args, "summary")
	if errResult != nil {
		return errResult, nil
	}

	calendarID := common.ParseStringArg(args, "calendar_id", common.DefaultCalendarID)

	recurrence, _, errResult := parseRecurrence(args)
	if errResult != nil {
		return errResult, nil
	}

	transparency, errResult := common.ParseEnumArg(args, "transparency", "", "transparent", "opaque")
	if errResult != nil {
		return errResult, nil
	}

	event := &calendar.Event{
		Summary: summary,
	}

	if desc := common.ParseStringArg(args, "description", ""); desc != "" {
		event.Description = desc
	}

	if loc := common.ParseStringArg(args, "location", ""); loc != "" {
		event.Location = loc
	}

	if colorID := common.ParseStringArg(args, "color_id", ""); colorID != "" {
		event.ColorId = colorID
	}

	if len(recurrence) > 0 {
		event.Recurrence = recurrence
	}

	if transparency != "" {
		event.Transparency = transparency
	}

	// Set start/end times (required start_time, optional end_time/all_day/timezone)
	if errResult := setNewEventTimes(event, args); errResult != nil {
		return errResult, nil
	}

	// Attendees
	if attendees := parseAttendees(args); attendees != nil {
		event.Attendees = attendees
	}

	// Reminders
	if reminders := parseReminders(args); reminders != nil {
		event.Reminders = reminders
	}

	// Google Meet conferencing
	addConferencing := common.ParseBoolArg(args, "add_conferencing", false)

	if addConferencing {
		startTime := common.ParseStringArg(args, "start_time", "")
		event.ConferenceData = buildConferenceData(calendarID, startTime, summary)
	}

	confVersion := 0
	if addConferencing {
		confVersion = 1
	}

	created, err := srv.CreateEvent(ctx, calendarID, event, confVersion)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	result := formatEvent(created)
	result["calendar_id"] = calendarID
	result["html_link"] = created.HtmlLink

	// Include Meet link if conferencing was added
	if created.HangoutLink != "" {
		result["meet_link"] = created.HangoutLink
	}

	return common.MarshalToolResult(result)
}

// TestableCalendarUpdateEvent is the testable version of handleCalendarUpdateEvent.
func TestableCalendarUpdateEvent(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	args := common.Args(request)
	eventID, errResult := common.RequireStringArg(args, "event_id")
	if errResult != nil {
		return errResult, nil
	}

	recurrence, recurrenceProvided, errResult := parseRecurrence(args)
	if errResult != nil {
		return errResult, nil
	}

	transparency, errResult := common.ParseEnumArg(args, "transparency", "", "transparent", "opaque")
	if errResult != nil {
		return errResult, nil
	}

	calendarID := common.ParseStringArg(args, "calendar_id", common.DefaultCalendarID)

	// First, get the existing event
	event, err := srv.GetEvent(ctx, calendarID, eventID, "")
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Failed to get event: %v", err)), nil
	}

	// Update fields that are provided
	if summary := common.ParseStringArg(args, "summary", ""); summary != "" {
		event.Summary = summary
	}
	if val, ok := args["description"].(string); ok {
		event.Description = val
	}
	if val, ok := args["location"].(string); ok {
		event.Location = val
	}
	if colorID := common.ParseStringArg(args, "color_id", ""); colorID != "" {
		event.ColorId = colorID
	}
	if recurrenceProvided && len(recurrence) > 0 {
		event.Recurrence = recurrence
	}
	if transparency != "" {
		event.Transparency = transparency
	}

	// Update times if provided
	if errResult := updateEventTimes(event, args); errResult != nil {
		return errResult, nil
	}

	// Update attendees if provided
	if attendees := parseAttendees(args); attendees != nil {
		event.Attendees = attendees
	}

	updated, err := srv.UpdateEvent(ctx, calendarID, eventID, event)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	result := formatEvent(updated)
	result["calendar_id"] = calendarID
	result["html_link"] = updated.HtmlLink

	return common.MarshalToolResult(result)
}

// TestableCalendarDeleteEvent is the testable version of handleCalendarDeleteEvent.
func TestableCalendarDeleteEvent(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	eventID, errResult := common.RequireStringArg(common.Args(request), "event_id")
	if errResult != nil {
		return errResult, nil
	}

	calendarID := common.ParseStringArg(common.Args(request), "calendar_id", common.DefaultCalendarID)

	err := srv.DeleteEvent(ctx, calendarID, eventID)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	result := map[string]any{
		"success":     true,
		"event_id":    eventID,
		"calendar_id": calendarID,
		"message":     "Event deleted successfully",
	}

	return common.MarshalToolResult(result)
}

// TestableCalendarQuickAdd creates an event from natural language string.
func TestableCalendarQuickAdd(ctx context.Context, request *mcp.CallToolRequest, deps *CalendarHandlerDeps) (*mcp.CallToolResult, error) {
	srv, errResult, ok := ResolveCalendarServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}

	text, errResult := common.RequireStringArg(common.Args(request), "text")
	if errResult != nil {
		return errResult, nil
	}

	calendarID := common.ParseStringArg(common.Args(request), "calendar_id", common.DefaultCalendarID)

	event, err := srv.QuickAddEvent(ctx, calendarID, text)
	if err != nil {
		return common.NewToolResultError(fmt.Sprintf("Calendar API error: %v", err)), nil
	}

	result := formatEvent(event)
	result["html_link"] = event.HtmlLink

	return common.MarshalToolResult(result)
}
