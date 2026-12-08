package drive

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestSyncGlobMatch(t *testing.T) {
	cases := []struct {
		pattern string
		rel     string
		want    bool
	}{
		{pattern: "*.txt", rel: "a.txt", want: true},
		{pattern: "*.txt", rel: "sub/a.txt", want: true},
		{pattern: "*.txt", rel: "a.md", want: false},
		{pattern: "sub/*.txt", rel: "sub/a.txt", want: true},
		{pattern: "sub/*.txt", rel: "sub/nested/a.txt", want: false},
		{pattern: "notes", rel: "notes/a.txt", want: true},
		{pattern: "notes", rel: "notes-extra/a.txt", want: false},
		{pattern: "skip.txt", rel: "skip.txt", want: true},
		{pattern: "skip.txt", rel: "skip.txt.bak", want: false},
	}
	for _, tc := range cases {
		if got := globMatch(tc.pattern, tc.rel); got != tc.want {
			t.Errorf("globMatch(%q, %q) = %v, want %v", tc.pattern, tc.rel, got, tc.want)
		}
	}
	if pathInScope("secret/a.txt", nil, []string{"secret"}) {
		t.Error("exclude secret should drop secret/a.txt")
	}
	if !pathInScope("notes/a.txt", []string{"notes"}, nil) {
		t.Error("literal notes should include notes/a.txt")
	}
}

func TestRetryableDriveError(t *testing.T) {
	retry := []struct {
		code   int
		reason string
	}{
		{429, ""},
		{403, "rateLimitExceeded"},
		{403, "userRateLimitExceeded"},
		{500, ""},
		{502, ""},
		{503, ""},
		{504, ""},
	}
	for _, tc := range retry {
		err := fmt.Errorf("wrapped: %w", rateLimitErr(tc.code, tc.reason))
		if !retryableDriveError(err) {
			t.Errorf("code %d reason %q should retry", tc.code, tc.reason)
		}
	}
	for _, err := range []error{
		rateLimitErr(403, "insufficientFilePermissions"),
		rateLimitErr(404, "notFound"),
		errors.New("disk"),
	} {
		if retryableDriveError(err) {
			t.Errorf("%v should not retry", err)
		}
	}
}

func TestDriveSyncRejectsBadArguments(t *testing.T) {
	dir := t.TempDir()
	drive := newMemDrive("folder1")
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{name: "missing direction", args: map[string]any{"local_dir": dir, "drive_folder_id": "folder1"}, want: "direction parameter is required"},
		{name: "empty direction", args: map[string]any{"direction": "  ", "local_dir": dir, "drive_folder_id": "folder1"}, want: "direction parameter is required"},
		{name: "bad direction", args: map[string]any{"direction": "both", "local_dir": dir, "drive_folder_id": "folder1"}, want: "both"},
		{name: "non-string direction", args: map[string]any{"direction": 1, "local_dir": dir, "drive_folder_id": "folder1"}, want: "string"},
		{name: "relative local", args: map[string]any{"direction": "up", "local_dir": "rel", "drive_folder_id": "folder1"}, want: "absolute"},
		{name: "missing local", args: map[string]any{"direction": "up", "local_dir": filepath.Join(dir, "missing"), "drive_folder_id": "folder1"}, want: "does not exist"},
		{name: "concurrency 0", args: map[string]any{"direction": "up", "local_dir": dir, "drive_folder_id": "folder1", "concurrency": 0}, want: "1 to 8"},
		{name: "concurrency 9", args: map[string]any{"direction": "up", "local_dir": dir, "drive_folder_id": "folder1", "concurrency": 9}, want: "1 to 8"},
		{name: "concurrency fraction", args: map[string]any{"direction": "up", "local_dir": dir, "drive_folder_id": "folder1", "concurrency": 1.5}, want: "integer"},
		{name: "dry_run type", args: map[string]any{"direction": "up", "local_dir": dir, "drive_folder_id": "folder1", "dry_run": "yes"}, want: "boolean"},
		{name: "bad glob", args: map[string]any{"direction": "up", "local_dir": dir, "drive_folder_id": "folder1", "include": []any{"["}}, want: "invalid glob"},
		{name: "folder path", args: map[string]any{"direction": "up", "local_dir": dir, "drive_folder_id": "My Drive/Projects"}, want: "not a path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := drive.snapshotCounts()
			msg := syncErr(t, drive, tc.args)
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("error %q does not contain %q", msg, tc.want)
			}
			if after := drive.snapshotCounts(); after != before {
				t.Fatalf("rejected call mutated drive: before %+v after %+v", before, after)
			}
		})
	}
}

func TestDriveSyncRejectsSymlinkAndFileRoots(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	drive := newMemDrive("folder1")
	for _, tc := range []struct {
		name string
		dir  string
		dirn string
		want string
	}{
		{name: "up symlink", dir: link, dirn: "up", want: "symlink"},
		{name: "down symlink", dir: link, dirn: "down", want: "symlink"},
		{name: "up file", dir: file, dirn: "up", want: "not a directory"},
		{name: "down file", dir: file, dirn: "down", want: "not a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := syncErr(t, drive, map[string]any{"direction": tc.dirn, "local_dir": tc.dir, "drive_folder_id": "folder1"})
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("error %q", msg)
			}
			if drive.gets.Load() != 0 {
				t.Fatalf("GetFile calls = %d, want 0", drive.gets.Load())
			}
		})
	}
}

func TestDriveSyncRejectsBadFolder(t *testing.T) {
	dir := t.TempDir()
	t.Run("not a folder", func(t *testing.T) {
		drive := newMemDrive("folder1")
		drive.files["folder1"].mime = "application/pdf"
		msg := syncErr(t, drive, upArgs(dir, nil))
		if !strings.Contains(msg, "not a folder") {
			t.Fatalf("error %q", msg)
		}
		if drive.lists.Load() != 0 || len(drive.created) != 0 {
			t.Fatalf("listing or create ran: lists %d creates %d", drive.lists.Load(), len(drive.created))
		}
	})
	t.Run("missing", func(t *testing.T) {
		drive := newMemDrive("folder1")
		msg := syncErr(t, drive, upArgs(dir, map[string]any{"drive_folder_id": "missing"}))
		if !strings.Contains(msg, "missing") {
			t.Fatalf("error %q", msg)
		}
	})
	t.Run("trashed", func(t *testing.T) {
		drive := newMemDrive("folder1")
		drive.files["folder1"].trashed = true
		msg := syncErr(t, drive, upArgs(dir, nil))
		if !strings.Contains(msg, "trash") {
			t.Fatalf("error %q", msg)
		}
	})
}

func TestDriveSyncUpCreateUpdateSkipAndSubtree(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"hello.txt":      "hello",
		"sub/nested.txt": "nested",
	})
	drive := newMemDrive("folder1")
	out := callSync(t, ctx, drive, upArgs(dir, map[string]any{"concurrency": 4}))
	if out.Direction != "up" || out.DryRun || out.DeleteExtraneous || out.LocalDir != dir || out.DriveFolderID != "folder1" {
		t.Fatalf("outcome header = %+v", out)
	}
	if out.Summary.Created != 3 || out.Summary.Failed != 0 || out.Summary.PlannedBytes != int64(len("hello")+len("nested")) || out.Summary.TransferredBytes != out.Summary.PlannedBytes {
		t.Fatalf("summary = %+v", out.Summary)
	}
	if _, ok := actionIs(out, "hello.txt", actionCreated); !ok {
		t.Fatalf("actions = %+v", out.Actions)
	}
	if _, ok := actionIs(out, "sub", actionCreated); !ok {
		t.Fatalf("missing directory create: %+v", out.Actions)
	}
	hello := drive.find("folder1", "hello.txt")
	nested := drive.find("folder1", "sub/nested.txt")
	if hello == nil || string(hello.content) != "hello" || nested == nil || string(nested.content) != "nested" {
		t.Fatalf("remote tree hello=%v nested=%v", hello, nested)
	}
	if hello.parent == "folder1" && nested.parent == "folder1" {
		t.Fatal("nested file was not placed in the created folder")
	}
	if !drive.sawFile || drive.badReader != "" {
		t.Fatalf("upload reader sawFile=%v bad=%q", drive.sawFile, drive.badReader)
	}
	if len(drive.deletes) != 0 {
		t.Fatalf("permanent deletes = %v", drive.deletes)
	}

	second := callSync(t, ctx, drive, upArgs(dir, nil))
	if second.Summary.SkippedUnchanged != 2 || second.Summary.Created != 0 || second.Summary.Updated != 0 {
		t.Fatalf("second summary = %+v actions %+v", second.Summary, second.Actions)
	}
	if drive.contentUpdates != 0 {
		t.Fatalf("content updates = %d", drive.contentUpdates)
	}

	writeFiles(t, dir, map[string]string{"hello.txt": "hello!"})
	third := callSync(t, ctx, drive, upArgs(dir, nil))
	if third.Summary.Updated != 1 || third.Summary.SkippedUnchanged != 1 {
		t.Fatalf("third summary = %+v", third.Summary)
	}
	hello = drive.find("folder1", "hello.txt")
	if hello == nil {
		t.Fatal("missing hello.txt after update")
	}
	if string(hello.content) != "hello!" {
		t.Fatalf("updated content = %q", string(hello.content))
	}
	assertNoTemps(t, dir)
}

func TestDriveSyncUpSkipsOnSizeAndModTimeWithoutMD5(t *testing.T) {
	dir := t.TempDir()
	when := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	writeFiles(t, dir, map[string]string{"note.txt": "same"})
	if err := os.Chtimes(filepath.Join(dir, "note.txt"), when, when); err != nil {
		t.Fatal(err)
	}
	drive := newMemDrive("folder1")
	out := callSync(t, t.Context(), drive, upArgs(dir, nil))
	if out.Summary.Created != 1 {
		t.Fatalf("summary = %+v", out.Summary)
	}
	file := drive.find("folder1", "note.txt")
	if file == nil || file.md5 == "" {
		t.Fatal("missing uploaded checksum")
	}
	file.md5 = ""
	file.modified = when.Format(time.RFC3339)
	again := callSync(t, t.Context(), drive, upArgs(dir, nil))
	if again.Summary.SkippedUnchanged != 1 || again.Summary.Updated != 0 || drive.contentUpdates != 0 {
		t.Fatalf("summary = %+v updates %d", again.Summary, drive.contentUpdates)
	}
}

func TestDriveSyncUpMoveRenameDoesNotReupload(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"b.txt": "hello"})
	drive := newMemDrive("folder1")
	orig := drive.add("folder1", "a.txt", "text/plain", []byte("hello"), "")
	out := callSync(t, t.Context(), drive, upArgs(dir, nil))
	if out.Summary.Moved != 1 || out.Summary.Created != 0 || out.Summary.PlannedBytes != 0 || out.Summary.TransferredBytes != 0 {
		t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
	}
	act, ok := actionIs(out, "b.txt", actionMoved)
	if !ok || act.FileID != orig || act.Reason != "renamed" {
		t.Fatalf("move action = %+v ok %v", act, ok)
	}
	if drive.fileCreates() != 0 || len(drive.moves) != 0 {
		t.Fatalf("creates %d moves %+v", drive.fileCreates(), drive.moves)
	}
	if len(drive.renames) != 1 || drive.renames[0].name != "b.txt" || drive.renames[0].id != orig {
		t.Fatalf("renames = %+v", drive.renames)
	}
	if drive.find("folder1", "a.txt") != nil || drive.find("folder1", "b.txt") == nil {
		t.Fatal("rename did not land on b.txt")
	}
	if len(drive.deletes) != 0 {
		t.Fatalf("deletes = %v", drive.deletes)
	}
}

func TestDriveSyncUpCrossFolderMove(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"new/b.txt": "hello"})
	drive := newMemDrive("folder1")
	old := drive.add("folder1", "old", driveFolderMIME, nil, "")
	orig := drive.add(old, "a.txt", "text/plain", []byte("hello"), "")
	out := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"delete_extraneous": true}))
	if out.Summary.Moved != 1 || out.Summary.Failed != 0 {
		t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
	}
	act, ok := actionIs(out, "new/b.txt", actionMoved)
	if !ok || act.FileID != orig || act.Reason != "moved" {
		t.Fatalf("action = %+v", act)
	}
	if drive.fileCreates() != 0 {
		t.Fatalf("file uploads = %d (folder creates %d)", drive.fileCreates(), drive.folderCreates())
	}
	if drive.folderCreates() != 1 || len(drive.moves) != 1 || drive.moves[0].id != orig {
		t.Fatalf("folders %d moves %+v renames %+v", drive.folderCreates(), drive.moves, drive.renames)
	}
	moved := drive.find("folder1", "new/b.txt")
	if moved == nil || moved.id != orig || string(moved.content) != "hello" {
		t.Fatalf("moved file = %+v", moved)
	}
	oldFolder := drive.fileByID(old)
	if oldFolder == nil || !oldFolder.trashed {
		t.Fatalf("old folder = %+v", oldFolder)
	}
	if len(drive.deletes) != 0 {
		t.Fatalf("permanent deletes = %v", drive.deletes)
	}
	if _, ok := actionIs(out, "old", actionTrashed); !ok {
		t.Fatalf("actions = %+v", out.Actions)
	}
}

func TestDriveSyncUpCopyDoesNotMoveAnchoredFile(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.txt": "hello", "b.txt": "hello"})
	drive := newMemDrive("folder1")
	drive.add("folder1", "a.txt", "text/plain", []byte("hello"), "")
	out := callSync(t, t.Context(), drive, upArgs(dir, nil))
	if out.Summary.Moved != 0 || out.Summary.Created != 1 || out.Summary.SkippedUnchanged != 1 {
		t.Fatalf("summary = %+v", out.Summary)
	}
	if drive.find("folder1", "a.txt") == nil || drive.find("folder1", "b.txt") == nil {
		t.Fatal("both files should exist")
	}
	if len(drive.moves) != 0 {
		t.Fatalf("moves = %+v", drive.moves)
	}
}

func TestDriveSyncUpDryRunAndDeleteExtraneous(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"keep.txt": "keep"})
	drive := newMemDrive("folder1")
	drive.add("folder1", "keep.txt", "text/plain", []byte("old"), "")
	extra := drive.add("folder1", "extra.txt", "text/plain", []byte("extra"), "")

	dry := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"dry_run": true}))
	if !dry.DryRun || dry.Summary.Updated != 1 || dry.Summary.Trashed != 0 || dry.Summary.TransferredBytes != 0 || dry.Summary.PlannedBytes != int64(len("keep")) {
		t.Fatalf("dry summary = %+v", dry.Summary)
	}
	if drive.contentUpdates != 0 || len(drive.trashes) != 0 {
		t.Fatal("dry run mutated Drive")
	}
	kept := drive.find("folder1", "keep.txt")
	if kept == nil || string(kept.content) != "old" {
		t.Fatal("dry run changed keep.txt")
	}

	live := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"delete_extraneous": false}))
	if live.Summary.Updated != 1 || live.Summary.Trashed != 0 {
		t.Fatalf("live summary = %+v", live.Summary)
	}
	if drive.fileByID(extra) == nil || drive.fileByID(extra).trashed {
		t.Fatal("extraneous file was removed without delete_extraneous")
	}

	trashed := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"delete_extraneous": true}))
	if trashed.Summary.Trashed != 1 || trashed.Summary.Updated != 0 {
		t.Fatalf("trash summary = %+v actions %+v", trashed.Summary, trashed.Actions)
	}
	if drive.fileByID(extra) == nil || !drive.fileByID(extra).trashed {
		t.Fatal("extra.txt was not trashed")
	}
	if len(drive.deletes) != 0 {
		t.Fatalf("permanent deletes = %v", drive.deletes)
	}
}

func TestDriveSyncUpIncludeExclude(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"a.txt":       "a",
		"b.md":        "b",
		"skip.txt":    "skip",
		"sub/c.txt":   "c",
		"notes/d.txt": "d",
	})
	drive := newMemDrive("folder1")
	oldID := drive.add("folder1", "old.txt", "text/plain", []byte("old"), "")
	drive.add("folder1", "notes.md", "text/markdown", []byte("md"), "")
	out := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{
		"include":           []any{"*.txt", "notes"},
		"exclude":           []any{"skip.txt"},
		"delete_extraneous": true,
	}))
	if out.Summary.Failed != 0 {
		t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
	}
	for _, rel := range []string{"a.txt", "sub/c.txt", "notes/d.txt"} {
		if drive.find("folder1", rel) == nil {
			t.Errorf("missing uploaded %s", rel)
		}
	}
	if drive.find("folder1", "b.md") != nil || drive.find("folder1", "skip.txt") != nil {
		t.Fatal("filtered files were uploaded")
	}
	if out.Summary.SkippedFiltered < 2 {
		t.Fatalf("filtered = %d actions %+v", out.Summary.SkippedFiltered, out.Actions)
	}
	old := drive.fileByID(oldID)
	if old == nil || !old.trashed {
		t.Fatal("in-scope extraneous old.txt should be trashed")
	}
	notes := drive.find("folder1", "notes.md")
	if notes == nil || notes.trashed {
		t.Fatal("out-of-scope notes.md should be left in place")
	}
}

func TestDriveSyncUpKeepsFolderThatStillHoldsSkippedChildren(t *testing.T) {
	dir := t.TempDir()
	drive := newMemDrive("folder1")
	sub := drive.add("folder1", "sub", driveFolderMIME, nil, "")
	first := drive.add(sub, "a.txt", "text/plain", []byte("one"), "")
	dup := drive.add(sub, "a.txt", "text/plain", []byte("two"), "")
	keep := drive.add("folder1", "keep", driveFolderMIME, nil, "")
	odd := drive.add(keep, "a/b", "text/plain", []byte("odd"), "")

	out := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"delete_extraneous": true}))
	if out.Summary.Failed != 0 {
		t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
	}
	if drive.fileByID(sub) == nil || drive.fileByID(sub).trashed {
		t.Fatal("folder containing a duplicate name was trashed")
	}
	if drive.fileByID(dup) == nil || drive.fileByID(dup).trashed {
		t.Fatal("duplicate Drive file was trashed")
	}
	if drive.fileByID(first) == nil || !drive.fileByID(first).trashed {
		t.Fatal("primary extraneous file should be trashed")
	}
	if drive.fileByID(keep) == nil || drive.fileByID(keep).trashed || drive.fileByID(odd).trashed {
		t.Fatal("folder containing an unsupported name was trashed")
	}
	if out.Summary.Warnings < 2 {
		t.Fatalf("warnings = %v", out.Warnings)
	}
	if len(drive.deletes) != 0 {
		t.Fatalf("permanent deletes = %v", drive.deletes)
	}
}

func TestDriveSyncUpSkipsSymlinksAndWorkspaceDocs(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linked-dir")); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"keep.txt": "keep"})
	drive := newMemDrive("folder1")
	doc := drive.add("folder1", "Notes", "application/vnd.google-apps.document", nil, "")
	linked := drive.add("folder1", "linked-dir", driveFolderMIME, nil, "")
	secretID := drive.add(linked, "secret.txt", "text/plain", []byte("remote-secret"), "")
	out := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"delete_extraneous": true}))
	if out.Summary.Warnings < 2 {
		t.Fatalf("warnings = %+v summary %+v", out.Warnings, out.Summary)
	}
	blob := strings.Join(out.Warnings, "\n")
	if !strings.Contains(blob, "symlink") || !strings.Contains(blob, "Google Workspace") {
		t.Fatalf("warnings = %s", blob)
	}
	if drive.find("folder1", "link.txt") != nil {
		t.Fatal("symlink was uploaded")
	}
	got, err := os.ReadFile(secret)
	if err != nil || string(got) != "secret" {
		t.Fatalf("symlink target changed: %q %v", got, err)
	}
	docFile := drive.fileByID(doc)
	secretFile := drive.fileByID(secretID)
	if docFile == nil || docFile.trashed || secretFile == nil || secretFile.trashed {
		t.Fatalf("doc trashed=%v secret trashed=%v", docFile, secretFile)
	}
	if len(drive.deletes) != 0 {
		t.Fatalf("deletes = %v", drive.deletes)
	}
}

func TestDriveSyncUpUnreadableDirIsNotTrashed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"priv/a.txt": "a", "keep.txt": "k"})
	priv := filepath.Join(dir, "priv")
	if err := os.Chmod(priv, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(priv, 0o755) })
	drive := newMemDrive("folder1")
	sub := drive.add("folder1", "priv", driveFolderMIME, nil, "")
	remote := drive.add(sub, "a.txt", "text/plain", []byte("a"), "")
	out := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"delete_extraneous": true}))
	if _, ok := actionIs(out, "priv", actionFailed); !ok {
		t.Fatalf("unreadable directory not reported: %+v", out.Actions)
	}
	if out.Summary.Trashed != 0 || drive.fileByID(remote).trashed || drive.fileByID(sub).trashed {
		t.Fatalf("trashed Drive copies of an unreadable local directory: summary %+v actions %+v", out.Summary, out.Actions)
	}
}

func TestDriveSyncUpRateLimitRetryAndPartialFailure(t *testing.T) {
	t.Run("retry", func(t *testing.T) {
		var logBuf bytes.Buffer
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })
		var mu sync.Mutex
		var sleeps []time.Duration
		ctx := withRetrySleeper(t.Context(), func(context.Context, time.Duration) error {
			return nil
		})
		ctx = withRetrySleeper(ctx, func(_ context.Context, d time.Duration) error {
			mu.Lock()
			sleeps = append(sleeps, d)
			mu.Unlock()
			return nil
		})
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"note.txt": "data"})
		drive := newMemDrive("folder1")
		drive.rates["note.txt"] = ratePlan{code: 429, reason: "userRateLimitExceeded", left: 2}
		out := callSync(t, ctx, drive, upArgs(dir, nil))
		if out.Summary.Created != 1 || out.Summary.Failed != 0 {
			t.Fatalf("summary = %+v", out.Summary)
		}
		if drive.attempts["note.txt"] != 3 {
			t.Fatalf("attempts = %d", drive.attempts["note.txt"])
		}
		if len(sleeps) != 2 || sleeps[0] < 200*time.Millisecond || sleeps[1] < 400*time.Millisecond {
			t.Fatalf("backoff = %v", sleeps)
		}
		if !strings.Contains(logBuf.String(), "retrying") || !strings.Contains(logBuf.String(), "attempt 1/") {
			t.Fatalf("log = %s", logBuf.String())
		}
	})

	t.Run("forbidden is not retried", func(t *testing.T) {
		var logBuf bytes.Buffer
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"note.txt": "data"})
		drive := newMemDrive("folder1")
		drive.failPermanent["note.txt"] = rateLimitErr(403, "insufficientFilePermissions")
		out := callSync(t, t.Context(), drive, upArgs(dir, nil))
		if out.Summary.Failed != 1 || out.Summary.Created != 0 {
			t.Fatalf("summary = %+v", out.Summary)
		}
		if drive.attempts["note.txt"] != 1 {
			t.Fatalf("attempts = %d", drive.attempts["note.txt"])
		}
		act, ok := actionIs(out, "note.txt", actionFailed)
		if !ok || !strings.Contains(act.Error, "insufficientFilePermissions") {
			t.Fatalf("action = %+v", act)
		}
		if strings.Contains(logBuf.String(), "retrying") {
			t.Fatalf("retried a hard failure: %s", logBuf.String())
		}
	})

	t.Run("partial failure continues", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"good.txt": "good", "bad.txt": "bad"})
		drive := newMemDrive("folder1")
		drive.failPermanent["bad.txt"] = &googleapi.Error{Code: 400, Message: "bad file"}
		out := callSync(t, t.Context(), drive, upArgs(dir, nil))
		if out.Summary.Created != 1 || out.Summary.Failed != 1 {
			t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
		}
		act, ok := actionIs(out, "bad.txt", actionFailed)
		if !ok || !strings.Contains(act.Error, "bad file") {
			t.Fatalf("action = %+v", act)
		}
		if drive.find("folder1", "good.txt") == nil || drive.find("folder1", "bad.txt") != nil {
			t.Fatal("partial upload did not keep the successful file only")
		}
	})

	t.Run("server error retries", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"note.txt": "data"})
		drive := newMemDrive("folder1")
		drive.rates["note.txt"] = ratePlan{code: 503, reason: "backendError", left: 1}
		ctx := withRetrySleeper(t.Context(), func(context.Context, time.Duration) error { return nil })
		out := callSync(t, ctx, drive, upArgs(dir, nil))
		if out.Summary.Created != 1 || drive.attempts["note.txt"] != 2 {
			t.Fatalf("summary %+v attempts %d", out.Summary, drive.attempts["note.txt"])
		}
	})
}

func TestDriveSyncUpBoundedConcurrency(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{}
	for i := range 4 {
		files[fmt.Sprintf("f%d.txt", i)] = "x"
	}
	writeFiles(t, dir, files)
	drive := newMemDrive("folder1")
	drive.hold = 40 * time.Millisecond
	out := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{"concurrency": 2}))
	if out.Summary.Created != 4 || out.Summary.Failed != 0 {
		t.Fatalf("summary = %+v", out.Summary)
	}
	if peak := drive.peak.Load(); peak != 2 {
		t.Fatalf("peak in-flight uploads = %d, want 2", peak)
	}
}

func TestDriveSyncUpAcceptsFolderURLAndPagination(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.txt": "a", "b.txt": "b"})
	drive := newMemDrive("folder1")
	drive.add("folder1", "a.txt", "text/plain", []byte("a"), "")
	drive.add("folder1", "b.txt", "text/plain", []byte("b"), "")
	drive.pageLimit = 1
	out := callSync(t, t.Context(), drive, upArgs(dir, map[string]any{
		"drive_folder_id":   "https://drive.google.com/drive/folders/folder1?usp=sharing",
		"delete_extraneous": true,
	}))
	if out.DriveFolderID != "folder1" || out.Summary.SkippedUnchanged != 2 || out.Summary.Trashed != 0 {
		t.Fatalf("summary = %+v id %s lists %d", out.Summary, out.DriveFolderID, drive.lists.Load())
	}
	if drive.lists.Load() < 2 {
		t.Fatalf("lists = %d, want pagination", drive.lists.Load())
	}
}

func TestDriveSyncDownCreateUpdateSkipAndLargeFile(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "fresh")
	drive := newMemDrive("folder1")
	when := time.Date(2024, 4, 2, 8, 0, 0, 0, time.UTC)
	drive.add("folder1", "sub", driveFolderMIME, nil, "")
	sub := drive.find("folder1", "sub")
	drive.add(sub.id, "a.txt", "text/plain", []byte("from-drive"), when.Format(time.RFC3339))
	payload := bytes.Repeat([]byte("x"), 12*1024*1024+17)
	sum := md5.Sum(payload)
	bigID := drive.add("folder1", "big.bin", "application/octet-stream", payload, when.Format(time.RFC3339))
	if got := drive.fileByID(bigID).md5; got != hex.EncodeToString(sum[:]) {
		t.Fatalf("fixture md5 = %s", got)
	}

	dryDir := filepath.Join(parent, "dry")
	dry := callSync(t, t.Context(), drive, downArgs(dryDir, map[string]any{"dry_run": true}))
	if !dry.DryRun || dry.Summary.Created < 2 || dry.Summary.TransferredBytes != 0 || dry.Summary.PlannedBytes != int64(len("from-drive")+len(payload)) {
		t.Fatalf("dry summary = %+v", dry.Summary)
	}
	if _, err := os.Stat(dryDir); !os.IsNotExist(err) {
		t.Fatalf("dry run created local_dir: %v", err)
	}
	if drive.downloads.Load() != 0 {
		t.Fatalf("dry run downloads = %d", drive.downloads.Load())
	}

	out := callSync(t, t.Context(), drive, downArgs(dir, nil))
	if out.Summary.Failed != 0 || out.Summary.Created < 3 {
		t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
	}
	got, err := os.ReadFile(filepath.Join(dir, "sub", "a.txt"))
	if err != nil || string(got) != "from-drive" {
		t.Fatalf("sub/a.txt = %q %v", got, err)
	}
	big, err := os.ReadFile(filepath.Join(dir, "big.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if len(big) != len(payload) || !bytes.Equal(big, payload) {
		t.Fatalf("big.bin size %d", len(big))
	}
	info, err := os.Stat(filepath.Join(dir, "sub", "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if delta := info.ModTime().Sub(when); delta < -modTimeSkew || delta > modTimeSkew {
		t.Fatalf("mtime = %s", info.ModTime())
	}
	assertNoTemps(t, dir)

	drive.fileByID(drive.find("folder1", "sub/a.txt").id).md5 = ""
	drive.fileByID(bigID).md5 = ""
	downloadsBefore := drive.downloads.Load()
	again := callSync(t, t.Context(), drive, downArgs(dir, nil))
	if again.Summary.SkippedUnchanged < 2 || drive.downloads.Load() != downloadsBefore {
		t.Fatalf("reskip summary %+v downloads %d -> %d", again.Summary, downloadsBefore, drive.downloads.Load())
	}

	drive.fileByID(drive.find("folder1", "sub/a.txt").id).content = []byte("changed")
	drive.fileByID(drive.find("folder1", "sub/a.txt").id).size = int64(len("changed"))
	drive.fileByID(drive.find("folder1", "sub/a.txt").id).md5 = md5Hex([]byte("changed"))
	updated := callSync(t, t.Context(), drive, downArgs(dir, nil))
	if updated.Summary.Updated != 1 {
		t.Fatalf("update summary = %+v", updated.Summary)
	}
	got, err = os.ReadFile(filepath.Join(dir, "sub", "a.txt"))
	if err != nil || string(got) != "changed" {
		t.Fatalf("updated local = %q %v", got, err)
	}
	assertNoTemps(t, dir)
}

func TestDriveSyncDownDeleteExtraneousAndSymlinkSafety(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{
		"keep.txt":           "keep",
		"extra/gone.txt":     "gone",
		"extra/nested/x.txt": "x",
	})
	if err := os.Symlink(secret, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	drive := newMemDrive("folder1")
	drive.add("folder1", "keep.txt", "text/plain", []byte("keep"), "")
	linked := drive.add("folder1", "linked", driveFolderMIME, nil, "")
	drive.add(linked, "a.txt", "text/plain", []byte("should-not-escape"), "")
	doc := drive.add("folder1", "Agenda", "application/vnd.google-apps.document", nil, "")

	kept := callSync(t, t.Context(), drive, downArgs(dir, map[string]any{"delete_extraneous": false}))
	if kept.Summary.Deleted != 0 {
		t.Fatalf("summary = %+v", kept.Summary)
	}
	if _, err := os.Stat(filepath.Join(dir, "extra", "gone.txt")); err != nil {
		t.Fatal(err)
	}

	dir2 := t.TempDir()
	writeFiles(t, dir2, map[string]string{
		"keep.txt":           "keep",
		"extra/gone.txt":     "gone",
		"extra/nested/x.txt": "x",
	})
	if err := os.Symlink(secret, filepath.Join(dir2, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir2, "linked")); err != nil {
		t.Fatal(err)
	}
	out := callSync(t, t.Context(), drive, downArgs(dir2, map[string]any{"delete_extraneous": true}))
	if out.Summary.Deleted < 2 || out.Summary.Failed != 0 {
		t.Fatalf("summary = %+v actions %+v warnings %+v", out.Summary, out.Actions, out.Warnings)
	}
	if _, err := os.Stat(filepath.Join(dir2, "extra", "gone.txt")); !os.IsNotExist(err) {
		t.Fatalf("extraneous file remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir2, "extra")); !os.IsNotExist(err) {
		t.Fatalf("extraneous directory remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir2, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(secret)
	if err != nil || string(got) != "secret" {
		t.Fatalf("outside file = %q %v", got, err)
	}
	linkInfo, err := os.Lstat(filepath.Join(dir2, "link.txt"))
	if err != nil || linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("download followed a symlink directory: %v", err)
	}
	blob := strings.Join(out.Warnings, "\n")
	if !strings.Contains(blob, "symlink") || !strings.Contains(blob, "Google Workspace") {
		t.Fatalf("warnings = %s", blob)
	}
	if _, err := os.Stat(filepath.Join(dir2, "Agenda")); !os.IsNotExist(err) {
		t.Fatalf("workspace doc was written: %v", err)
	}
	if drive.fileByID(doc).trashed {
		t.Fatal("workspace doc was trashed")
	}
	assertNoTemps(t, dir2)
}

func TestDriveSyncDownFailureLeavesExistingFile(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"note.txt": "old"})
	drive := newMemDrive("folder1")
	id := drive.add("folder1", "note.txt", "text/plain", []byte("new-content"), "")
	drive.files[id].md5 = strings.Repeat("ab", 16)
	out := callSync(t, t.Context(), drive, downArgs(dir, nil))
	if out.Summary.Failed != 1 || out.Summary.Updated != 0 {
		t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
	}
	act, ok := actionIs(out, "note.txt", actionFailed)
	if !ok || !strings.Contains(act.Error, "integrity") {
		t.Fatalf("action = %+v", act)
	}
	got, err := os.ReadFile(filepath.Join(dir, "note.txt"))
	if err != nil || string(got) != "old" {
		t.Fatalf("local file = %q %v", got, err)
	}
	assertNoTemps(t, dir)

	drive.files[id].md5 = md5Hex([]byte("new-content"))
	drive.downloadErr = map[string]error{id: io.ErrUnexpectedEOF}
	out = callSync(t, t.Context(), drive, downArgs(dir, nil))
	if out.Summary.Failed != 1 {
		t.Fatalf("summary = %+v", out.Summary)
	}
	got, err = os.ReadFile(filepath.Join(dir, "note.txt"))
	if err != nil || string(got) != "old" {
		t.Fatalf("local file after stream error = %q %v", got, err)
	}
	assertNoTemps(t, dir)
}

func TestRemoveFileWithinRefusesEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := removeFileWithin(root, secret); err == nil {
		t.Fatal("removed a file outside local_dir")
	}
	if err := os.Symlink(outside, filepath.Join(root, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := removeFileWithin(root, filepath.Join(root, "sub", "secret")); err == nil {
		t.Fatal("followed a symlink out of local_dir")
	}
	got, err := os.ReadFile(secret)
	if err != nil || string(got) != "s" {
		t.Fatalf("secret = %q %v", got, err)
	}
}

type ratePlan struct {
	code   int
	reason string
	left   int
}

type memFile struct {
	id       string
	parent   string
	name     string
	mime     string
	content  []byte
	size     int64
	md5      string
	modified string
	trashed  bool
}

type memMove struct {
	id     string
	parent string
	prev   string
}

type memRename struct {
	id   string
	name string
}

type memCounts struct {
	creates int
	deletes int
	lists   int64
	gets    int64
}

type memDrive struct {
	MockDriveService
	mu             sync.Mutex
	files          map[string]*memFile
	next           int
	created        []string
	deletes        []string
	moves          []memMove
	renames        []memRename
	trashes        []string
	attempts       map[string]int
	rates          map[string]ratePlan
	failPermanent  map[string]error
	downloadErr    map[string]error
	contentUpdates int
	pageLimit      int
	hold           time.Duration
	sawFile        bool
	badReader      string
	lists          atomic.Int64
	gets           atomic.Int64
	downloads      atomic.Int64
	inflight       atomic.Int32
	peak           atomic.Int32
}

func newMemDrive(rootID string) *memDrive {
	d := &memDrive{
		files:         map[string]*memFile{},
		next:          1,
		attempts:      map[string]int{},
		rates:         map[string]ratePlan{},
		failPermanent: map[string]error{},
	}
	d.files[rootID] = &memFile{id: rootID, name: "root", mime: driveFolderMIME}
	return d
}

func (d *memDrive) add(parent, name, mimeType string, content []byte, modified string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.addLocked(parent, name, mimeType, content, modified)
}

func (d *memDrive) addLocked(parent, name, mimeType string, content []byte, modified string) string {
	id := fmt.Sprintf("id-%d", d.next)
	d.next++
	body := append([]byte(nil), content...)
	sum := ""
	if mimeType != driveFolderMIME {
		sum = md5Hex(body)
	}
	if modified == "" {
		modified = time.Now().UTC().Format(time.RFC3339)
	}
	d.files[id] = &memFile{
		id: id, parent: parent, name: name, mime: mimeType,
		content: body, size: int64(len(body)), md5: sum, modified: modified,
	}
	return id
}

func (d *memDrive) GetFile(_ context.Context, fileID string, _ string) (*drive.File, error) {
	d.gets.Add(1)
	d.mu.Lock()
	defer d.mu.Unlock()
	file := d.files[fileID]
	if file == nil {
		return nil, &googleapi.Error{Code: 404, Message: "file " + fileID + " not found"}
	}
	return file.toDrive(), nil
}

func (d *memDrive) ListFiles(_ context.Context, opts *ListFilesOptions) (*drive.FileList, error) {
	d.lists.Add(1)
	if opts == nil {
		return nil, errors.New("missing list options")
	}
	parent, err := parentFromQuery(opts.Query)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var kids []*drive.File
	for _, file := range d.files {
		if file.trashed || file.parent != parent {
			continue
		}
		kids = append(kids, file.toDrive())
	}
	kids = append([]*drive.File(nil), kids...)
	sortDriveFiles(kids)
	start := 0
	if opts.PageToken != "" {
		start, err = strconv.Atoi(opts.PageToken)
		if err != nil {
			return nil, err
		}
	}
	if start > len(kids) {
		return nil, fmt.Errorf("bad page token %q", opts.PageToken)
	}
	end := len(kids)
	next := ""
	if d.pageLimit > 0 && start+d.pageLimit < end {
		end = start + d.pageLimit
		next = strconv.Itoa(end)
	}
	return &drive.FileList{Files: kids[start:end], NextPageToken: next}, nil
}

func (d *memDrive) CreateFile(_ context.Context, file *drive.File, content io.Reader) (*drive.File, error) {
	if file == nil {
		return nil, errors.New("nil file")
	}
	if content != nil && file.MimeType != driveFolderMIME {
		if _, ok := content.(*os.File); ok {
			d.noteFileReader(true, "")
		} else {
			d.noteFileReader(false, fmt.Sprintf("%T", content))
		}
		if d.hold > 0 {
			n := d.inflight.Add(1)
			for {
				peak := d.peak.Load()
				if n <= peak || d.peak.CompareAndSwap(peak, n) {
					break
				}
			}
			time.Sleep(d.hold)
			d.inflight.Add(-1)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.attempts[file.Name]++
	if plan := d.rates[file.Name]; plan.left > 0 {
		plan.left--
		d.rates[file.Name] = plan
		return nil, rateLimitErr(plan.code, plan.reason)
	}
	if err := d.failPermanent[file.Name]; err != nil {
		return nil, err
	}
	var data []byte
	if content != nil {
		var err error
		data, err = io.ReadAll(content)
		if err != nil {
			return nil, err
		}
	}
	parent := ""
	if len(file.Parents) > 0 {
		parent = file.Parents[0]
	}
	mimeType := file.MimeType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	id := d.addLocked(parent, file.Name, mimeType, data, file.ModifiedTime)
	d.created = append(d.created, id)
	return d.files[id].toDrive(), nil
}

func (d *memDrive) UpdateFile(_ context.Context, fileID string, file *drive.File) (*drive.File, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.files[fileID]
	if current == nil {
		return nil, &googleapi.Error{Code: 404, Message: "missing"}
	}
	if file != nil {
		if file.Name != "" && file.Name != current.name {
			current.name = file.Name
			d.renames = append(d.renames, memRename{id: fileID, name: file.Name})
		}
		if file.Trashed {
			current.trashed = true
			d.trashes = append(d.trashes, fileID)
		}
		if file.ModifiedTime != "" {
			current.modified = file.ModifiedTime
		}
	}
	return current.toDrive(), nil
}

func (d *memDrive) UpdateFileContent(_ context.Context, fileID string, file *drive.File, content io.Reader) (*drive.File, error) {
	if content != nil {
		if _, ok := content.(*os.File); !ok {
			d.noteFileReader(false, fmt.Sprintf("%T", content))
		} else {
			d.noteFileReader(true, "")
		}
	}
	data, err := io.ReadAll(content)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.files[fileID]
	if current == nil {
		return nil, &googleapi.Error{Code: 404, Message: "missing"}
	}
	name := current.name
	d.attempts[name]++
	if plan := d.rates[name]; plan.left > 0 {
		plan.left--
		d.rates[name] = plan
		return nil, rateLimitErr(plan.code, plan.reason)
	}
	if ferr := d.failPermanent[name]; ferr != nil {
		return nil, ferr
	}
	current.content = data
	current.size = int64(len(data))
	current.md5 = md5Hex(data)
	if file != nil && file.ModifiedTime != "" {
		current.modified = file.ModifiedTime
	}
	d.contentUpdates++
	return current.toDrive(), nil
}

func (d *memDrive) MoveFile(_ context.Context, fileID string, newParentID string, previousParents string) (*drive.File, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	current := d.files[fileID]
	if current == nil {
		return nil, &googleapi.Error{Code: 404, Message: "missing"}
	}
	current.parent = newParentID
	d.moves = append(d.moves, memMove{id: fileID, parent: newParentID, prev: previousParents})
	return current.toDrive(), nil
}

func (d *memDrive) DeleteFile(_ context.Context, fileID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deletes = append(d.deletes, fileID)
	delete(d.files, fileID)
	return nil
}

func (d *memDrive) DownloadFile(_ context.Context, fileID string) (io.ReadCloser, error) {
	d.downloads.Add(1)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.downloadErr[fileID]; err != nil {
		return nil, err
	}
	current := d.files[fileID]
	if current == nil || current.trashed {
		return nil, &googleapi.Error{Code: 404, Message: "missing"}
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), current.content...))), nil
}

func (d *memDrive) noteFileReader(ok bool, bad string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ok {
		d.sawFile = true
		return
	}
	d.badReader = bad
}

func (d *memDrive) find(root, rel string) *memFile {
	d.mu.Lock()
	defer d.mu.Unlock()
	cur := root
	for _, seg := range strings.Split(rel, "/") {
		var next *memFile
		for _, file := range d.files {
			if file.parent == cur && file.name == seg && !file.trashed {
				next = file
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next.id
	}
	return d.files[cur]
}

func (d *memDrive) fileByID(id string) *memFile {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.files[id]
}

func (d *memDrive) fileCreates() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, id := range d.created {
		if file := d.files[id]; file != nil && file.mime != driveFolderMIME {
			n++
		}
	}
	return n
}

func (d *memDrive) folderCreates() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, id := range d.created {
		if file := d.files[id]; file != nil && file.mime == driveFolderMIME {
			n++
		}
	}
	return n
}

func (d *memDrive) snapshotCounts() memCounts {
	d.mu.Lock()
	defer d.mu.Unlock()
	return memCounts{creates: len(d.created), deletes: len(d.deletes), lists: d.lists.Load(), gets: d.gets.Load()}
}

func (f *memFile) toDrive() *drive.File {
	return &drive.File{
		Id: f.id, Name: f.name, MimeType: f.mime, Size: f.size,
		Md5Checksum: f.md5, ModifiedTime: f.modified, Parents: []string{f.parent}, Trashed: f.trashed,
	}
}

func parentFromQuery(q string) (string, error) {
	if !strings.HasPrefix(q, "'") || !strings.Contains(q, "trashed = false") {
		return "", fmt.Errorf("unexpected query %q", q)
	}
	rest := strings.TrimPrefix(q, "'")
	end, ok := strings.CutSuffix(rest, "' in parents and trashed = false")
	if !ok {
		idx := strings.Index(rest, "' in parents")
		if idx < 0 {
			return "", fmt.Errorf("unexpected query %q", q)
		}
		end = rest[:idx]
	}
	end = strings.ReplaceAll(end, `\'`, `'`)
	end = strings.ReplaceAll(end, `\\`, `\`)
	return end, nil
}

func sortDriveFiles(files []*drive.File) {
	for i := 1; i < len(files); i++ {
		for j := i; j > 0 && (files[j].Name < files[j-1].Name || (files[j].Name == files[j-1].Name && files[j].Id < files[j-1].Id)); j-- {
			files[j], files[j-1] = files[j-1], files[j]
		}
	}
}

func md5Hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func upArgs(dir string, extra map[string]any) map[string]any {
	args := map[string]any{"direction": "up", "local_dir": dir, "drive_folder_id": "folder1"}
	for key, value := range extra {
		args[key] = value
	}
	return args
}

func downArgs(dir string, extra map[string]any) map[string]any {
	args := map[string]any{"direction": "down", "local_dir": dir, "drive_folder_id": "folder1"}
	for key, value := range extra {
		args[key] = value
	}
	return args
}

func callSync(t *testing.T, ctx context.Context, drive DriveService, args map[string]any) syncOutcome {
	t.Helper()
	deps := common.NewTestFixtures[DriveService](drive).Deps
	res, err := TestableDriveSyncDir(ctx, common.CreateMCPRequest(args), deps)
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.IsError {
		text := ""
		if res != nil {
			text = resultText(t, res)
		}
		t.Fatalf("tool error: %s", text)
	}
	return decodeSync(t, res)
}

func syncErr(t *testing.T, drive DriveService, args map[string]any) string {
	t.Helper()
	deps := common.NewTestFixtures[DriveService](drive).Deps
	res, err := TestableDriveSyncDir(t.Context(), common.CreateMCPRequest(args), deps)
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || !res.IsError {
		t.Fatalf("expected tool error, got %#v", res)
	}
	return resultText(t, res)
}

func decodeSync(t *testing.T, res *mcp.CallToolResult) syncOutcome {
	t.Helper()
	var out syncOutcome
	if err := unmarshalText(resultText(t, res), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func unmarshalText(text string, dest any) error {
	return json.Unmarshal([]byte(text), dest)
}

func actionIs(out syncOutcome, rel, action string) (syncFileAction, bool) {
	for _, item := range out.Actions {
		if item.RelativePath == rel && item.Action == action {
			return item, true
		}
	}
	return syncFileAction{}, false
}

func assertNoTemps(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(root); err != nil {
		return
	}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".drive-sync-") {
			t.Errorf("temporary file left behind: %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
