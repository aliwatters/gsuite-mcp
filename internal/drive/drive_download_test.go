package drive

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/drive/v3"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// repeatingStream emits n deterministic bytes without retaining the payload.
type repeatingStream struct {
	n   int
	off int
}

func (r *repeatingStream) Read(p []byte) (int, error) {
	if r.off >= r.n {
		return 0, io.EOF
	}
	chunk := min(len(p), r.n-r.off)
	for i := range chunk {
		p[i] = byte((r.off + i) % 251)
	}
	r.off += chunk
	return chunk, nil
}

func patternMD5(n int) string {
	sum := md5.New()
	if _, err := io.Copy(sum, &repeatingStream{n: n}); err != nil {
		panic(err)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func decodeToolJSON(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(resultText(t, res)), &got); err != nil {
		t.Fatalf("decode result: %v\n%s", err, resultText(t, res))
	}
	return got
}

func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("path %s exists or stat failed: %v", path, err)
	}
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("directory %s not empty: %s", dir, strings.Join(names, ", "))
	}
}

func TestDriveDownloadStreamsLargeFileToOutputPath(t *testing.T) {
	const payloadSize = 12*1024*1024 + 17
	if payloadSize <= common.DriveMaxFileSize {
		t.Fatal("fixture must exceed the inline 10MB cap")
	}
	wantMD5 := patternMD5(payloadSize)
	dir := t.TempDir()
	out := filepath.Join(dir, "episode.mp3")

	f := NewDriveTestFixtures()
	var gotFields string
	var downloaded bool
	f.MockService.GetFileFunc = func(_ context.Context, fileID string, fields string) (*drive.File, error) {
		gotFields = fields
		return &drive.File{
			Id:          fileID,
			Name:        "episode.mp3",
			MimeType:    "audio/mpeg",
			Size:        int64(payloadSize),
			Md5Checksum: wantMD5,
		}, nil
	}
	f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
		downloaded = true
		return io.NopCloser(&repeatingStream{n: payloadSize}), nil
	}
	f.MockService.ExportFileFunc = func(context.Context, string, string) (io.ReadCloser, error) {
		t.Error("ExportFile was called for a binary file")
		return nil, errors.New("unexpected export")
	}

	res, err := TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
		"file_id":     "audio1",
		"output_path": out,
	}), f.Deps)
	if err != nil || res == nil || res.IsError {
		t.Fatalf("download failed: err=%v result=%s", err, resultText(t, res))
	}
	if !downloaded {
		t.Fatal("DownloadFile was not called")
	}
	if gotFields != DriveFileDownloadFields || !strings.Contains(gotFields, "md5Checksum") {
		t.Errorf("GetFile fields = %q, want %q", gotFields, DriveFileDownloadFields)
	}

	got := decodeToolJSON(t, res)
	if _, ok := got["content"]; ok {
		t.Fatalf("content must be omitted: %v", got)
	}
	if got["file_id"] != "audio1" || got["id"] != "audio1" || got["name"] != "episode.mp3" || got["mime_type"] != "audio/mpeg" {
		t.Errorf("metadata = %#v", got)
	}
	if got["output_path"] != out {
		t.Errorf("output_path = %#v", got["output_path"])
	}
	if got["size"] != float64(payloadSize) {
		t.Errorf("size = %#v, want %d", got["size"], payloadSize)
	}
	if got["md5_checksum"] != wantMD5 || got["md5Checksum"] != wantMD5 {
		t.Errorf("md5_checksum=%v md5Checksum=%v, want %s", got["md5_checksum"], got["md5Checksum"], wantMD5)
	}
	if got["md5_note"] != md5NoteMatchesDrive {
		t.Errorf("md5_note = %#v", got["md5_note"])
	}

	fh, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	disk := md5.New()
	n, err := io.Copy(disk, fh)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(payloadSize) || hex.EncodeToString(disk.Sum(nil)) != wantMD5 {
		t.Fatalf("on-disk size=%d md5=%s", n, hex.EncodeToString(disk.Sum(nil)))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "episode.mp3" {
		t.Fatalf("unexpected directory entries: %v", entries)
	}
}

func TestDriveDownloadStreamsWorkspaceExportToOutputPath(t *testing.T) {
	// Workspace files have no Drive md5Checksum. The MD5 in the result is computed
	// over the exported bytes written to output_path, and Drive's checksum is not compared.
	const body = "Hello from the exported doc.\n"
	sum := md5.Sum([]byte(body))
	wantMD5 := hex.EncodeToString(sum[:])
	dir := t.TempDir()
	out := filepath.Join(dir, "notes.txt")

	f := NewDriveTestFixtures()
	var exportMIME string
	f.MockService.GetFileFunc = func(_ context.Context, fileID string, _ string) (*drive.File, error) {
		return &drive.File{
			Id:          fileID,
			Name:        "Notes",
			MimeType:    "application/vnd.google-apps.document",
			Size:        0,
			Md5Checksum: "",
		}, nil
	}
	f.MockService.ExportFileFunc = func(_ context.Context, _ string, mimeType string) (io.ReadCloser, error) {
		exportMIME = mimeType
		return io.NopCloser(strings.NewReader(body)), nil
	}
	f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
		t.Error("DownloadFile was called for a Workspace document")
		return nil, errors.New("unexpected download")
	}

	res, err := TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
		"file_id":     "doc1",
		"output_path": out,
	}), f.Deps)
	if err != nil || res == nil || res.IsError {
		t.Fatalf("export failed: err=%v result=%s", err, resultText(t, res))
	}
	if exportMIME != "text/plain" {
		t.Errorf("export mime = %q", exportMIME)
	}
	got := decodeToolJSON(t, res)
	if _, ok := got["content"]; ok {
		t.Fatalf("content must be omitted for an export streamed to output_path: %v", got)
	}
	if got["exported_as"] != "text/plain" {
		t.Errorf("exported_as = %#v", got["exported_as"])
	}
	if got["size"] != float64(len(body)) {
		t.Errorf("size = %#v, want exported byte count %d (Drive size is 0)", got["size"], len(body))
	}
	if got["md5_checksum"] != wantMD5 || got["md5Checksum"] != wantMD5 {
		t.Errorf("checksums = %v %v, want %s", got["md5_checksum"], got["md5Checksum"], wantMD5)
	}
	if got["md5_note"] != md5NoteComputedOnly {
		t.Errorf("md5_note = %#v, want the no-Drive-checksum note", got["md5_note"])
	}
	disk, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != body {
		t.Errorf("disk = %q", disk)
	}
}

func TestDriveDownloadOutputPathRejectsUnsafeTargets(t *testing.T) {
	base := t.TempDir()
	existing := filepath.Join(base, "existing.bin")
	if err := os.WriteFile(existing, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}
	asDir := filepath.Join(base, "a-directory")
	if err := os.Mkdir(asDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "symlink-target.bin")
	if err := os.WriteFile(target, []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link.bin")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	realParent := filepath.Join(base, "real-parent")
	if err := os.Mkdir(realParent, 0o700); err != nil {
		t.Fatal(err)
	}
	parentLink := filepath.Join(base, "parent-link")
	if err := os.Symlink(realParent, parentLink); err != nil {
		t.Fatal(err)
	}

	relName := "drive-download-relative-241.bin"
	t.Cleanup(func() { _ = os.Remove(relName) })

	for _, tc := range []struct {
		name    string
		path    string
		wantErr string
	}{
		{"relative", relName, "absolute"},
		{"existing file", existing, "already exists"},
		{"directory", asDir, "directory"},
		{"symlink", link, "symlink"},
		{"parent symlink", filepath.Join(parentLink, "out.bin"), "symlink"},
		{"dot dot", base + "/sub/../escape.bin", `".."`},
		{"missing parent", filepath.Join(base, "missing-parent", "out.bin"), "does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := NewDriveTestFixtures()
			f.MockService.GetFileFunc = func(context.Context, string, string) (*drive.File, error) {
				t.Error("GetFile was called before output_path validation failed")
				return nil, errors.New("should not be called")
			}
			f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
				t.Error("DownloadFile was called for a rejected path")
				return nil, errors.New("should not be called")
			}
			res, err := TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
				"file_id":     "file1",
				"output_path": tc.path,
			}), f.Deps)
			if err != nil || res == nil || !res.IsError || !strings.Contains(resultText(t, res), tc.wantErr) || !strings.Contains(resultText(t, res), tc.path) {
				t.Fatalf("result = %s, want error containing %q and %q", resultText(t, res), tc.wantErr, tc.path)
			}
		})
	}

	if disk, err := os.ReadFile(existing); err != nil || string(disk) != "keep-me" {
		t.Fatalf("existing file changed: %q %v", disk, err)
	}
	if disk, err := os.ReadFile(target); err != nil || string(disk) != "safe" {
		t.Fatalf("symlink target changed: %q %v", disk, err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink was replaced: %v %+v", err, info)
	}
	assertDirEmpty(t, asDir)
	assertDirEmpty(t, realParent)
	assertAbsent(t, filepath.Join(base, "escape.bin"))
	assertAbsent(t, relName)
	assertAbsent(t, filepath.Join(base, "missing-parent", "out.bin"))
}

func TestDriveDownloadInterruptedStreamLeavesNoPartialFile(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "partial.bin")
	f := NewDriveTestFixtures()
	f.MockService.GetFileFunc = func(_ context.Context, fileID string, _ string) (*drive.File, error) {
		return &drive.File{Id: fileID, Name: "partial.bin", MimeType: "application/octet-stream", Size: 100, Md5Checksum: "abc"}, nil
	}
	f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(&interruptReader{}), nil
	}

	res, err := TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
		"file_id":     "bin1",
		"output_path": out,
	}), f.Deps)
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("expected stream error, got err=%v result=%s", err, resultText(t, res))
	}
	if !strings.Contains(resultText(t, res), out) {
		t.Fatalf("error should name the path: %s", resultText(t, res))
	}
	assertDirEmpty(t, dir)
}

type interruptReader struct {
	sent bool
}

func (r *interruptReader) Read(p []byte) (int, error) {
	if r.sent || len(p) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	r.sent = true
	n := min(len(p), 64)
	for i := range n {
		p[i] = 'x'
	}
	return n, io.ErrUnexpectedEOF
}

func TestDriveDownloadMD5MismatchRemovesOutput(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "bad.bin")
	f := NewDriveTestFixtures()
	f.MockService.GetFileFunc = func(_ context.Context, fileID string, _ string) (*drive.File, error) {
		return &drive.File{
			Id:          fileID,
			Name:        "bad.bin",
			MimeType:    "application/octet-stream",
			Size:        5,
			Md5Checksum: "ffffffffffffffffffffffffffffffff",
		}, nil
	}
	f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("hello")), nil
	}

	res, err := TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
		"file_id":     "bad1",
		"output_path": out,
	}), f.Deps)
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("expected integrity error, got err=%v result=%s", err, resultText(t, res))
	}
	text := resultText(t, res)
	for _, want := range []string{"integrity check failed", out, "ffffffffffffffffffffffffffffffff"} {
		if !strings.Contains(text, want) {
			t.Errorf("error %q missing %q", text, want)
		}
	}
	assertDirEmpty(t, dir)
}

func TestDriveDownloadInlineBehaviorUnchanged(t *testing.T) {
	f := NewDriveTestFixtures()
	f.MockService.GetFileFunc = func(_ context.Context, fileID string, fields string) (*drive.File, error) {
		if fields != DriveFileDownloadFields {
			t.Errorf("fields = %q", fields)
		}
		file := createTestFile(fileID, "hello.txt", "text/plain", 5)
		file.Md5Checksum = "5d41402abc4b2a76b9719d911017c592"
		return file, nil
	}
	f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("hello")), nil
	}

	res, err := TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
		"file_id": "txt1",
	}), f.Deps)
	if err != nil || res == nil || res.IsError {
		t.Fatalf("inline download failed: err=%v result=%s", err, resultText(t, res))
	}
	got := decodeToolJSON(t, res)
	if got["content"] != "hello" || got["encoding"] != "utf-8" {
		t.Errorf("inline result = %#v", got)
	}
	if _, ok := got["md5_checksum"]; ok {
		t.Error("inline download must not grow an md5_checksum field")
	}
	if _, ok := got["md5Checksum"]; ok {
		t.Error("inline download must not grow an md5Checksum field")
	}
	if _, ok := got["output_path"]; ok {
		t.Error("inline download must not include output_path")
	}

	f.MockService.GetFileFunc = func(_ context.Context, fileID string, _ string) (*drive.File, error) {
		return &drive.File{Id: fileID, Name: "big.bin", MimeType: "application/octet-stream", Size: common.DriveMaxFileSize + 1}, nil
	}
	f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
		t.Error("oversized inline download should not fetch the body")
		return nil, errors.New("should not be called")
	}
	res, err = TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
		"file_id": "big1",
	}), f.Deps)
	if err != nil || res == nil || !res.IsError || !strings.Contains(resultText(t, res), "File too large") {
		t.Fatalf("cap result = %s err=%v", resultText(t, res), err)
	}
}

func TestDriveDownloadAPIErrorWritesNothing(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "missing.bin")
	f := NewDriveTestFixtures()
	f.MockService.GetFileFunc = func(_ context.Context, fileID string, _ string) (*drive.File, error) {
		return &drive.File{Id: fileID, Name: "missing.bin", MimeType: "application/octet-stream", Size: 3}, nil
	}
	f.MockService.DownloadFileFunc = func(context.Context, string) (io.ReadCloser, error) {
		return nil, errors.New("boom")
	}
	res, err := TestableDriveDownload(t.Context(), common.CreateMCPRequest(map[string]any{
		"file_id":     "missing1",
		"output_path": out,
	}), f.Deps)
	if err != nil || res == nil || !res.IsError || !strings.Contains(resultText(t, res), "boom") {
		t.Fatalf("result = %s err=%v", resultText(t, res), err)
	}
	assertDirEmpty(t, dir)
}

func TestDriveDownloadRegistersOutputPath(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	RegisterTools(s)
	tools, err := common.ListServerTools(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	var tool *mcp.Tool
	for _, candidate := range tools {
		if candidate.Name == "drive_download" {
			tool = candidate
			break
		}
	}
	if tool == nil {
		t.Fatal("drive_download not registered")
	}
	props := common.SchemaProperties(tool.InputSchema)
	out, ok := props["output_path"].(map[string]any)
	if !ok || out["type"] != "string" {
		t.Fatalf("output_path schema = %#v", props["output_path"])
	}
	for _, req := range common.SchemaRequired(tool.InputSchema) {
		if req == "output_path" {
			t.Fatal("output_path must be optional")
		}
	}
	foundFileID := false
	for _, req := range common.SchemaRequired(tool.InputSchema) {
		if req == "file_id" {
			foundFileID = true
		}
	}
	if !foundFileID {
		t.Fatal("file_id must stay required")
	}
	if !strings.Contains(tool.Description, "output_path") || !strings.Contains(tool.Description, "10MB") {
		t.Fatalf("description = %s", tool.Description)
	}
}
