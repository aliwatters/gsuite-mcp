package drive

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"
)

// strictFieldsDrive rejects a files.list field mask that selects anything at
// the FileList level other than the fields Drive defines there, the way the
// real API answers "Invalid field selection" with HTTP 400.
type strictFieldsDrive struct {
	*memDrive
}

func (d strictFieldsDrive) ListFiles(ctx context.Context, opts *ListFilesOptions) (*drive.FileList, error) {
	top := opts.Fields
	if i := strings.Index(top, "files("); i >= 0 {
		j := strings.Index(top[i:], ")")
		top = top[:i] + "files" + top[i+j+1:]
	}
	for tok := range strings.SplitSeq(top, ",") {
		switch strings.TrimSpace(tok) {
		case "nextPageToken", "files", "kind", "incompleteSearch", "":
		default:
			return nil, &googleapi.Error{Code: 400, Message: "Invalid field selection " + tok}
		}
	}
	return d.memDrive.ListFiles(ctx, opts)
}

func TestDriveSyncListsThroughFilteredService(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"a.txt": "a"})
	mem := newMemDrive("folder1")
	mem.add("folder1", "a.txt", "text/plain", []byte("a"), "")
	srv := NewFilteredDriveService(strictFieldsDrive{mem}, newTestFilter([]string{"Marketing"}, nil))
	out := callSync(t, t.Context(), srv, upArgs(dir, nil))
	if out.Summary.SkippedUnchanged != 1 || out.Summary.Failed != 0 {
		t.Fatalf("summary = %+v actions %+v", out.Summary, out.Actions)
	}
}
