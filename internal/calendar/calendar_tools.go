package calendar

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/calendar/v3"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// Calendar API field constants for optimized responses.
// These reduce response payload size by only requesting needed fields.
const (
	// CalendarEventListFields contains fields for event listings (compact format)
	CalendarEventListFields = "nextPageToken,items(id,summary,status,start,end,location,colorId,htmlLink,hangoutLink,eventType,recurrence,transparency)"
	// CalendarEventGetFields contains fields for single event retrieval (full format)
	CalendarEventGetFields = "id,summary,status,description,location,colorId,start,end,htmlLink,created,updated,creator,organizer,attendees,reminders,recurrence,recurringEventId,transparency,hangoutLink,conferenceData,eventType"
	// CalendarListFields contains fields for calendar list
	CalendarListFields = "items(id,summary,description,primary,backgroundColor,accessRole,timeZone)"
)

// extractDateFromDateTime safely extracts the date portion (YYYY-MM-DD) from a datetime string.
// Returns an error if the string is too short.
func extractDateFromDateTime(dateTime string) (string, error) {
	if len(dateTime) < 10 {
		return "", fmt.Errorf("date string too short: expected at least 10 characters (YYYY-MM-DD), got %d", len(dateTime))
	}
	return dateTime[:10], nil
}

// updateEventTimes updates start/end times on an existing event from request arguments.
// It handles both all-day and timed events. Returns a tool error result if parsing fails, or nil on success.
func updateEventTimes(event *calendar.Event, args map[string]any) *mcp.CallToolResult {
	if startTime := common.ParseStringArg(args, "start_time", ""); startTime != "" {
		if event.Start.Date != "" {
			startDate, err := extractDateFromDateTime(startTime)
			if err != nil {
				return common.NewToolResultError(fmt.Sprintf("Invalid start_time for all-day event: %v", err))
			}
			event.Start = &calendar.EventDateTime{Date: startDate}
		} else {
			event.Start = &calendar.EventDateTime{DateTime: startTime}
		}
	}
	if endTime := common.ParseStringArg(args, "end_time", ""); endTime != "" {
		if event.End.Date != "" {
			endDate, err := extractDateFromDateTime(endTime)
			if err != nil {
				return common.NewToolResultError(fmt.Sprintf("Invalid end_time for all-day event: %v", err))
			}
			event.End = &calendar.EventDateTime{Date: endDate}
		} else {
			event.End = &calendar.EventDateTime{DateTime: endTime}
		}
	}
	return nil
}

// setNewEventTimes sets start/end times on a new event from request arguments.
// Requires start_time. Branches on all_day: all-day uses Date fields with same-day default,
// timed uses DateTime fields with +1 hour default. Applies timezone to both Start and End.
func setNewEventTimes(event *calendar.Event, args map[string]any) *mcp.CallToolResult {
	startTime := common.ParseStringArg(args, "start_time", "")
	if startTime == "" {
		return common.NewToolResultError("start_time parameter is required (RFC3339 format, e.g., 2024-01-15T09:00:00-08:00)")
	}

	allDay := common.ParseBoolArg(args, "all_day", false)

	if allDay {
		startDate, err := extractDateFromDateTime(startTime)
		if err != nil {
			return common.NewToolResultError(fmt.Sprintf("Invalid start_time for all-day event: %v", err))
		}
		event.Start = &calendar.EventDateTime{Date: startDate}

		endTime := common.ParseStringArg(args, "end_time", "")
		if endTime != "" {
			endDate, err := extractDateFromDateTime(endTime)
			if err != nil {
				return common.NewToolResultError(fmt.Sprintf("Invalid end_time for all-day event: %v", err))
			}
			event.End = &calendar.EventDateTime{Date: endDate}
		} else {
			event.End = &calendar.EventDateTime{Date: startDate}
		}
	} else {
		event.Start = &calendar.EventDateTime{DateTime: startTime}
		endTime := common.ParseStringArg(args, "end_time", "")
		if endTime != "" {
			event.End = &calendar.EventDateTime{DateTime: endTime}
		} else {
			t, err := time.Parse(time.RFC3339, startTime)
			if err != nil {
				return common.NewToolResultError(fmt.Sprintf("Invalid start_time format: %v", err))
			}
			event.End = &calendar.EventDateTime{DateTime: t.Add(time.Hour).Format(time.RFC3339)}
		}
	}

	if tz := common.ParseStringArg(args, "timezone", ""); tz != "" {
		event.Start.TimeZone = tz
		event.End.TimeZone = tz
	}

	return nil
}

// parseAttendees extracts attendee emails from request arguments and returns calendar attendees.
func parseAttendees(args map[string]any) []*calendar.EventAttendee {
	attendeesRaw, ok := args["attendees"].([]any)
	if !ok {
		return nil
	}
	attendees := make([]*calendar.EventAttendee, 0, len(attendeesRaw))
	for _, a := range attendeesRaw {
		if email, ok := a.(string); ok && email != "" {
			attendees = append(attendees, &calendar.EventAttendee{Email: email})
		}
	}
	if len(attendees) == 0 {
		return nil
	}
	return attendees
}

// parseReminders extracts reminder overrides from request arguments.
func parseReminders(args map[string]any) *calendar.EventReminders {
	reminders, ok := args["reminders"].([]any)
	if !ok || len(reminders) == 0 {
		return nil
	}
	overrides := make([]*calendar.EventReminder, 0, len(reminders))
	for _, r := range reminders {
		if minutes, ok := r.(float64); ok {
			overrides = append(overrides, &calendar.EventReminder{
				Method:  "popup",
				Minutes: int64(minutes),
			})
		}
	}
	if len(overrides) == 0 {
		return nil
	}
	return &calendar.EventReminders{
		UseDefault: false,
		Overrides:  overrides,
	}
}

// buildConferenceData creates Google Meet conference data for an event.
func buildConferenceData(calendarID, startTime, summary string) *calendar.ConferenceData {
	hashInput := fmt.Sprintf("%s|%s|%s", calendarID, startTime, summary)
	hash := sha256.Sum256([]byte(hashInput))
	requestID := hex.EncodeToString(hash[:16])

	return &calendar.ConferenceData{
		CreateRequest: &calendar.CreateConferenceRequest{
			RequestId: requestID,
			ConferenceSolutionKey: &calendar.ConferenceSolutionKey{
				Type: "hangoutsMeet",
			},
		},
	}
}

// parseOptionalStringArg reads an optional string argument, rejecting non-string values.
func parseOptionalStringArg(args map[string]any, key string) (string, *mcp.CallToolResult) {
	raw, present := args[key]
	if !present || raw == nil {
		return "", nil
	}
	val, ok := raw.(string)
	if !ok {
		log.Printf("calendar argument %s rejected: expected string, got %T", key, raw)
		return "", common.NewToolResultError(fmt.Sprintf("%s: expected a string, got %T", key, raw))
	}
	return val, nil
}

// validateCalendarTimeZone validates an optional IANA time_zone argument.
func validateCalendarTimeZone(args map[string]any) (string, *mcp.CallToolResult) {
	raw, errResult := parseOptionalStringArg(args, "time_zone")
	if errResult != nil {
		return "", errResult
	}
	if raw == "" {
		return "", nil
	}
	tz := strings.TrimSpace(raw)
	if tz == "" {
		log.Printf("calendar argument time_zone rejected: blank string")
		return "", common.NewToolResultError("time_zone cannot be blank")
	}
	if strings.EqualFold(tz, "Local") || strings.ContainsAny(tz, " \t") {
		log.Printf("calendar argument time_zone rejected: invalid zone %q", raw)
		return "", common.NewToolResultError(fmt.Sprintf("time_zone %q must be an IANA time zone name such as America/Los_Angeles", raw))
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		log.Printf("calendar argument time_zone rejected: LoadLocation(%q) failed: %v", tz, err)
		return "", common.NewToolResultError(fmt.Sprintf("time_zone %q is not a valid IANA time zone: %v", tz, err))
	}
	return tz, nil
}

// parseRecurrence extracts and validates optional RFC 5545 recurrence lines.
// Returns (lines, provided, errResult).
func parseRecurrence(args map[string]any) ([]string, bool, *mcp.CallToolResult) {
	raw, present := args["recurrence"]
	if !present || raw == nil {
		return nil, false, nil
	}

	var rawStrings []string
	switch v := raw.(type) {
	case []any:
		rawStrings = make([]string, 0, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				log.Printf("calendar argument recurrence[%d] rejected: expected string, got %T", i, item)
				return nil, false, common.NewToolResultError(fmt.Sprintf("recurrence[%d]: expected a non-empty string, got %T", i, item))
			}
			rawStrings = append(rawStrings, s)
		}
	case []string:
		rawStrings = v
	default:
		log.Printf("calendar argument recurrence rejected: expected array of strings, got %T", raw)
		return nil, false, common.NewToolResultError(fmt.Sprintf("recurrence: expected an array of RFC 5545 strings, got %T", raw))
	}

	lines := make([]string, 0, len(rawStrings))
	for i, s := range rawStrings {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			log.Printf("calendar argument recurrence[%d] rejected: empty recurrence line", i)
			return nil, false, common.NewToolResultError(fmt.Sprintf("recurrence[%d]: recurrence line cannot be empty", i))
		}
		lines = append(lines, trimmed)
	}
	return lines, true, nil
}

// === Handle functions - generated via WrapHandler ===

var (
	HandleCalendarListEvents      = common.WrapHandler[CalendarService](TestableCalendarListEvents)
	HandleCalendarGetEvent        = common.WrapHandler[CalendarService](TestableCalendarGetEvent)
	HandleCalendarCreateEvent     = common.WrapHandler[CalendarService](TestableCalendarCreateEvent)
	HandleCalendarUpdateEvent     = common.WrapHandler[CalendarService](TestableCalendarUpdateEvent)
	HandleCalendarDeleteEvent     = common.WrapHandler[CalendarService](TestableCalendarDeleteEvent)
	HandleCalendarListCalendars   = common.WrapHandler[CalendarService](TestableCalendarListCalendars)
	HandleCalendarCreateCalendar  = common.WrapHandler[CalendarService](TestableCalendarCreateCalendar)
	HandleCalendarQuickAdd        = common.WrapHandler[CalendarService](TestableCalendarQuickAdd)
	HandleCalendarFreeBusy        = common.WrapHandler[CalendarService](TestableCalendarFreeBusy)
	HandleCalendarListInstances   = common.WrapHandler[CalendarService](TestableCalendarListInstances)
	HandleCalendarUpdateInstance  = common.WrapHandler[CalendarService](TestableCalendarUpdateInstance)
	HandleCalendarCreateFocusTime = common.WrapHandler[CalendarService](TestableCalendarCreateFocusTime)
	HandleCalendarCreateOOO       = common.WrapHandler[CalendarService](TestableCalendarCreateOutOfOffice)
)
