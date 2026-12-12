package gmail

import (
	"bytes"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"
)

func seedLabelResolutionFixtures(m *MockGmailService) {
	m.Labels["Label_42"] = &gmail.Label{Id: "Label_42", Name: "Sales Pitch", Type: "user"}
	m.Labels["Label_7"] = &gmail.Label{Id: "Label_7", Name: "Archive Later", Type: "user"}
	m.Labels["Label_2"] = &gmail.Label{Id: "Label_2", Name: "Dup", Type: "user"}
	m.Labels["Label_3"] = &gmail.Label{Id: "Label_3", Name: "Dup", Type: "user"}
	m.Labels["INBOX"] = &gmail.Label{Id: "INBOX", Name: "INBOX", Type: "system"}
	m.Labels["STARRED"] = &gmail.Label{Id: "STARRED", Name: "STARRED", Type: "system"}
}

func countMethodCalls(m *MockGmailService, method string) int {
	count := 0
	for _, call := range m.MethodCalls {
		if call.Method == method {
			count++
		}
	}
	return count
}

func TestLabelResolution_ModifyToolsResolveNamesAndPassIDs(t *testing.T) {
	tools := []struct {
		name      string
		apiMethod string
		call      func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error)
		verify    func(t *testing.T, fx *GmailTestFixtures)
	}{
		{
			name:      "gmail_modify_message",
			apiMethod: "ModifyMessage",
			call: func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
				return TestableGmailModifyMessage(context.Background(), makeRequest(map[string]any{
					"message_id":    "m1",
					"add_labels":    add,
					"remove_labels": remove,
				}), fx.Deps)
			},
			verify: func(t *testing.T, fx *GmailTestFixtures) {
				t.Helper()
				got := fx.MockService.Messages["m1"].LabelIds
				if !slices.Contains(got, "Label_42") || !slices.Contains(got, "STARRED") {
					t.Errorf("expected Label_42 and STARRED to be added, got %v", got)
				}
				if slices.Contains(got, "Label_7") || slices.Contains(got, "INBOX") {
					t.Errorf("expected Label_7 and INBOX to be removed, got %v", got)
				}
			},
		},
		{
			name:      "gmail_modify_thread",
			apiMethod: "ModifyThread",
			call: func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
				return TestableGmailModifyThread(context.Background(), makeRequest(map[string]any{
					"thread_id":     "t1",
					"add_labels":    add,
					"remove_labels": remove,
				}), fx.Deps)
			},
			verify: func(t *testing.T, fx *GmailTestFixtures) {
				t.Helper()
				got := fx.MockService.Threads["t1"].Messages[0].LabelIds
				if !slices.Contains(got, "Label_42") || !slices.Contains(got, "STARRED") {
					t.Errorf("expected Label_42 and STARRED to be added, got %v", got)
				}
				if slices.Contains(got, "Label_7") || slices.Contains(got, "INBOX") {
					t.Errorf("expected Label_7 and INBOX to be removed, got %v", got)
				}
			},
		},
		{
			name:      "gmail_batch_modify",
			apiMethod: "BatchModifyMessages",
			call: func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
				return TestableGmailBatchModify(context.Background(), makeRequest(map[string]any{
					"message_ids":   []any{"m1", "m2"},
					"add_labels":    add,
					"remove_labels": remove,
				}), fx.Deps)
			},
			verify: func(t *testing.T, fx *GmailTestFixtures) {
				t.Helper()
				for _, id := range []string{"m1", "m2"} {
					got := fx.MockService.Messages[id].LabelIds
					if !slices.Contains(got, "Label_42") || !slices.Contains(got, "STARRED") {
						t.Errorf("%s: expected Label_42 and STARRED to be added, got %v", id, got)
					}
					if slices.Contains(got, "Label_7") || slices.Contains(got, "INBOX") {
						t.Errorf("%s: expected Label_7 and INBOX to be removed, got %v", id, got)
					}
				}
			},
		},
	}

	for _, tool := range tools {
		t.Run(tool.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			seedLabelResolutionFixtures(fx.MockService)
			m1 := newTestMessage("m1", "t1", "Subject 1", "alice@example.com", "bob@example.com", "Body 1", []string{"INBOX", "Label_7"})
			m2 := newTestMessage("m2", "t2", "Subject 2", "alice@example.com", "bob@example.com", "Body 2", []string{"INBOX", "Label_7"})
			fx.MockService.AddMessage(m1)
			fx.MockService.AddMessage(m2)
			fx.MockService.AddThread(&gmail.Thread{Id: "t1", Messages: []*gmail.Message{m1}})

			var logBuf bytes.Buffer
			origOut := log.Writer()
			log.SetOutput(&logBuf)
			t.Cleanup(func() { log.SetOutput(origOut) })

			res, err := tool.call(fx, []any{"Sales Pitch", "Label_42", "STARRED"}, []any{"Archive Later", "INBOX"})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.IsError {
				t.Fatalf("expected success, got: %s", toolResultText(res))
			}

			if gotCalls := countMethodCalls(fx.MockService, "ListLabels"); gotCalls != 1 {
				t.Errorf("ListLabels calls = %d, want 1", gotCalls)
			}
			if !fx.MockService.WasMethodCalled(tool.apiMethod) {
				t.Errorf("expected %s to be called", tool.apiMethod)
			}
			tool.verify(t, fx)

			logged := logBuf.String()
			if !strings.Contains(logged, `"Sales Pitch"`) || !strings.Contains(logged, `"Label_42"`) {
				t.Errorf("expected resolution log for Sales Pitch -> Label_42, got: %s", logged)
			}
			if !strings.Contains(logged, `"Archive Later"`) || !strings.Contains(logged, `"Label_7"`) {
				t.Errorf("expected resolution log for Archive Later -> Label_7, got: %s", logged)
			}
		})
	}
}

func TestLabelResolution_ModifyToolsRefuseUnknownAndAmbiguousBeforeWrite(t *testing.T) {
	tools := []struct {
		name      string
		apiMethod string
		call      func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error)
	}{
		{
			name:      "gmail_modify_message",
			apiMethod: "ModifyMessage",
			call: func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
				return TestableGmailModifyMessage(context.Background(), makeRequest(map[string]any{
					"message_id":    "m1",
					"add_labels":    add,
					"remove_labels": remove,
				}), fx.Deps)
			},
		},
		{
			name:      "gmail_modify_thread",
			apiMethod: "ModifyThread",
			call: func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
				return TestableGmailModifyThread(context.Background(), makeRequest(map[string]any{
					"thread_id":     "t1",
					"add_labels":    add,
					"remove_labels": remove,
				}), fx.Deps)
			},
		},
		{
			name:      "gmail_batch_modify",
			apiMethod: "BatchModifyMessages",
			call: func(fx *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
				return TestableGmailBatchModify(context.Background(), makeRequest(map[string]any{
					"message_ids":   []any{"m1"},
					"add_labels":    add,
					"remove_labels": remove,
				}), fx.Deps)
			},
		},
	}

	cases := []struct {
		name    string
		seed    bool
		add     []any
		remove  []any
		listErr error
		wantErr string
	}{
		{
			name:    "unknown add label name",
			seed:    true,
			add:     []any{"Sales Pitch", "NonExistentLabel"},
			wantErr: `unknown label "NonExistentLabel"`,
		},
		{
			name:    "unknown remove label name after valid add label",
			seed:    true,
			add:     []any{"Sales Pitch"},
			remove:  []any{"MissingRemoveLabel"},
			wantErr: `unknown label "MissingRemoveLabel"`,
		},
		{
			name:    "unknown label name when labels list is empty",
			seed:    false,
			add:     []any{"NonExistentLabel"},
			wantErr: `unknown label "NonExistentLabel"`,
		},
		{
			name:    "unknown explicit label ID when labels list is populated",
			seed:    true,
			add:     []any{"Label_999"},
			wantErr: `unknown label "Label_999"`,
		},
		{
			name:    "ambiguous label name",
			seed:    true,
			add:     []any{"Dup"},
			wantErr: `"Dup" is ambiguous`,
		},
		{
			name:    "list labels error",
			seed:    true,
			add:     []any{"Sales Pitch"},
			listErr: errors.New("labels backend down"),
			wantErr: "labels backend down",
		},
	}

	for _, tool := range tools {
		for _, tc := range cases {
			t.Run(tool.name+"/"+tc.name, func(t *testing.T) {
				fx := NewGmailTestFixtures()
				if tc.seed {
					seedLabelResolutionFixtures(fx.MockService)
				}
				fx.MockService.ListLabelsError = tc.listErr
				m1 := newTestMessage("m1", "t1", "Subject", "alice@example.com", "bob@example.com", "Body", []string{"INBOX"})
				fx.MockService.AddMessage(m1)
				fx.MockService.AddThread(&gmail.Thread{Id: "t1", Messages: []*gmail.Message{m1}})

				var logBuf bytes.Buffer
				origOut := log.Writer()
				log.SetOutput(&logBuf)
				t.Cleanup(func() { log.SetOutput(origOut) })

				res, err := tool.call(fx, tc.add, tc.remove)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !res.IsError {
					t.Fatalf("expected error result, got success: %s", toolResultText(res))
				}
				if !strings.Contains(toolResultText(res), tc.wantErr) {
					t.Errorf("error = %q, want substring %q", toolResultText(res), tc.wantErr)
				}
				if fx.MockService.WasMethodCalled(tool.apiMethod) {
					t.Errorf("%s must not be called when label resolution fails", tool.apiMethod)
				}
				if !slices.Equal(fx.MockService.Messages["m1"].LabelIds, []string{"INBOX"}) {
					t.Errorf("message labels mutated on failed call: %v", fx.MockService.Messages["m1"].LabelIds)
				}
				if logBuf.Len() == 0 {
					t.Errorf("expected rejection to be logged")
				}
			})
		}
	}
}

func TestLabelResolution_InvalidTypesAndEmptySkipsListLabels(t *testing.T) {
	fx := NewGmailTestFixtures()
	m1 := newTestMessage("m1", "t1", "Subject", "alice@example.com", "bob@example.com", "Body", []string{"INBOX"})
	fx.MockService.AddMessage(m1)

	// Empty label arrays should not call ListLabels.
	res, err := TestableGmailBatchModify(context.Background(), makeRequest(map[string]any{
		"message_ids":   []any{"m1"},
		"add_labels":    []any{},
		"remove_labels": []any{},
	}), fx.Deps)
	if err != nil || res.IsError {
		t.Fatalf("unexpected error on empty label lists: %v %s", err, toolResultText(res))
	}
	if fx.MockService.WasMethodCalled("ListLabels") {
		t.Error("ListLabels should not be called when add_labels and remove_labels are empty")
	}

	invalidCases := []struct {
		name string
		args map[string]any
		want string
	}{
		{
			name: "non-array add_labels",
			args: map[string]any{"message_ids": []any{"m1"}, "add_labels": "STARRED"},
			want: "add_labels must be an array",
		},
		{
			name: "non-string element",
			args: map[string]any{"message_ids": []any{"m1"}, "add_labels": []any{"STARRED", 42}},
			want: "add_labels[1] must be a string",
		},
		{
			name: "blank string element",
			args: map[string]any{"message_ids": []any{"m1"}, "remove_labels": []any{"   "}},
			want: "remove_labels[0] must not be blank",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			res, err := TestableGmailBatchModify(context.Background(), makeRequest(tc.args), fx.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !res.IsError || !strings.Contains(toolResultText(res), tc.want) {
				t.Fatalf("expected error containing %q, got %s", tc.want, toolResultText(res))
			}
			if fx.MockService.WasMethodCalled("ListLabels") || fx.MockService.WasMethodCalled("BatchModifyMessages") {
				t.Error("no API calls should happen on invalid label argument shapes")
			}
		})
	}
}

func TestLabelResolution_RegisterSchemaDescriptions(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	RegisterTools(s)

	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer cs.Close()

	toolsRes, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}

	wantParams := map[string][]string{
		"gmail_modify_message": {"add_labels", "remove_labels"},
		"gmail_batch_modify":   {"add_labels", "remove_labels"},
		"gmail_modify_thread":  {"add_labels", "remove_labels"},
		"gmail_create_filter":  {"add_label_ids", "remove_label_ids"},
	}

	seen := map[string]bool{}
	for _, tool := range toolsRes.Tools {
		params, ok := wantParams[tool.Name]
		if !ok {
			continue
		}
		seen[tool.Name] = true
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("%s: unexpected InputSchema type %T", tool.Name, tool.InputSchema)
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s: missing properties map", tool.Name)
		}
		for _, p := range params {
			prop, ok := props[p].(map[string]any)
			if !ok {
				t.Fatalf("%s: missing property %s", tool.Name, p)
			}
			desc, _ := prop["description"].(string)
			if !strings.Contains(desc, "exact label name") {
				t.Errorf("%s.%s description %q should mention exact label names", tool.Name, p, desc)
			}
		}
	}

	if len(seen) != len(wantParams) {
		t.Errorf("inspected %d tools, want %d", len(seen), len(wantParams))
	}
}
