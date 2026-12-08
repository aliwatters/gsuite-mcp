package gmail

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"
)

func resultText(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	var sb strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func hasLabel(labels []string, l string) bool { return labelListHas(labels, l) }

func TestSpam_SingleMessageCompat(t *testing.T) {
	f := NewGmailTestFixtures()
	f.MockService.AddMessage(newTestMessage("m1", "t1", "S", "a@example.com", "me@example.com", "B", []string{"INBOX"}))

	res, err := TestableGmailSpam(context.Background(), makeRequest(map[string]any{"message_id": "m1"}), f.Deps)
	if err != nil || res.IsError {
		t.Fatalf("unexpected failure: %v %v", err, res)
	}
	resp := extractResponse(t, res)
	if resp["id"] != "m1" {
		t.Errorf("expected single-message shape with id m1, got %v", resp)
	}
	labels := f.MockService.Messages["m1"].LabelIds
	if !hasLabel(labels, "SPAM") || hasLabel(labels, "INBOX") {
		t.Errorf("labels = %v", labels)
	}
}

func TestSpam_MessageIDsBatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler func(context.Context, *mcp.CallToolRequest, *GmailHandlerDeps) (*mcp.CallToolResult, error)
		start   []string
		add     string
		remove  string
	}{
		{"spam", TestableGmailSpam, []string{"INBOX"}, "SPAM", "INBOX"},
		{"not_spam", TestableGmailNotSpam, []string{"SPAM"}, "INBOX", "SPAM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := NewGmailTestFixtures()
			f.MockService.AddMessage(newTestMessage("m1", "t1", "S", "a@example.com", "me@example.com", "B", tc.start))
			f.MockService.AddMessage(newTestMessage("m2", "t2", "S", "a@example.com", "me@example.com", "B", tc.start))

			res, err := tc.handler(context.Background(), makeRequest(map[string]any{
				"message_ids": []any{"m1", " m2 ", "m1"},
			}), f.Deps)
			if err != nil || res.IsError {
				t.Fatalf("unexpected failure: %v %s", err, resultText(t, res))
			}
			resp := extractResponse(t, res)
			if resp["modified_count"] != float64(2) {
				t.Errorf("expected 2 unique IDs, got %v", resp)
			}
			if !f.MockService.WasMethodCalled("BatchModifyMessages") {
				t.Error("expected BatchModifyMessages")
			}
			for _, id := range []string{"m1", "m2"} {
				l := f.MockService.Messages[id].LabelIds
				if !hasLabel(l, tc.add) || hasLabel(l, tc.remove) {
					t.Errorf("%s labels = %v", id, l)
				}
			}
		})
	}
}

func TestSpam_ThreadIDs(t *testing.T) {
	f := NewGmailTestFixtures()
	f.MockService.Threads["t1"] = &gmail.Thread{Id: "t1", Messages: []*gmail.Message{
		newTestMessage("m1", "t1", "S", "a@example.com", "me@example.com", "B", []string{"INBOX"}),
	}}
	f.MockService.Threads["t2"] = &gmail.Thread{Id: "t2", Messages: []*gmail.Message{
		newTestMessage("m2", "t2", "S", "a@example.com", "me@example.com", "B", []string{"INBOX"}),
	}}

	res, err := TestableGmailSpam(context.Background(), makeRequest(map[string]any{
		"thread_ids": []any{"t1", "t2"},
	}), f.Deps)
	if err != nil || res.IsError {
		t.Fatalf("unexpected failure: %v %s", err, resultText(t, res))
	}
	for _, id := range []string{"t1", "t2"} {
		l := f.MockService.Threads[id].Messages[0].LabelIds
		if !hasLabel(l, "SPAM") || hasLabel(l, "INBOX") {
			t.Errorf("%s labels = %v", id, l)
		}
	}
}

func TestSpam_ThreadIDsPartialFailure(t *testing.T) {
	f := NewGmailTestFixtures()
	f.MockService.Threads["t1"] = &gmail.Thread{Id: "t1", Messages: []*gmail.Message{
		newTestMessage("m1", "t1", "S", "a@example.com", "me@example.com", "B", []string{"SPAM"}),
	}}
	// t-missing does not exist, so its modify fails; t1 must still be processed.
	res, err := TestableGmailNotSpam(context.Background(), makeRequest(map[string]any{
		"thread_ids": []any{"t-missing", "t1"},
	}), f.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected error result for partial failure")
	}
	resp := extractResponse(t, res)
	if resp["failed_count"] != float64(1) || resp["modified_count"] != float64(1) {
		t.Errorf("counts wrong: %v", resp)
	}
	if !strings.Contains(resultText(t, res), "t-missing") || !strings.Contains(resultText(t, res), "thread not found") {
		t.Errorf("failure detail missing: %s", resultText(t, res))
	}
	if l := f.MockService.Threads["t1"].Messages[0].LabelIds; !hasLabel(l, "INBOX") || hasLabel(l, "SPAM") {
		t.Errorf("t1 labels = %v", l)
	}
}

func TestSpam_InvalidSelectors(t *testing.T) {
	cases := map[string]map[string]any{
		"none":              {},
		"empty message_ids": {"message_ids": []any{}},
		"empty thread_ids":  {"thread_ids": []any{}},
		"non-string":        {"message_ids": []any{"m1", 42}},
		"blank":             {"thread_ids": []any{"t1", "   "}},
		"wrong type":        {"message_ids": "m1"},
		"combined":          {"message_id": "m1", "message_ids": []any{"m2"}},
		"combined threads":  {"message_ids": []any{"m2"}, "thread_ids": []any{"t1"}},
		"too many messages": {"message_ids": makeIDs(maxSpamBatchMessageIDs + 1)},
		"too many threads":  {"thread_ids": makeIDs(maxSpamThreadIDs + 1)},
	}
	for name, args := range cases {
		for hname, h := range map[string]func(context.Context, *mcp.CallToolRequest, *GmailHandlerDeps) (*mcp.CallToolResult, error){
			"spam": TestableGmailSpam, "not_spam": TestableGmailNotSpam,
		} {
			t.Run(name+"/"+hname, func(t *testing.T) {
				f := NewGmailTestFixtures()
				res, err := h(context.Background(), makeRequest(args), f.Deps)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !res.IsError {
					t.Fatalf("expected error result")
				}
				for _, m := range []string{"ModifyMessage", "BatchModifyMessages", "ModifyThread"} {
					if f.MockService.WasMethodCalled(m) {
						t.Errorf("%s must not be called on invalid input", m)
					}
				}
			})
		}
	}
}

func makeIDs(n int) []any {
	ids := make([]any, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("id-%d", i)
	}
	return ids
}

func TestSpamToTrashGuard(t *testing.T) {
	variants := []struct {
		name         string
		add, remove  []any
		wantRefusal  bool
		wantAPICalls bool
	}{
		{"upper", []any{"TRASH"}, []any{"SPAM"}, true, false},
		{"lower", []any{"trash"}, []any{"spam"}, true, false},
		{"mixed padded", []any{"STARRED", " Trash "}, []any{"UNREAD", " Spam"}, true, false},
		{"add trash only", []any{"TRASH"}, []any{"INBOX"}, false, true},
		{"remove spam only", []any{"INBOX"}, []any{"SPAM"}, false, true},
	}
	type call func(f *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error)
	tools := map[string]call{
		"modify_message": func(f *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
			return TestableGmailModifyMessage(context.Background(), makeRequest(map[string]any{"message_id": "m1", "add_labels": add, "remove_labels": remove}), f.Deps)
		},
		"modify_thread": func(f *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
			return TestableGmailModifyThread(context.Background(), makeRequest(map[string]any{"thread_id": "t1", "add_labels": add, "remove_labels": remove}), f.Deps)
		},
		"batch_modify": func(f *GmailTestFixtures, add, remove []any) (*mcp.CallToolResult, error) {
			return TestableGmailBatchModify(context.Background(), makeRequest(map[string]any{"message_ids": []any{"m1"}, "add_labels": add, "remove_labels": remove}), f.Deps)
		},
	}
	apiMethod := map[string]string{"modify_message": "ModifyMessage", "modify_thread": "ModifyThread", "batch_modify": "BatchModifyMessages"}

	for tool, run := range tools {
		for _, v := range variants {
			t.Run(tool+"/"+v.name, func(t *testing.T) {
				f := NewGmailTestFixtures()
				m := newTestMessage("m1", "t1", "S", "a@example.com", "me@example.com", "B", []string{"SPAM"})
				f.MockService.AddMessage(m)
				f.MockService.Threads["t1"] = &gmail.Thread{Id: "t1", Messages: []*gmail.Message{m}}

				res, err := run(f, v.add, v.remove)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if v.wantRefusal {
					if !res.IsError || !strings.Contains(resultText(t, res), "gmail_not_spam") || !strings.Contains(resultText(t, res), "gmail_thread_trash") {
						t.Fatalf("expected refusal naming gmail_not_spam and gmail_thread_trash, got %v", resultText(t, res))
					}
				} else if res.IsError {
					t.Fatalf("expected success, got %s", resultText(t, res))
				}
				if f.MockService.WasMethodCalled(apiMethod[tool]) != v.wantAPICalls {
					t.Errorf("API called = %v, want %v", !v.wantAPICalls, v.wantAPICalls)
				}
			})
		}
	}
}
