package drive

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/drive/v3"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const (
	// md5NoteMatchesDrive is returned when the MD5 of the bytes written matches Drive.
	md5NoteMatchesDrive = "md5_checksum matches Drive md5Checksum"
	// md5NoteComputedOnly is returned when Drive has no checksum (typical of Workspace exports).
	// The MD5 is still computed over the bytes written to output_path; it is not compared to Drive.
	md5NoteComputedOnly = "md5_checksum is the MD5 of the bytes written to output_path; Drive reported no md5Checksum, so no Drive-side comparison was performed"
)

// validateNewOutputPath checks that outputPath is a new absolute file path.
// The parent must exist as a real directory (not a symlink). The target must not
// exist as a file, directory, or symlink. Nothing is created.
func validateNewOutputPath(outputPath string) (string, error) {
	if strings.ContainsRune(outputPath, 0) {
		return "", fmt.Errorf("output_path contains a NUL byte")
	}
	for _, seg := range strings.Split(filepath.ToSlash(outputPath), "/") {
		if seg == ".." {
			return "", fmt.Errorf("output_path %q must not contain \"..\" path segments", outputPath)
		}
	}
	if !filepath.IsAbs(outputPath) {
		return "", fmt.Errorf("output_path %q must be an absolute path", outputPath)
	}

	cleaned := filepath.Clean(outputPath)
	parent := filepath.Dir(cleaned)
	if parent == cleaned {
		return "", fmt.Errorf("output_path %q must be a file path inside an existing directory", cleaned)
	}
	if err := rejectSymlinkParent(cleaned, parent); err != nil {
		return "", err
	}

	info, err := os.Lstat(cleaned)
	if err == nil {
		return "", fmt.Errorf("output_path %q already exists as a %s; refusing to overwrite", cleaned, pathKind(info))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("output_path %q: %w", cleaned, err)
	}
	return cleaned, nil
}

// rejectSymlinkParent reports whether parent is missing, not a directory, or a symlink.
// A symlink parent is a traversal trap: creating a file there would write through the link.
// Intermediate symlinks such as macOS /var and /tmp are followed by the OS and are not rejected.
func rejectSymlinkParent(outputPath, parent string) error {
	info, err := os.Lstat(parent)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("output_path %q: parent directory %q does not exist", outputPath, parent)
		}
		return fmt.Errorf("output_path %q: parent directory %q: %w", outputPath, parent, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("output_path %q: parent directory %q is a symlink", outputPath, parent)
	}
	if !info.IsDir() {
		return fmt.Errorf("output_path %q: parent %q is not a directory", outputPath, parent)
	}
	return nil
}

func pathKind(info os.FileInfo) string {
	if info.Mode()&os.ModeSymlink != 0 {
		return "symlink"
	}
	if info.IsDir() {
		return "directory"
	}
	if info.Mode().IsRegular() {
		return "file"
	}
	return "non-regular file"
}

// streamReaderToFile copies r to a temporary sibling of outputPath, hashing MD5
// while writing so the body is not buffered in memory. On success the temp file
// is published with a no-clobber hard link and the temp name is removed.
// On any error the temp file is removed and outputPath is left untouched.
// Callers should pass a path already accepted by validateNewOutputPath.
// drive_sync_dir replaces existing files with streamReaderAtomic instead.
func streamReaderToFile(r io.Reader, outputPath string) (size int64, md5Hex string, err error) {
	if r == nil {
		return 0, "", fmt.Errorf("writing %q: empty response body", outputPath)
	}
	if !filepath.IsAbs(outputPath) {
		return 0, "", fmt.Errorf("output_path %q must be an absolute path", outputPath)
	}
	dir := filepath.Dir(outputPath)
	if err := rejectSymlinkParent(outputPath, dir); err != nil {
		return 0, "", err
	}

	tmp, err := os.CreateTemp(dir, ".drive-download-*")
	if err != nil {
		return 0, "", fmt.Errorf("creating temporary file for %q: %w", outputPath, err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				log.Printf("drive: removing temporary download %q: %v", tmpName, rmErr)
			}
		}
	}()

	hash := md5.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), r)
	if err != nil {
		return 0, "", fmt.Errorf("writing %q: %w", outputPath, err)
	}
	if err := tmp.Sync(); err != nil {
		return 0, "", fmt.Errorf("syncing temporary file for %q: %w", outputPath, err)
	}
	if err := tmp.Close(); err != nil {
		return 0, "", fmt.Errorf("closing temporary file for %q: %w", outputPath, err)
	}

	info, err := os.Lstat(tmpName)
	if err != nil {
		return 0, "", fmt.Errorf("checking temporary file for %q: %w", outputPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return 0, "", fmt.Errorf("temporary file for %q is not a regular file", outputPath)
	}

	if _, err := os.Lstat(outputPath); err == nil {
		return 0, "", fmt.Errorf("output_path %q already exists; refusing to overwrite", outputPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, "", fmt.Errorf("checking output_path %q: %w", outputPath, err)
	}
	if err := os.Link(tmpName, outputPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return 0, "", fmt.Errorf("output_path %q already exists; refusing to overwrite", outputPath)
		}
		return 0, "", fmt.Errorf("publishing %q: %w", outputPath, err)
	}
	if err := os.Remove(tmpName); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("drive: removing temporary download %q after publishing %q: %v", tmpName, outputPath, err)
	}
	committed = true
	return n, hex.EncodeToString(hash.Sum(nil)), nil
}

// streamReaderAtomic copies r to a temporary sibling of outputPath, hashing MD5
// while writing. On success it renames the temp file onto outputPath, replacing
// a regular file when one already exists. A symlink or directory at outputPath
// is refused and left unchanged. When expectedMD5 is non-empty it must match
// the bytes written; a mismatch removes the temp file and leaves outputPath
// untouched. The parent directory must already exist and must not be a symlink.
func streamReaderAtomic(r io.Reader, outputPath, expectedMD5 string) (size int64, md5Hex string, err error) {
	if r == nil {
		return 0, "", fmt.Errorf("writing %q: empty response body", outputPath)
	}
	if !filepath.IsAbs(outputPath) {
		return 0, "", fmt.Errorf("output path %q must be an absolute path", outputPath)
	}
	dir := filepath.Dir(outputPath)
	if err := rejectSymlinkParent(outputPath, dir); err != nil {
		return 0, "", err
	}
	if err := rejectReplaceTarget(outputPath); err != nil {
		return 0, "", err
	}

	tmp, err := os.CreateTemp(dir, ".drive-sync-*")
	if err != nil {
		return 0, "", fmt.Errorf("creating temporary file for %q: %w", outputPath, err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				log.Printf("drive: removing temporary sync file %q: %v", tmpName, rmErr)
			}
		}
	}()

	hash := md5.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), r)
	if err != nil {
		return 0, "", fmt.Errorf("writing %q: %w", outputPath, err)
	}
	if err := tmp.Sync(); err != nil {
		return 0, "", fmt.Errorf("syncing temporary file for %q: %w", outputPath, err)
	}
	if err := tmp.Close(); err != nil {
		return 0, "", fmt.Errorf("closing temporary file for %q: %w", outputPath, err)
	}

	info, err := os.Lstat(tmpName)
	if err != nil {
		return 0, "", fmt.Errorf("checking temporary file for %q: %w", outputPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return 0, "", fmt.Errorf("temporary file for %q is not a regular file", outputPath)
	}

	sum := hex.EncodeToString(hash.Sum(nil))
	if expected := strings.TrimSpace(expectedMD5); expected != "" && !strings.EqualFold(expected, sum) {
		return 0, "", fmt.Errorf("integrity check failed for %q: Drive md5Checksum %q does not match MD5 %q of the bytes written", outputPath, expected, sum)
	}
	if err := rejectSymlinkParent(outputPath, dir); err != nil {
		return 0, "", err
	}
	if err := rejectReplaceTarget(outputPath); err != nil {
		return 0, "", err
	}
	if err := os.Rename(tmpName, outputPath); err != nil {
		return 0, "", fmt.Errorf("publishing %q: %w", outputPath, err)
	}
	committed = true
	return n, sum, nil
}

// rejectReplaceTarget allows a missing path or a regular file. Symlinks are
// not replaced, because replacing one would drop the link, and directories
// are not files this sync can overwrite.
func rejectReplaceTarget(outputPath string) error {
	info, err := os.Lstat(outputPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking %q: %w", outputPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to replace symlink %q", outputPath)
	}
	if info.IsDir() {
		return fmt.Errorf("refusing to replace directory %q", outputPath)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to replace non-regular file %q", outputPath)
	}
	return nil
}

// finishStreamedDownload builds the output_path result. When Drive's md5Checksum
// is non-empty it must match the MD5 of the bytes written; a mismatch deletes
// outputPath and returns an error. When Drive has no checksum (Workspace exports),
// the computed MD5 is still returned and md5_note says it was not compared.
func finishStreamedDownload(file *drive.File, exportMimeType, outputPath string, size int64, sum string) (*mcp.CallToolResult, error) {
	driveMD5 := strings.TrimSpace(file.Md5Checksum)
	if driveMD5 != "" && !strings.EqualFold(driveMD5, sum) {
		msg := fmt.Sprintf("integrity check failed for %q: Drive md5Checksum %q does not match MD5 %q of the bytes written to output_path", outputPath, driveMD5, sum)
		if rmErr := os.Remove(outputPath); rmErr != nil {
			msg = fmt.Sprintf("%s; failed to remove %q: %v", msg, outputPath, rmErr)
		}
		return common.NewToolResultError(msg), nil
	}

	note := md5NoteMatchesDrive
	if driveMD5 == "" {
		note = md5NoteComputedOnly
	}
	result := map[string]any{
		"file_id":      file.Id,
		"id":           file.Id,
		"name":         file.Name,
		"mime_type":    file.MimeType,
		"size":         size,
		"md5_checksum": sum,
		"md5Checksum":  sum, // deprecated alias of md5_checksum
		"output_path":  outputPath,
		"md5_note":     note,
	}
	if exportMimeType != "" {
		result["exported_as"] = exportMimeType
	}
	return common.MarshalToolResult(result)
}
