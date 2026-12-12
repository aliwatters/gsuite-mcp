package calendar

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// ============================================================================
// calendar_create_calendar tests
// ============================================================================

func TestCalendarCreateCalendar(t *testing.T) {
	tests := []struct {
		name       string
		args       map[string]any
		setupMock  func(*MockCalendarService)
		wantErr    bool
		errContain string
		validate   func(t *testing.T, fixtures *CalendarTestFixtures, result string)
	}{
		{
			name: "create secondary calendar with all fields",
			args: map[string]any{
				"summary":     "Community Reference Schedule",
				"description": "Weekly public schedule",
				"time_zone":   "America/Los_Angeles",
			},
			validate: func(t *testing.T, fixtures *CalendarTestFixtures, result string) {
				var data map[string]any
				if err := json.Unmarshal([]byte(result), &data); err != nil {
					t.Fatalf("failed to parse response: %v", err)
				}
				calID, ok := data["id"].(string)
				if !ok || calID == "" {
					t.Fatalf("expected non-empty calendar id, got %v", data["id"])
				}
				if data["summary"] != "Community Reference Schedule" {
					t.Errorf("expected summary 'Community Reference Schedule', got %v", data["summary"])
				}
				if data["description"] != "Weekly public schedule" {
					t.Errorf("expected description 'Weekly public schedule', got %v", data["description"])
				}
				if data["time_zone"] != "America/Los_Angeles" {
					t.Errorf("expected time_zone 'America/Los_Angeles', got %v", data["time_zone"])
				}
				if _, exists := fixtures.MockService.Calendars[calID]; !exists {
					t.Errorf("expected created calendar %q to be stored in mock calendars", calID)
				}
			},
		},
		{
			name: "create secondary calendar with only required summary",
			args: map[string]any{
				"summary": "Side Schedule",
			},
			validate: func(t *testing.T, fixtures *CalendarTestFixtures, result string) {
				var data map[string]any
				if err := json.Unmarshal([]byte(result), &data); err != nil {
					t.Fatalf("failed to parse response: %v", err)
				}
				if data["summary"] != "Side Schedule" {
					t.Errorf("expected summary 'Side Schedule', got %v", data["summary"])
				}
				if _, hasDesc := data["description"]; hasDesc {
					t.Errorf("did not expect description when omitted, got %v", data["description"])
				}
				if _, hasTZ := data["time_zone"]; hasTZ {
					t.Errorf("did not expect time_zone when omitted, got %v", data["time_zone"])
				}
			},
		},
		{
			name:       "missing summary",
			args:       map[string]any{"description": "No title"},
			wantErr:    true,
			errContain: "summary parameter is required",
		},
		{
			name:       "blank summary",
			args:       map[string]any{"summary": "   "},
			wantErr:    true,
			errContain: "summary parameter is required",
		},
		{
			name:       "non-string description",
			args:       map[string]any{"summary": "Valid", "description": 123},
			wantErr:    true,
			errContain: "description: expected a string",
		},
		{
			name:       "invalid IANA time_zone",
			args:       map[string]any{"summary": "Valid", "time_zone": "Mars/Olympus_Mons"},
			wantErr:    true,
			errContain: "not a valid IANA time zone",
		},
		{
			name:       "Local time_zone rejected",
			args:       map[string]any{"summary": "Valid", "time_zone": "Local"},
			wantErr:    true,
			errContain: "must be an IANA time zone",
		},
		{
			name:       "blank time_zone rejected",
			args:       map[string]any{"summary": "Valid", "time_zone": "   "},
			wantErr:    true,
			errContain: "time_zone cannot be blank",
		},
		{
			name:       "non-string time_zone rejected",
			args:       map[string]any{"summary": "Valid", "time_zone": 42},
			wantErr:    true,
			errContain: "time_zone: expected a string",
		},
		{
			name: "api error",
			args: map[string]any{"summary": "Failing Calendar"},
			setupMock: func(m *MockCalendarService) {
				m.Error = errors.New("API error")
			},
			wantErr:    true,
			errContain: "Calendar API error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewCalendarTestFixtures()
			if tt.setupMock != nil {
				tt.setupMock(fixtures.MockService)
			}

			request := CreateMCPRequest(tt.args)
			result, err := TestableCalendarCreateCalendar(context.Background(), request, fixtures.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			content := getCalendarTextContent(result)
			if tt.wantErr {
				if !result.IsError {
					t.Errorf("expected error result, got success: %s", content)
				}
				if tt.errContain != "" && !strings.Contains(content, tt.errContain) {
					t.Errorf("expected error containing %q, got %q", tt.errContain, content)
				}
				return
			}

			if result.IsError {
				t.Fatalf("unexpected error: %s", content)
			}

			if tt.validate != nil {
				tt.validate(t, fixtures, content)
			}
		})
	}
}

// ============================================================================
// recurrence and transparency validation & creation tests
// ============================================================================

func TestCalendarCreateEventRecurrenceAndTransparency(t *testing.T) {
	tests := []struct {
		name       string
		args       map[string]any
		wantErr    bool
		errContain string
		validate   func(t *testing.T, fixtures *CalendarTestFixtures, result string)
	}{
		{
			name: "create recurring free event with RRULE and EXDATE",
			args: map[string]any{
				"summary":      "Weekly Office Hours",
				"start_time":   "2026-10-26T09:00:00-07:00",
				"end_time":     "2026-10-26T10:00:00-07:00",
				"timezone":     "America/Los_Angeles",
				"recurrence":   []any{"RRULE:FREQ=WEEKLY;BYDAY=MO", "EXDATE;TZID=America/Los_Angeles:20261228T090000"},
				"transparency": "transparent",
			},
			validate: func(t *testing.T, fixtures *CalendarTestFixtures, result string) {
				var data map[string]any
				if err := json.Unmarshal([]byte(result), &data); err != nil {
					t.Fatalf("failed to parse response: %v", err)
				}
				if data["transparency"] != "transparent" {
					t.Errorf("expected transparency 'transparent', got %v", data["transparency"])
				}
				rec, ok := data["recurrence"].([]any)
				if !ok || len(rec) != 2 {
					t.Fatalf("expected 2 recurrence lines, got %v", data["recurrence"])
				}
				if rec[0] != "RRULE:FREQ=WEEKLY;BYDAY=MO" || rec[1] != "EXDATE;TZID=America/Los_Angeles:20261228T090000" {
					t.Errorf("unexpected recurrence lines: %v", rec)
				}
			},
		},
		{
			name: "create opaque event",
			args: map[string]any{
				"summary":      "Busy Block",
				"start_time":   "2026-10-26T11:00:00-07:00",
				"transparency": "opaque",
			},
			validate: func(t *testing.T, fixtures *CalendarTestFixtures, result string) {
				var data map[string]any
				if err := json.Unmarshal([]byte(result), &data); err != nil {
					t.Fatalf("failed to parse response: %v", err)
				}
				if data["transparency"] != "opaque" {
					t.Errorf("expected transparency 'opaque', got %v", data["transparency"])
				}
			},
		},
		{
			name: "omitting recurrence and transparency preserves defaults",
			args: map[string]any{
				"summary":    "Ordinary Event",
				"start_time": "2026-10-26T13:00:00-07:00",
			},
			validate: func(t *testing.T, fixtures *CalendarTestFixtures, result string) {
				var data map[string]any
				if err := json.Unmarshal([]byte(result), &data); err != nil {
					t.Fatalf("failed to parse response: %v", err)
				}
				if _, exists := data["recurrence"]; exists {
					t.Errorf("did not expect recurrence when omitted, got %v", data["recurrence"])
				}
				if _, exists := data["transparency"]; exists {
					t.Errorf("did not expect transparency when omitted, got %v", data["transparency"])
				}
				eventID := data["id"].(string)
				stored := fixtures.MockService.Events["primary"][eventID]
				if len(stored.Recurrence) != 0 {
					t.Errorf("expected empty stored recurrence, got %v", stored.Recurrence)
				}
				if stored.Transparency != "" {
					t.Errorf("expected empty stored transparency, got %q", stored.Transparency)
				}
			},
		},
		{
			name: "invalid transparency rejected",
			args: map[string]any{
				"summary":      "Bad Transparency",
				"start_time":   "2026-10-26T09:00:00-07:00",
				"transparency": "free",
			},
			wantErr:    true,
			errContain: "transparency: unsupported value",
		},
		{
			name: "non-string transparency rejected",
			args: map[string]any{
				"summary":      "Bad Transparency Type",
				"start_time":   "2026-10-26T09:00:00-07:00",
				"transparency": true,
			},
			wantErr:    true,
			errContain: "transparency: expected a string",
		},
		{
			name: "non-array recurrence rejected",
			args: map[string]any{
				"summary":    "Bad Recurrence Type",
				"start_time": "2026-10-26T09:00:00-07:00",
				"recurrence": "RRULE:FREQ=WEEKLY",
			},
			wantErr:    true,
			errContain: "recurrence: expected an array",
		},
		{
			name: "empty recurrence string element rejected",
			args: map[string]any{
				"summary":    "Empty Recurrence Entry",
				"start_time": "2026-10-26T09:00:00-07:00",
				"recurrence": []any{"RRULE:FREQ=WEEKLY", "   "},
			},
			wantErr:    true,
			errContain: "recurrence line cannot be empty",
		},
		{
			name: "non-string recurrence element rejected",
			args: map[string]any{
				"summary":    "Bad Recurrence Element",
				"start_time": "2026-10-26T09:00:00-07:00",
				"recurrence": []any{42},
			},
			wantErr:    true,
			errContain: "recurrence[0]: expected a non-empty string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewCalendarTestFixtures()
			request := CreateMCPRequest(tt.args)
			result, err := TestableCalendarCreateEvent(context.Background(), request, fixtures.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			content := getCalendarTextContent(result)
			if tt.wantErr {
				if !result.IsError {
					t.Errorf("expected error result, got success: %s", content)
				}
				if tt.errContain != "" && !strings.Contains(content, tt.errContain) {
					t.Errorf("expected error containing %q, got %q", tt.errContain, content)
				}
				return
			}

			if result.IsError {
				t.Fatalf("unexpected error: %s", content)
			}

			if tt.validate != nil {
				tt.validate(t, fixtures, content)
			}
		})
	}
}

func TestCalendarUpdateEventRecurrenceAndTransparency(t *testing.T) {
	t.Run("updates recurrence and transparency when provided", func(t *testing.T) {
		fixtures := NewCalendarTestFixtures()
		request := CreateMCPRequest(map[string]any{
			"event_id":     "event001",
			"recurrence":   []any{"RRULE:FREQ=WEEKLY;BYDAY=TH"},
			"transparency": "transparent",
		})
		result, err := TestableCalendarUpdateEvent(context.Background(), request, fixtures.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Fatalf("unexpected error: %s", getCalendarTextContent(result))
		}

		var data map[string]any
		if err := json.Unmarshal([]byte(getCalendarTextContent(result)), &data); err != nil {
			t.Fatalf("failed to parse response: %v", err)
		}
		if data["transparency"] != "transparent" {
			t.Errorf("expected transparency 'transparent', got %v", data["transparency"])
		}
		stored := fixtures.MockService.Events["primary"]["event001"]
		if !slices.Equal(stored.Recurrence, []string{"RRULE:FREQ=WEEKLY;BYDAY=TH"}) {
			t.Errorf("expected updated recurrence, got %v", stored.Recurrence)
		}
	})

	t.Run("preserves existing recurrence and transparency when omitted", func(t *testing.T) {
		fixtures := NewCalendarTestFixtures()
		fixtures.MockService.Events["primary"]["event001"].Recurrence = []string{"RRULE:FREQ=WEEKLY;BYDAY=MO"}
		fixtures.MockService.Events["primary"]["event001"].Transparency = "transparent"

		request := CreateMCPRequest(map[string]any{
			"event_id": "event001",
			"summary":  "Renamed Event",
		})
		result, err := TestableCalendarUpdateEvent(context.Background(), request, fixtures.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.IsError {
			t.Fatalf("unexpected error: %s", getCalendarTextContent(result))
		}

		stored := fixtures.MockService.Events["primary"]["event001"]
		if !slices.Equal(stored.Recurrence, []string{"RRULE:FREQ=WEEKLY;BYDAY=MO"}) {
			t.Errorf("expected preserved recurrence, got %v", stored.Recurrence)
		}
		if stored.Transparency != "transparent" {
			t.Errorf("expected preserved transparency 'transparent', got %q", stored.Transparency)
		}
	})

	t.Run("invalid transparency fails without mutating event", func(t *testing.T) {
		fixtures := NewCalendarTestFixtures()
		fixtures.MockService.Events["primary"]["event001"].Transparency = "opaque"

		request := CreateMCPRequest(map[string]any{
			"event_id":     "event001",
			"transparency": "busy",
		})
		result, err := TestableCalendarUpdateEvent(context.Background(), request, fixtures.Deps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.IsError {
			t.Fatal("expected error for invalid transparency")
		}
		if got := fixtures.MockService.Events["primary"]["event001"].Transparency; got != "opaque" {
			t.Errorf("expected transparency unchanged, got %q", got)
		}
	})
}

// ============================================================================
// End-to-end mock round-trip test for #300
// ============================================================================

func TestSecondaryCalendarRecurringFreeEventRoundTrip(t *testing.T) {
	ctx := context.Background()
	fixtures := NewCalendarTestFixtures()

	// 1. Create a secondary calendar.
	createCalReq := CreateMCPRequest(map[string]any{
		"summary":     "Community Reference Schedule",
		"description": "Opt-in weekly community schedule",
		"time_zone":   "America/Los_Angeles",
	})
	createCalRes, err := TestableCalendarCreateCalendar(ctx, createCalReq, fixtures.Deps)
	if err != nil {
		t.Fatalf("create calendar failed: %v", err)
	}
	if createCalRes.IsError {
		t.Fatalf("create calendar returned tool error: %s", getCalendarTextContent(createCalRes))
	}

	var calData map[string]any
	if err := json.Unmarshal([]byte(getCalendarTextContent(createCalRes)), &calData); err != nil {
		t.Fatalf("failed to parse create calendar output: %v", err)
	}
	secondaryCalID, _ := calData["id"].(string)
	if secondaryCalID == "" || secondaryCalID == "primary" {
		t.Fatalf("expected distinct secondary calendar ID, got %q", secondaryCalID)
	}

	// 2. Verify the secondary calendar appears in calendar_list_calendars.
	listCalRes, err := TestableCalendarListCalendars(ctx, CreateMCPRequest(map[string]any{}), fixtures.Deps)
	if err != nil {
		t.Fatalf("list calendars failed: %v", err)
	}
	if listCalRes.IsError {
		t.Fatalf("list calendars returned tool error: %s", getCalendarTextContent(listCalRes))
	}

	var listCalData map[string]any
	if err := json.Unmarshal([]byte(getCalendarTextContent(listCalRes)), &listCalData); err != nil {
		t.Fatalf("failed to parse list calendars output: %v", err)
	}
	cals, _ := listCalData["calendars"].([]any)
	foundCal := false
	for _, rawCal := range cals {
		entry := rawCal.(map[string]any)
		if entry["id"] == secondaryCalID {
			foundCal = true
			if entry["summary"] != "Community Reference Schedule" {
				t.Errorf("listed summary mismatch: %v", entry["summary"])
			}
			if entry["description"] != "Opt-in weekly community schedule" {
				t.Errorf("listed description mismatch: %v", entry["description"])
			}
			if entry["timezone"] != "America/Los_Angeles" {
				t.Errorf("listed timezone mismatch: %v", entry["timezone"])
			}
			if entry["primary"] != false {
				t.Errorf("expected primary=false for secondary calendar, got %v", entry["primary"])
			}
		}
	}
	if !foundCal {
		t.Fatalf("created secondary calendar %q not found in calendar_list_calendars", secondaryCalID)
	}

	// 3. Create a weekly recurring Free event spanning the 2026-11-01 DST fallback
	//    with a holiday EXDATE exclusion on the target secondary calendar.
	wantRecurrence := []string{
		"RRULE:FREQ=WEEKLY;BYDAY=MO;COUNT=8",
		"EXDATE;TZID=America/Los_Angeles:20261123T090000",
	}
	createEventReq := CreateMCPRequest(map[string]any{
		"calendar_id":  secondaryCalID,
		"summary":      "Monday Community Hour",
		"description":  "Informational weekly session",
		"start_time":   "2026-10-26T09:00:00-07:00",
		"end_time":     "2026-10-26T10:00:00-07:00",
		"timezone":     "America/Los_Angeles",
		"recurrence":   []any{wantRecurrence[0], wantRecurrence[1]},
		"transparency": "transparent",
	})
	createEventRes, err := TestableCalendarCreateEvent(ctx, createEventReq, fixtures.Deps)
	if err != nil {
		t.Fatalf("create event failed: %v", err)
	}
	if createEventRes.IsError {
		t.Fatalf("create event returned tool error: %s", getCalendarTextContent(createEventRes))
	}

	var createdEventData map[string]any
	if err := json.Unmarshal([]byte(getCalendarTextContent(createEventRes)), &createdEventData); err != nil {
		t.Fatalf("failed to parse create event output: %v", err)
	}
	eventID, _ := createdEventData["id"].(string)
	if eventID == "" {
		t.Fatal("expected created event id")
	}
	if createdEventData["calendar_id"] != secondaryCalID {
		t.Errorf("expected calendar_id %q, got %v", secondaryCalID, createdEventData["calendar_id"])
	}

	// 4. Read back via calendar_get_event and verify calendar_id, recurrence, and transparency.
	getEventReq := CreateMCPRequest(map[string]any{
		"calendar_id": secondaryCalID,
		"event_id":    eventID,
	})
	getEventRes, err := TestableCalendarGetEvent(ctx, getEventReq, fixtures.Deps)
	if err != nil {
		t.Fatalf("get event failed: %v", err)
	}
	if getEventRes.IsError {
		t.Fatalf("get event returned tool error: %s", getCalendarTextContent(getEventRes))
	}

	var gotEvent map[string]any
	if err := json.Unmarshal([]byte(getCalendarTextContent(getEventRes)), &gotEvent); err != nil {
		t.Fatalf("failed to parse get event output: %v", err)
	}
	if gotEvent["calendar_id"] != secondaryCalID {
		t.Errorf("get event calendar_id = %v, want %q", gotEvent["calendar_id"], secondaryCalID)
	}
	if gotEvent["transparency"] != "transparent" {
		t.Errorf("get event transparency = %v, want 'transparent'", gotEvent["transparency"])
	}
	gotRec, ok := gotEvent["recurrence"].([]any)
	if !ok || len(gotRec) != 2 {
		t.Fatalf("get event recurrence = %v, want 2 entries", gotEvent["recurrence"])
	}
	if gotRec[0] != wantRecurrence[0] || gotRec[1] != wantRecurrence[1] {
		t.Errorf("get event recurrence = %v, want %v", gotRec, wantRecurrence)
	}

	// 5. Read back via calendar_list_events on the secondary calendar and confirm
	//    the event is on secondaryCalID (not primary) with recurrence & transparency.
	listEventsReq := CreateMCPRequest(map[string]any{
		"calendar_id": secondaryCalID,
		"time_min":    "2026-10-01T00:00:00Z",
	})
	listEventsRes, err := TestableCalendarListEvents(ctx, listEventsReq, fixtures.Deps)
	if err != nil {
		t.Fatalf("list events failed: %v", err)
	}
	if listEventsRes.IsError {
		t.Fatalf("list events returned tool error: %s", getCalendarTextContent(listEventsRes))
	}

	var listEventsData map[string]any
	if err := json.Unmarshal([]byte(getCalendarTextContent(listEventsRes)), &listEventsData); err != nil {
		t.Fatalf("failed to parse list events output: %v", err)
	}
	if listEventsData["calendar_id"] != secondaryCalID {
		t.Errorf("list events calendar_id = %v, want %q", listEventsData["calendar_id"], secondaryCalID)
	}
	events, _ := listEventsData["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("expected 1 event on secondary calendar, got %d", len(events))
	}
	listed := events[0].(map[string]any)
	if listed["id"] != eventID {
		t.Errorf("listed event id = %v, want %q", listed["id"], eventID)
	}
	if listed["transparency"] != "transparent" {
		t.Errorf("listed transparency = %v, want 'transparent'", listed["transparency"])
	}
	listedRec, _ := listed["recurrence"].([]any)
	if len(listedRec) != 2 || listedRec[0] != wantRecurrence[0] || listedRec[1] != wantRecurrence[1] {
		t.Errorf("listed recurrence = %v, want %v", listedRec, wantRecurrence)
	}
	if _, leakedToPrimary := fixtures.MockService.Events["primary"][eventID]; leakedToPrimary {
		t.Errorf("event %q leaked into primary calendar", eventID)
	}

	// 6. Verify ordinary event without recurrence/transparency on the same calendar omits both.
	plainReq := CreateMCPRequest(map[string]any{
		"calendar_id": secondaryCalID,
		"summary":     "One-Off Busy Event",
		"start_time":  "2026-11-02T14:00:00-08:00",
	})
	plainRes, err := TestableCalendarCreateEvent(ctx, plainReq, fixtures.Deps)
	if err != nil {
		t.Fatalf("create plain event failed: %v", err)
	}
	if plainRes.IsError {
		t.Fatalf("create plain event returned tool error: %s", getCalendarTextContent(plainRes))
	}
	var plainCreated map[string]any
	if err := json.Unmarshal([]byte(getCalendarTextContent(plainRes)), &plainCreated); err != nil {
		t.Fatalf("failed to parse plain event output: %v", err)
	}
	plainGetRes, err := TestableCalendarGetEvent(ctx, CreateMCPRequest(map[string]any{
		"calendar_id": secondaryCalID,
		"event_id":    plainCreated["id"],
	}), fixtures.Deps)
	if err != nil {
		t.Fatalf("get plain event failed: %v", err)
	}
	var plainGot map[string]any
	if err := json.Unmarshal([]byte(getCalendarTextContent(plainGetRes)), &plainGot); err != nil {
		t.Fatalf("failed to parse get plain event output: %v", err)
	}
	if _, hasRec := plainGot["recurrence"]; hasRec {
		t.Errorf("expected no recurrence on plain event, got %v", plainGot["recurrence"])
	}
	if _, hasTrans := plainGot["transparency"]; hasTrans {
		t.Errorf("expected no transparency on plain event, got %v", plainGot["transparency"])
	}
}

func TestCalendarRegisteredToolSchemas(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.1.0"}, nil)
	RegisterTools(s)

	tools, err := common.ListServerTools(t.Context(), s)
	if err != nil {
		t.Fatalf("list server tools: %v", err)
	}

	byName := make(map[string]*mcp.Tool, len(tools))
	for _, tool := range tools {
		byName[tool.Name] = tool
	}

	createCal, ok := byName["calendar_create_calendar"]
	if !ok {
		t.Fatal("calendar_create_calendar tool not registered")
	}
	calProps := common.SchemaProperties(createCal.InputSchema)
	for _, prop := range []string{"summary", "description", "time_zone", "account"} {
		if _, exists := calProps[prop]; !exists {
			t.Errorf("calendar_create_calendar missing property %q", prop)
		}
	}
	if req := common.SchemaRequired(createCal.InputSchema); !slices.Equal(req, []string{"summary"}) {
		t.Errorf("calendar_create_calendar required = %v, want [summary]", req)
	}

	createEvent, ok := byName["calendar_create_event"]
	if !ok {
		t.Fatal("calendar_create_event tool not registered")
	}
	eventProps := common.SchemaProperties(createEvent.InputSchema)
	recProp, ok := eventProps["recurrence"].(map[string]any)
	if !ok || recProp["type"] != "array" {
		t.Errorf("calendar_create_event recurrence schema = %v, want array", eventProps["recurrence"])
	}
	transProp, ok := eventProps["transparency"].(map[string]any)
	if !ok || transProp["type"] != "string" {
		t.Errorf("calendar_create_event transparency schema = %v, want string", eventProps["transparency"])
	}
}
