package gmail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// exportFake wraps MockGmailService with scripted pagination and failure
// injection. All mutable state is guarded so the concurrent fetch stays race-free.
type exportFake struct {
	*MockGmailService

	mu sync.Mutex
	// pages, when non-nil, replaces the mock's list behaviour, keyed by page token.
	pages map[string]*gmail.ListMessagesResponse
	// listErr, when set, is returned by every list call.
	listErr error
	// listTransient is the number of leading list calls that fail with HTTP 503.
	listTransient int
	// getTransient maps message ID to the number of leading raw fetches that fail with HTTP 503.
	getTransient map[string]int
	// onRawGet is called (outside the lock) before each raw fetch.
	onRawGet func(id string)

	listSpamTrash []bool
	rawGets       map[string]int
}

func newExportFake() *exportFake {
	return &exportFake{
		MockGmailService: NewMockGmailService(),
		getTransient:     map[string]int{},
		rawGets:          map[string]int{},
	}
}

func (f *exportFake) deps() *GmailHandlerDeps {
	return common.NewTestFixtures[GmailService](f).Deps
}

func (f *exportFake) ListMessagesForExport(ctx context.Context, query string, includeSpamTrash bool, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error) {
	f.mu.Lock()
	f.listSpamTrash = append(f.listSpamTrash, includeSpamTrash)
	if f.listTransient > 0 {
		f.listTransient--
		f.mu.Unlock()
		return nil, &googleapi.Error{Code: 503, Message: "backend error with secret body"}
	}
	listErr, pages := f.listErr, f.pages
	f.mu.Unlock()
	if listErr != nil {
		return nil, listErr
	}
	if pages != nil {
		resp, ok := pages[pageToken]
		if !ok {
			return nil, &googleapi.Error{Code: 400, Message: "bad token"}
		}
		return resp, nil
	}
	return f.MockGmailService.ListMessagesForExport(ctx, query, includeSpamTrash, maxResults, pageToken)
}

func (f *exportFake) GetMessage(ctx context.Context, messageID, format string) (*gmail.Message, error) {
	if format == "raw" {
		if f.onRawGet != nil {
			f.onRawGet(messageID)
		}
		f.mu.Lock()
		f.rawGets[messageID]++
		if f.getTransient[messageID] > 0 {
			f.getTransient[messageID]--
			f.mu.Unlock()
			return nil, &googleapi.Error{Code: 503, Message: "Subject: confidential raw body"}
		}
		f.mu.Unlock()
	}
	return f.MockGmailService.GetMessage(ctx, messageID, format)
}

const (
	exportTestDate2023 int64 = 1686787200000 // 2023-06-15T00:00:00Z
	exportTestDate2024 int64 = 1709251200000 // 2024-03-01T00:00:00Z
)

func exportRaw(id string) []byte {
	// CRLF line endings and a non-ASCII byte must survive verbatim.
	return []byte("From: a@example.com\r\nSubject: " + id + "\r\n\r\nbody \xff\r\n")
}

func (f *exportFake) addMessage(id, threadID string, date int64, labels ...string) {
	msg := &gmail.Message{
		Id:           id,
		ThreadId:     threadID,
		LabelIds:     labels,
		InternalDate: date,
		Raw:          base64.URLEncoding.EncodeToString(exportRaw(id)),
	}
	f.Messages[id] = msg
	thread, ok := f.Threads[threadID]
	if !ok {
		thread = &gmail.Thread{Id: threadID}
		f.Threads[threadID] = thread
	}
	thread.Messages = append(thread.Messages, msg)
}

func useFastExportRetries(t *testing.T) {
	t.Helper()
	prev := exportRetryBaseDelay
	exportRetryBaseDelay = time.Millisecond
	t.Cleanup(func() { exportRetryBaseDelay = prev })
}

func runExportTool(t *testing.T, ctx context.Context, f *exportFake, args map[string]any) (*mcp.CallToolResult, map[string]any) {
	t.Helper()
	res, err := TestableGmailExport(ctx, makeRequest(args), f.deps())
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	var resp map[string]any
	if err := json.Unmarshal([]byte(resultText(t, res)), &resp); err != nil {
		resp = nil
	}
	return res, resp
}

func exportedIDs(t *testing.T, dir string) []string {
	t.Helper()
	var ids []string
	err := filepath.WalkDir(filepath.Join(dir, "messages"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			ids = append(ids, strings.TrimSuffix(filepath.Base(p), ".eml"))
		}
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	slices.Sort(ids)
	return ids
}

func assertNoManifest(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{exportManifestName, exportManifestTmpName, exportIndexName} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s should not exist for an incomplete export (err=%v)", name, err)
		}
	}
}

func TestExport_PaginationExactBytesIndexAndManifest(t *testing.T) {
	f := newExportFake()
	f.addMessage("m1", "t1", exportTestDate2024, "INBOX", "IMPORTANT")
	f.addMessage("m2", "t2", exportTestDate2023, "INBOX")
	f.addMessage("m3", "t3", exportTestDate2024)
	f.pages = map[string]*gmail.ListMessagesResponse{
		"":   {Messages: []*gmail.Message{{Id: "m2", ThreadId: "t2"}, {Id: "m1", ThreadId: "t1"}}, NextPageToken: "p2"},
		"p2": {Messages: []*gmail.Message{{Id: "m3", ThreadId: "t3"}, {Id: "m1", ThreadId: "t1"}}},
	}
	dir := filepath.Join(t.TempDir(), "out")

	res, resp := runExportTool(t, context.Background(), f, map[string]any{"query": "label:x", "output_dir": dir, "expand_threads": false})
	if res.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, res))
	}
	if resp["complete"] != true || resp["exported_count"] != float64(3) || resp["discovered_count"] != float64(3) {
		t.Fatalf("summary = %v", resp)
	}
	if resp["manifest_path"] != filepath.Join(dir, exportManifestName) {
		t.Errorf("manifest_path = %v", resp["manifest_path"])
	}
	dr, _ := resp["date_range"].(map[string]any)
	if dr["earliest"] != "2023-06-15T00:00:00Z" || dr["latest"] != "2024-03-01T00:00:00Z" {
		t.Errorf("date_range = %v", dr)
	}
	if strings.Contains(resultText(t, res), "body") {
		t.Error("summary must not contain message content")
	}

	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("output_dir mode = %v err=%v", fi, err)
	}
	wantPaths := map[string]string{"m1": "messages/2024/m1.eml", "m2": "messages/2023/m2.eml", "m3": "messages/2024/m3.eml"}
	var bytesTotal int64
	for id, rel := range wantPaths {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("reading %s: %v", rel, err)
		}
		if !bytes.Equal(got, exportRaw(id)) {
			t.Errorf("%s bytes differ: %q", rel, got)
		}
		bytesTotal += int64(len(got))
		st, _ := os.Stat(p)
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v", rel, st.Mode().Perm())
		}
	}
	if resp["bytes_written"] != float64(bytesTotal) {
		t.Errorf("bytes_written = %v want %d", resp["bytes_written"], bytesTotal)
	}

	indexData, err := os.ReadFile(filepath.Join(dir, exportIndexName))
	if err != nil {
		t.Fatal(err)
	}
	var indexIDs []string
	sc := bufio.NewScanner(bytes.NewReader(indexData))
	for sc.Scan() {
		var e exportIndexEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		indexIDs = append(indexIDs, e.ID)
		sum := sha256.Sum256(exportRaw(e.ID))
		if e.SHA256 != hex.EncodeToString(sum[:]) || e.Path != wantPaths[e.ID] || e.Size != int64(len(exportRaw(e.ID))) {
			t.Errorf("index entry = %+v", e)
		}
		if e.ID == "m1" && (!slices.Equal(e.Labels, []string{"IMPORTANT", "INBOX"}) || e.ThreadID != "t1" || e.InternalDate != exportTestDate2024) {
			t.Errorf("m1 index entry = %+v", e)
		}
	}
	if !slices.Equal(indexIDs, []string{"m1", "m2", "m3"}) {
		t.Errorf("index order = %v", indexIDs)
	}

	var manifest exportManifest
	manifestData, err := os.ReadFile(filepath.Join(dir, exportManifestName))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.FileCount != 4 || len(manifest.Files) != 4 || manifest.MessageCount != 3 {
		t.Fatalf("manifest counts = %+v", manifest)
	}
	var total int64
	for _, mf := range manifest.Files {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(mf.Path)))
		if err != nil {
			t.Fatalf("manifest path %s: %v", mf.Path, err)
		}
		sum := sha256.Sum256(data)
		if mf.SHA256 != hex.EncodeToString(sum[:]) || mf.Size != int64(len(data)) || filepath.IsAbs(mf.Path) {
			t.Errorf("manifest entry %+v does not match file", mf)
		}
		total += mf.Size
	}
	if manifest.SizeBytes != total {
		t.Errorf("size_bytes = %d want %d", manifest.SizeBytes, total)
	}
	if manifest.Files[0].Path != exportIndexName {
		t.Errorf("files not sorted by path: %v", manifest.Files)
	}
	if _, err := os.Lstat(filepath.Join(dir, exportManifestTmpName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary manifest left behind: %v", err)
	}
}

func TestExport_ExpandThreadsAndSpamTrash(t *testing.T) {
	setup := func() *exportFake {
		f := newExportFake()
		f.addMessage("m1", "t1", exportTestDate2024, "INBOX")
		f.addMessage("m2", "t1", exportTestDate2024, "SENT")
		f.addMessage("m3", "t1", exportTestDate2024, "TRASH")
		f.pages = map[string]*gmail.ListMessagesResponse{"": {Messages: []*gmail.Message{{Id: "m1", ThreadId: "t1"}}}}
		return f
	}
	for _, tc := range []struct {
		name        string
		args        map[string]any
		want        []string
		wantSkipped float64
		wantListST  bool
	}{
		{"default expands and skips trash", map[string]any{}, []string{"m1", "m2"}, 1, false},
		{"expand false", map[string]any{"expand_threads": false}, []string{"m1"}, 0, false},
		{"include spam trash", map[string]any{"include_spam_trash": true}, []string{"m1", "m2", "m3"}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup()
			dir := filepath.Join(t.TempDir(), "out")
			args := map[string]any{"query": "q", "output_dir": dir}
			for k, v := range tc.args {
				args[k] = v
			}
			res, resp := runExportTool(t, context.Background(), f, args)
			if res.IsError {
				t.Fatalf("unexpected error: %s", resultText(t, res))
			}
			if got := exportedIDs(t, dir); !slices.Equal(got, tc.want) {
				t.Errorf("exported = %v want %v", got, tc.want)
			}
			if resp["skipped_spam_trash_count"] != tc.wantSkipped {
				t.Errorf("skipped = %v", resp["skipped_spam_trash_count"])
			}
			if !slices.Equal(f.listSpamTrash, []bool{tc.wantListST}) {
				t.Errorf("list include_spam_trash = %v", f.listSpamTrash)
			}
		})
	}
}

func TestExport_UnionDedupeAndExplicitSpamKept(t *testing.T) {
	f := newExportFake()
	f.addMessage("m1", "t1", exportTestDate2024, "INBOX")
	f.addMessage("m2", "t2", exportTestDate2024, "SPAM")
	f.addMessage("m4", "t2", exportTestDate2024, "INBOX")
	f.addMessage("m5", "t5", exportTestDate2024, "INBOX")
	f.pages = map[string]*gmail.ListMessagesResponse{"": {Messages: []*gmail.Message{{Id: "m1", ThreadId: "t1"}}}}
	dir := filepath.Join(t.TempDir(), "out")

	res, resp := runExportTool(t, context.Background(), f, map[string]any{
		"query":          "q",
		"message_ids":    []any{"m1", "m2", " m2 "},
		"thread_ids":     []any{"t2"},
		"expand_threads": false,
		"output_dir":     dir,
	})
	if res.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, res))
	}
	if got := exportedIDs(t, dir); !slices.Equal(got, []string{"m1", "m2", "m4"}) {
		t.Errorf("exported = %v", got)
	}
	if resp["exported_count"] != float64(3) {
		t.Errorf("summary = %v", resp)
	}
	for id, n := range f.rawGets {
		if n != 1 {
			t.Errorf("message %s fetched %d times", id, n)
		}
	}
}

func TestExport_MessageIDsExpandThreads(t *testing.T) {
	f := newExportFake()
	f.addMessage("m1", "t1", exportTestDate2024, "INBOX")
	f.addMessage("m2", "t1", exportTestDate2024, "INBOX")
	dir := filepath.Join(t.TempDir(), "out")
	res, _ := runExportTool(t, context.Background(), f, map[string]any{"message_ids": []any{"m1"}, "output_dir": dir})
	if res.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, res))
	}
	if got := exportedIDs(t, dir); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Errorf("exported = %v", got)
	}
}

func TestExport_TransientFetchRetried(t *testing.T) {
	useFastExportRetries(t)
	f := newExportFake()
	f.addMessage("m1", "t1", exportTestDate2024)
	f.getTransient["m1"] = exportMaxAttempts - 1
	f.listTransient = 2
	dir := filepath.Join(t.TempDir(), "out")
	res, _ := runExportTool(t, context.Background(), f, map[string]any{"query": "q", "output_dir": dir, "expand_threads": false})
	if res.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, res))
	}
	if f.rawGets["m1"] != exportMaxAttempts {
		t.Errorf("raw fetches = %d", f.rawGets["m1"])
	}
}

func TestExport_IncompleteExports(t *testing.T) {
	useFastExportRetries(t)
	for _, tc := range []struct {
		name    string
		mutate  func(f *exportFake)
		args    map[string]any
		wantOp  string
		wantErr string
		wantIDs []string
	}{
		{
			name:    "persistent fetch failure",
			mutate:  func(f *exportFake) { f.getTransient["m2"] = 100 },
			wantOp:  "fetch",
			wantErr: "Gmail API HTTP 503",
			wantIDs: []string{"m1"},
		},
		{
			name:    "missing raw payload",
			mutate:  func(f *exportFake) { f.Messages["m2"].Raw = "" },
			wantOp:  "decode",
			wantErr: "no raw RFC 822 payload",
			wantIDs: []string{"m1"},
		},
		{
			name:    "invalid base64",
			mutate:  func(f *exportFake) { f.Messages["m2"].Raw = "!!!not base64!!!" },
			wantOp:  "decode",
			wantErr: "not valid base64url",
			wantIDs: []string{"m1"},
		},
		{
			name: "repeated page token",
			mutate: func(f *exportFake) {
				f.pages = map[string]*gmail.ListMessagesResponse{
					"":  {Messages: []*gmail.Message{{Id: "m1"}}, NextPageToken: "a"},
					"a": {Messages: []*gmail.Message{{Id: "m2"}}, NextPageToken: "a"},
				}
			},
			wantOp:  "list",
			wantErr: "repeated page token",
			wantIDs: []string{"m1", "m2"},
		},
		{
			name:    "list failure",
			mutate:  func(f *exportFake) { f.listErr = &googleapi.Error{Code: 404, Message: "q=secret"} },
			args:    map[string]any{"message_ids": []any{"m1"}},
			wantOp:  "list",
			wantErr: "Gmail API HTTP 404",
			wantIDs: []string{"m1"},
		},
		{
			name: "unsafe discovered id",
			mutate: func(f *exportFake) {
				f.pages = map[string]*gmail.ListMessagesResponse{"": {Messages: []*gmail.Message{{Id: "m1"}, {Id: "../evil"}}}}
			},
			wantOp:  "validate",
			wantErr: "not archive-safe",
			wantIDs: []string{"m1"},
		},
		{
			name:    "thread failure",
			args:    map[string]any{"thread_ids": []any{"missing"}},
			wantOp:  "thread",
			wantErr: "request failed",
			wantIDs: []string{"m1", "m2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExportFake()
			f.addMessage("m1", "t1", exportTestDate2024)
			f.addMessage("m2", "t2", exportTestDate2024)
			if tc.mutate != nil {
				tc.mutate(f)
			}
			dir := filepath.Join(t.TempDir(), "out")
			args := map[string]any{"query": "q", "output_dir": dir, "expand_threads": false}
			for k, v := range tc.args {
				args[k] = v
			}
			res, resp := runExportTool(t, context.Background(), f, args)
			if !res.IsError {
				t.Fatalf("incomplete export must be an error result: %s", resultText(t, res))
			}
			if resp["complete"] != false || resp["manifest_path"] != nil {
				t.Errorf("summary = %v", resp)
			}
			text := resultText(t, res)
			if strings.Contains(text, "secret") || strings.Contains(text, "confidential") {
				t.Errorf("summary leaks raw error text: %s", text)
			}
			errs, _ := resp["errors"].([]any)
			found := false
			for _, e := range errs {
				m, _ := e.(map[string]any)
				if m["op"] == tc.wantOp && strings.Contains(m["error"].(string), tc.wantErr) {
					found = true
				}
			}
			if !found {
				t.Errorf("errors = %v, want op=%s containing %q", errs, tc.wantOp, tc.wantErr)
			}
			assertNoManifest(t, dir)
			if got := exportedIDs(t, dir); !slices.Equal(got, tc.wantIDs) {
				t.Errorf("exported = %v want %v", got, tc.wantIDs)
			}
		})
	}
}

func TestExport_Cancellation(t *testing.T) {
	f := newExportFake()
	for _, id := range []string{"m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9"} {
		f.addMessage(id, "t-"+id, exportTestDate2024)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.onRawGet = func(string) { cancel() }
	dir := filepath.Join(t.TempDir(), "out")
	res, resp := runExportTool(t, ctx, f, map[string]any{"query": "q", "output_dir": dir, "expand_threads": false})
	if !res.IsError || resp["complete"] != false {
		t.Fatalf("canceled export must be incomplete: %s", resultText(t, res))
	}
	assertNoManifest(t, dir)
}

func TestExport_OutputDirSafety(t *testing.T) {
	base := t.TempDir()
	existing := filepath.Join(base, "existing")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(base, "dangling")
	if err := os.Symlink(filepath.Join(base, "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		dir     string
		wantErr string
	}{
		{"existing dir", existing, "already exists"},
		{"symlink to dir", link, "already exists"},
		{"dangling symlink", dangling, "already exists"},
		{"relative", "relative/out", "absolute"},
		{"dot dot", base + "/x/../out", "'..'"},
		{"missing parent", filepath.Join(base, "no", "out"), "parent of output_dir"},
		{"root", "/", "filesystem root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExportFake()
			f.addMessage("m1", "t1", exportTestDate2024)
			res, _ := runExportTool(t, context.Background(), f, map[string]any{"query": "q", "output_dir": tc.dir})
			if !res.IsError || !strings.Contains(resultText(t, res), tc.wantErr) {
				t.Fatalf("result = %s, want error containing %q", resultText(t, res), tc.wantErr)
			}
			if len(f.MethodCalls) != 0 || len(f.listSpamTrash) != 0 {
				t.Errorf("Gmail was called before output_dir validation: %v", f.MethodCalls)
			}
		})
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Errorf("symlink target was written to: %v", entries)
	}
}

func TestExport_WriterConfinedToRoot(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := createExportRoot(filepath.Join(base, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.Symlink(outside, filepath.Join(base, "out", "messages")); err != nil {
		t.Fatal(err)
	}
	w := newExportWriter(root)
	if _, err := w.writeExclusive("messages/2024/m1.eml", []byte("x")); err == nil {
		t.Error("write through an escaping symlink must fail")
	}
	if _, err := w.writeExclusive("../escape.eml", []byte("x")); err == nil {
		t.Error("write to a parent path must fail")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("files escaped the output root: %v", entries)
	}
	if _, err := os.Lstat(filepath.Join(base, "escape.eml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("escape.eml was created: %v", err)
	}
}

func TestExport_ConcurrentDestinationExclusive(t *testing.T) {
	f := newExportFake()
	f.addMessage("m1", "t1", exportTestDate2024)
	dir := filepath.Join(t.TempDir(), "out")

	const n = 4
	results := make([]*mcp.CallToolResult, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			res, err := TestableGmailExport(context.Background(), makeRequest(map[string]any{"query": "q", "output_dir": dir}), f.deps())
			if err != nil {
				t.Errorf("handler error: %v", err)
			}
			results[i] = res
		})
	}
	wg.Wait()
	ok := 0
	for _, res := range results {
		if res != nil && !res.IsError {
			ok++
		} else if res != nil && !strings.Contains(resultText(t, res), "already exists") {
			t.Errorf("unexpected failure: %s", resultText(t, res))
		}
	}
	if ok != 1 {
		t.Errorf("successful exports = %d, want exactly 1", ok)
	}
}

func TestExport_ArgumentValidation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	for _, tc := range []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{"missing output_dir", map[string]any{"query": "q"}, "output_dir parameter is required"},
		{"no selector", map[string]any{"output_dir": dir}, "at least one of query"},
		{"blank query", map[string]any{"output_dir": dir, "query": "  "}, "query must not be blank"},
		{"non-string query", map[string]any{"output_dir": dir, "query": 3.0}, "query must be a string"},
		{"string expand_threads", map[string]any{"output_dir": dir, "query": "q", "expand_threads": "false"}, "expand_threads must be a boolean"},
		{"numeric include_spam_trash", map[string]any{"output_dir": dir, "query": "q", "include_spam_trash": 1.0}, "include_spam_trash must be a boolean"},
		{"empty message_ids", map[string]any{"output_dir": dir, "message_ids": []any{}}, "message_ids must not be empty"},
		{"non-array thread_ids", map[string]any{"output_dir": dir, "thread_ids": "t1"}, "thread_ids must be an array"},
		{"unsafe message id", map[string]any{"output_dir": dir, "message_ids": []any{"../m1"}}, "invalid Gmail ID"},
		{"unsafe thread id", map[string]any{"output_dir": dir, "thread_ids": []any{"t/1"}}, "invalid Gmail ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExportFake()
			res, _ := runExportTool(t, context.Background(), f, tc.args)
			if !res.IsError || !strings.Contains(resultText(t, res), tc.wantErr) {
				t.Fatalf("result = %s, want %q", resultText(t, res), tc.wantErr)
			}
			if len(f.MethodCalls) != 0 {
				t.Errorf("Gmail called on invalid arguments: %v", f.MethodCalls)
			}
			if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("output_dir created on invalid arguments")
			}
		})
	}
}

func TestExport_ExplicitFalseExpandThreadsHonored(t *testing.T) {
	opts, errResult := parseExportOptions(map[string]any{"output_dir": "/tmp/x", "query": "q", "expand_threads": false, "include_spam_trash": nil})
	if errResult != nil {
		t.Fatal(resultText(t, errResult))
	}
	if opts.expandThreads || opts.includeSpamTrash {
		t.Errorf("opts = %+v", opts)
	}
	opts, _ = parseExportOptions(map[string]any{"output_dir": "/tmp/x", "query": "q"})
	if !opts.expandThreads || opts.includeSpamTrash {
		t.Errorf("defaults = %+v", opts)
	}
}

func TestSanitizeExportError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&googleapi.Error{Code: 429, Message: "body", Errors: []googleapi.ErrorItem{{Reason: "rateLimitExceeded", Message: "x"}}}, "Gmail API HTTP 429 rateLimitExceeded"},
		{context.Canceled, "canceled"},
		{exportLocalError("local"), "local"},
		{errors.New("https://gmail.googleapis.com/?q=secret"), "request failed (*errors.errorString)"},
	} {
		if got := sanitizeExportError(tc.err); got != tc.want {
			t.Errorf("sanitize(%v) = %q want %q", tc.err, got, tc.want)
		}
	}
	if isRetryableExportError(&googleapi.Error{Code: 404}) || !isRetryableExportError(&googleapi.Error{Code: 503}) ||
		!isRetryableExportError(&googleapi.Error{Code: 403, Errors: []googleapi.ErrorItem{{Reason: "userRateLimitExceeded"}}}) ||
		isRetryableExportError(context.Canceled) {
		t.Error("isRetryableExportError classification wrong")
	}
}
