package gmail

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestGmailGetThreads_MixedSizesPreserveOrder(t *testing.T) {
	fixtures := NewGmailTestFixtures()

	single := newTestMessage("only", "thread-single", "Hello", "a@example.com", "me@example.com", "Just one", []string{"INBOX"})
	first := newTestMessage("m1", "thread-multi", "Original", "a@example.com", "me@example.com", "First body", []string{"INBOX"})
	second := newTestMessage("m2", "thread-multi", "Re: Original", "me@example.com", "a@example.com", "Second body", []string{"SENT"})
	third := newTestMessage("m3", "thread-multi", "Re: Original", "a@example.com", "me@example.com", "Third body", []string{"INBOX"})
	fixtures.MockService.AddThread(newTestThread("thread-multi", []*gmail.Message{first, second, third}))
	fixtures.MockService.AddThread(newTestThread("thread-single", []*gmail.Message{single}))

	// Request the multi-message thread first so a completion-order bug cannot
	// hide behind insertion order of the mock map.
	response := callGetThreads(t, fixtures, map[string]any{
		"thread_ids": []any{"thread-multi", "thread-single"},
		"account":    "personal",
	})

	threads := responseThreads(t, response)
	if len(threads) != 2 {
		t.Fatalf("expected 2 threads, got %d", len(threads))
	}
	assertCount(t, response["count"], 2)
	if _, ok := response["errors"]; ok {
		t.Fatalf("expected no errors, got %#v", response["errors"])
	}

	if threads[0]["thread_id"] != "thread-multi" || threads[1]["thread_id"] != "thread-single" {
		t.Fatalf("thread order = [%v %v], want [thread-multi thread-single]", threads[0]["thread_id"], threads[1]["thread_id"])
	}
	assertCount(t, threads[0]["count"], 3)
	assertCount(t, threads[1]["count"], 1)

	multiIDs := messageIDs(t, threads[0])
	if strings.Join(multiIDs, ",") != "m1,m2,m3" {
		t.Fatalf("multi-message order = %v, want [m1 m2 m3]", multiIDs)
	}
	singleIDs := messageIDs(t, threads[1])
	if len(singleIDs) != 1 || singleIDs[0] != "only" {
		t.Fatalf("single-message thread = %v, want [only]", singleIDs)
	}

	for _, call := range fixtures.MockService.MethodCalls {
		if call.Method == "GetThread" && call.Args[1] != "full" {
			t.Errorf("GetThread format = %v, want full", call.Args[1])
		}
	}
}

func TestGmailGetThreads_HeadersSummaryOmitsPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	msg := newTestMessageWithNoisyHeaders("msg1", "thread-headers")
	fixtures.MockService.AddThread(newTestThread("thread-headers", []*gmail.Message{msg}))

	for _, headers := range []any{nil, "summary"} {
		args := map[string]any{"thread_ids": []any{"thread-headers"}}
		if headers != nil {
			args["headers"] = headers
		}
		response := callGetThreads(t, fixtures, args)
		threads := responseThreads(t, response)
		messages := threadMessages(t, threads[0])
		if _, ok := messages[0]["payload_headers"]; ok {
			t.Errorf("headers=%v: payload_headers should be absent", headers)
		}
		curated, ok := messages[0]["headers"].(map[string]any)
		if !ok {
			t.Fatalf("headers=%v: expected curated headers map", headers)
		}
		if curated["subject"] != "Important Email" {
			t.Errorf("headers=%v: subject = %v", headers, curated["subject"])
		}
	}
}

func TestGmailGetThreads_HeadersRawIncludesPayloadHeaders(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	first := newTestMessageWithNoisyHeaders("msg1", "thread-raw")
	second := newTestMessageWithNoisyHeaders("msg2", "thread-raw")
	fixtures.MockService.AddThread(newTestThread("thread-raw", []*gmail.Message{first, second}))

	response := callGetThreads(t, fixtures, map[string]any{
		"thread_ids": []any{"thread-raw"},
		"headers":    "raw",
	})
	threads := responseThreads(t, response)
	messages := threadMessages(t, threads[0])
	if len(messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(messages))
	}
	for i, message := range messages {
		payloadHeaders, ok := message["payload_headers"].([]any)
		if !ok {
			t.Fatalf("message %d: expected payload_headers array", i)
		}
		var received []string
		for _, rawHeader := range payloadHeaders {
			header, ok := rawHeader.(map[string]any)
			if !ok {
				t.Fatalf("payload header type %T", rawHeader)
			}
			if header["name"] == "Received" {
				received = append(received, fmt.Sprint(header["value"]))
			}
		}
		if len(received) != 2 || received[0] != "from first.example.com" || received[1] != "from second.example.com" {
			t.Errorf("message %d Received order = %v", i, received)
		}
		if _, ok := message["headers"].(map[string]any); !ok {
			t.Errorf("message %d: raw mode should still include the curated headers map", i)
		}
	}
}

func TestGmailGetThreads_PartialErrorsKeepSuccesses(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	okMsg := newTestMessage("m1", "thread-ok", "Subject", "a@example.com", "me@example.com", "Body", []string{"INBOX"})
	later := newTestMessage("m2", "thread-later", "Later", "b@example.com", "me@example.com", "Later body", []string{"INBOX"})
	fixtures.MockService.AddThread(newTestThread("thread-ok", []*gmail.Message{okMsg}))
	fixtures.MockService.AddThread(newTestThread("thread-later", []*gmail.Message{later}))

	response := callGetThreads(t, fixtures, map[string]any{
		"thread_ids": []any{"thread-ok", "missing-thread", "thread-later"},
	})

	threads := responseThreads(t, response)
	if len(threads) != 2 {
		t.Fatalf("expected 2 successful threads, got %#v", response["threads"])
	}
	if threads[0]["thread_id"] != "thread-ok" || threads[1]["thread_id"] != "thread-later" {
		t.Fatalf("successful order = [%v %v]", threads[0]["thread_id"], threads[1]["thread_id"])
	}
	if ids := messageIDs(t, threads[0]); len(ids) != 1 || ids[0] != "m1" {
		t.Fatalf("first success messages = %v", ids)
	}
	assertCount(t, response["count"], 2)

	failures := responseErrors(t, response)
	if len(failures) != 1 {
		t.Fatalf("expected 1 error, got %#v", response["errors"])
	}
	if failures[0]["thread_id"] != "missing-thread" {
		t.Errorf("error thread_id = %v", failures[0]["thread_id"])
	}
	errText := fmt.Sprint(failures[0]["error"])
	if !strings.Contains(errText, "missing-thread") {
		t.Errorf("error %q should identify the thread", errText)
	}
}

func TestGmailGetThreads_AllFailuresStillReturnErrors(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	response := callGetThreads(t, fixtures, map[string]any{
		"thread_ids": []any{"gone-a", "gone-b"},
	})
	threads := responseThreads(t, response)
	if len(threads) != 0 {
		t.Fatalf("expected no threads, got %#v", response["threads"])
	}
	assertCount(t, response["count"], 0)
	failures := responseErrors(t, response)
	if len(failures) != 2 || failures[0]["thread_id"] != "gone-a" || failures[1]["thread_id"] != "gone-b" {
		t.Fatalf("errors = %#v", response["errors"])
	}
}

func TestGmailGetThreads_DedupesPreservingFirstSeenOrder(t *testing.T) {
	fixtures := NewGmailTestFixtures()
	fixtures.MockService.AddThread(newTestThread("t-b", []*gmail.Message{
		newTestMessage("b", "t-b", "B", "a@example.com", "me@example.com", "b", []string{"INBOX"}),
	}))
	fixtures.MockService.AddThread(newTestThread("t-a", []*gmail.Message{
		newTestMessage("a", "t-a", "A", "a@example.com", "me@example.com", "a", []string{"INBOX"}),
	}))

	response := callGetThreads(t, fixtures, map[string]any{
		"thread_ids": []any{" t-b ", "t-a", "t-b", "t-a"},
	})
	threads := responseThreads(t, response)
	if len(threads) != 2 || threads[0]["thread_id"] != "t-b" || threads[1]["thread_id"] != "t-a" {
		t.Fatalf("deduped order = %#v", threadIDsOf(threads))
	}

	var fetches []string
	for _, call := range fixtures.MockService.MethodCalls {
		if call.Method == "GetThread" {
			fetches = append(fetches, fmt.Sprint(call.Args[0]))
		}
	}
	// Fetch order follows whichever worker runs first. Dedup is the set of
	// IDs, each fetched once. Result order is asserted above.
	slices.Sort(fetches)
	if !slices.Equal(fetches, []string{"t-a", "t-b"}) {
		t.Fatalf("GetThread calls = %v, want each of [t-a t-b] once", fetches)
	}
}

func TestGmailGetThreads_RejectsEmptyTooManyAndBadIDs(t *testing.T) {
	over := make([]any, common.GmailMaxBatchMessages+1)
	for i := range over {
		over[i] = fmt.Sprintf("t%d", i)
	}
	atLimit := make([]any, common.GmailMaxBatchMessages)
	for i := range atLimit {
		atLimit[i] = fmt.Sprintf("limit-%02d", i)
	}

	tests := []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{name: "missing", args: map[string]any{}, wantErr: "thread_ids"},
		{name: "wrong type", args: map[string]any{"thread_ids": "thread-1"}, wantErr: "thread_ids"},
		{name: "empty", args: map[string]any{"thread_ids": []any{}}, wantErr: "thread_ids"},
		{name: "too many", args: map[string]any{"thread_ids": over}, wantErr: "25"},
		{name: "non-string", args: map[string]any{"thread_ids": []any{"thread-1", 7}}, wantErr: "thread_ids[1]"},
		{name: "blank", args: map[string]any{"thread_ids": []any{"thread-1", "  "}}, wantErr: "thread_ids[1]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewGmailTestFixtures()
			fixtures.MockService.AddThread(newTestThread("thread-1", nil))
			result, err := TestableGmailGetThreads(t.Context(), makeRequest(tt.args), fixtures.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			text := toolErrorText(t, result)
			if !strings.Contains(text, tt.wantErr) {
				t.Errorf("error %q does not contain %q", text, tt.wantErr)
			}
			if fixtures.MockService.WasMethodCalled("GetThread") {
				t.Error("GetThread should not be called for invalid thread_ids")
			}
		})
	}

	t.Run("max boundary", func(t *testing.T) {
		fixtures := NewGmailTestFixtures()
		for _, id := range atLimit {
			fixtures.MockService.AddThread(&gmail.Thread{Id: id.(string)})
		}
		response := callGetThreads(t, fixtures, map[string]any{"thread_ids": atLimit})
		threads := responseThreads(t, response)
		if len(threads) != common.GmailMaxBatchMessages {
			t.Fatalf("got %d threads, want %d", len(threads), common.GmailMaxBatchMessages)
		}
		last := fmt.Sprintf("limit-%02d", common.GmailMaxBatchMessages-1)
		if threads[0]["thread_id"] != "limit-00" || threads[len(threads)-1]["thread_id"] != last {
			t.Fatalf("boundary order = [%v ... %v]", threads[0]["thread_id"], threads[len(threads)-1]["thread_id"])
		}
	})
}

func TestGmailGetThreads_RejectsInvalidEnums(t *testing.T) {
	tests := []struct {
		name string
		args map[string]any
		want []string
	}{
		{name: "format", args: map[string]any{"format": "raw"}, want: []string{"raw", "full", "metadata", "minimal"}},
		{name: "format type", args: map[string]any{"format": 1}, want: []string{"format", "float64"}},
		{name: "headers", args: map[string]any{"headers": "rawish"}, want: []string{"rawish", "summary", "raw"}},
		{name: "headers type", args: map[string]any{"headers": true}, want: []string{"headers", "bool"}},
		{name: "body_format", args: map[string]any{"body_format": "plain"}, want: []string{"plain", "text", "html", "full"}},
		{name: "body_format type", args: map[string]any{"body_format": 1.5}, want: []string{"body_format", "float64"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewGmailTestFixtures()
			fixtures.MockService.AddThread(newTestThread("thread-1", []*gmail.Message{
				newTestMessage("m1", "thread-1", "S", "a@example.com", "me@example.com", "B", nil),
			}))
			args := map[string]any{"thread_ids": []any{"thread-1"}}
			for key, value := range tt.args {
				args[key] = value
			}
			result, err := TestableGmailGetThreads(t.Context(), makeRequest(args), fixtures.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			text := toolErrorText(t, result)
			for _, substring := range tt.want {
				if !strings.Contains(text, substring) {
					t.Errorf("error %q does not contain %q", text, substring)
				}
			}
			if fixtures.MockService.WasMethodCalled("GetThread") {
				t.Error("GetThread should not be called for an invalid enum")
			}
		})
	}

	t.Run("metadata format is forwarded", func(t *testing.T) {
		fixtures := NewGmailTestFixtures()
		fixtures.MockService.AddThread(newTestThread("thread-1", []*gmail.Message{
			newTestMessage("m1", "thread-1", "S", "a@example.com", "me@example.com", "B", nil),
		}))
		callGetThreads(t, fixtures, map[string]any{
			"thread_ids": []any{"thread-1"},
			"format":     "metadata",
		})
		var saw bool
		for _, call := range fixtures.MockService.MethodCalls {
			if call.Method == "GetThread" {
				saw = true
				if call.Args[1] != "metadata" {
					t.Fatalf("format arg = %v, want metadata", call.Args[1])
				}
			}
		}
		if !saw {
			t.Fatal("expected GetThread")
		}
	})
}

func TestGmailGetThreads_BoundedConcurrencyPreservesOrder(t *testing.T) {
	const n = 8
	if n <= gmailThreadFetchConcurrency {
		t.Fatal("test needs more threads than the worker cap")
	}

	fixtures := NewGmailTestFixtures()
	ids := make([]any, n)
	for i := range n {
		id := fmt.Sprintf("wave-%d", i)
		ids[i] = id
		fixtures.MockService.AddThread(newTestThread(id, []*gmail.Message{
			newTestMessage("m-"+id, id, "S", "a@example.com", "me@example.com", "B", nil),
		}))
	}

	entered := make(chan string, n)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()

	fixtures.MockService.BeforeGetThread = func(threadID string) {
		entered <- threadID
		<-release
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	type outcome struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := TestableGmailGetThreads(ctx, makeRequest(map[string]any{"thread_ids": ids}), fixtures.Deps)
		done <- outcome{result: result, err: err}
	}()

	for range gmailThreadFetchConcurrency {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("timed out waiting for the worker cap to fill")
		}
	}
	time.Sleep(50 * time.Millisecond)
	select {
	case extra := <-entered:
		t.Fatalf("more than %d GetThread calls in flight; extra %s", gmailThreadFetchConcurrency, extra)
	default:
	}
	releaseAll()

	var got outcome
	select {
	case got = <-done:
	case <-ctx.Done():
		t.Fatal("timed out waiting for gmail_get_threads")
	}
	if got.err != nil {
		t.Fatalf("unexpected error: %v", got.err)
	}
	if got.result == nil || got.result.IsError {
		t.Fatalf("tool error: %v", got.result)
	}
	response := decodeToolJSON(t, got.result)
	threads := responseThreads(t, response)
	gotIDs := threadIDsOf(threads)
	want := make([]string, n)
	for i := range want {
		want[i] = fmt.Sprintf("wave-%d", i)
	}
	if strings.Join(gotIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", gotIDs, want)
	}
}

func callGetThreads(t *testing.T, fixtures *GmailTestFixtures, args map[string]any) map[string]any {
	t.Helper()
	result, err := TestableGmailGetThreads(t.Context(), makeRequest(args), fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.IsError {
		t.Fatalf("expected success, got error: %v", result.Content)
	}
	return extractResponse(t, result)
}

func toolErrorText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if result == nil {
		t.Fatal("nil result")
	}
	if !result.IsError {
		t.Fatalf("expected tool error, got: %v", result.Content)
	}
	return common.ResultText(result)
}

func decodeToolJSON(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("result has no content")
	}
	textContent, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", result.Content[0])
	}
	var response map[string]any
	if err := json.Unmarshal([]byte(textContent.Text), &response); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}
	return response
}

func responseThreads(t *testing.T, response map[string]any) []map[string]any {
	t.Helper()
	raw, ok := response["threads"].([]any)
	if !ok {
		t.Fatalf("expected threads array, got %T (%v)", response["threads"], response["threads"])
	}
	threads := make([]map[string]any, len(raw))
	for i, item := range raw {
		thread, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("thread %d: got %T", i, item)
		}
		threads[i] = thread
	}
	return threads
}

func responseErrors(t *testing.T, response map[string]any) []map[string]any {
	t.Helper()
	raw, ok := response["errors"].([]any)
	if !ok {
		t.Fatalf("expected errors array, got %T (%v)", response["errors"], response["errors"])
	}
	failures := make([]map[string]any, len(raw))
	for i, item := range raw {
		failure, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("error %d: got %T", i, item)
		}
		failures[i] = failure
	}
	return failures
}

func threadMessages(t *testing.T, thread map[string]any) []map[string]any {
	t.Helper()
	raw, ok := thread["messages"].([]any)
	if !ok {
		t.Fatalf("expected messages array, got %T", thread["messages"])
	}
	messages := make([]map[string]any, len(raw))
	for i, item := range raw {
		message, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("message %d: got %T", i, item)
		}
		messages[i] = message
	}
	return messages
}

func messageIDs(t *testing.T, thread map[string]any) []string {
	t.Helper()
	messages := threadMessages(t, thread)
	ids := make([]string, len(messages))
	for i, message := range messages {
		id, _ := message["id"].(string)
		ids[i] = id
	}
	return ids
}

func threadIDsOf(threads []map[string]any) []string {
	ids := make([]string, len(threads))
	for i, thread := range threads {
		ids[i], _ = thread["thread_id"].(string)
	}
	return ids
}

func assertCount(t *testing.T, got any, want int) {
	t.Helper()
	num, ok := got.(float64)
	if !ok || int(num) != want {
		t.Fatalf("count = %v (%T), want %d", got, got, want)
	}
}
