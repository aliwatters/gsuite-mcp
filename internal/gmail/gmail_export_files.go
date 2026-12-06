package gmail

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/api/gmail/v1"
)

const (
	exportManifestName    = "MANIFEST.json"
	exportManifestTmpName = "MANIFEST.json.tmp"
	exportIndexName       = "index.jsonl"
	exportMessagesDir     = "messages"
	exportUndatedDir      = "undated"
	exportManifestFormat  = "gsuite-mcp/gmail-export"
	exportManifestVersion = 1
)

// === Output directory ===

// resolveExportOutputDir validates and normalizes output_dir. It must be
// absolute (or ~-prefixed) and must not contain ".." segments.
func resolveExportOutputDir(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", errors.New("output_dir contains an invalid NUL byte")
	}
	for _, seg := range strings.Split(filepath.ToSlash(raw), "/") {
		if seg == ".." {
			return "", errors.New("output_dir must not contain '..' path segments")
		}
	}
	expanded, err := expandUserPath(raw)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(expanded) {
		return "", errors.New("output_dir must be an absolute path (or start with ~/)")
	}
	cleaned := filepath.Clean(expanded)
	if filepath.Dir(cleaned) == cleaned {
		return "", errors.New("output_dir must not be a filesystem root")
	}
	return cleaned, nil
}

// precheckExportOutputDir fails fast, before any Gmail call, when output_dir
// already exists (as anything, including a symlink) or its parent is missing.
// createExportRoot repeats the exclusivity check atomically.
func precheckExportOutputDir(dir string) error {
	if _, err := os.Lstat(dir); err == nil {
		return fmt.Errorf("output_dir %s already exists; gmail_export requires a new directory", dir)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking output_dir %s: %w", dir, err)
	}
	parent := filepath.Dir(dir)
	fi, err := os.Stat(parent)
	if err != nil {
		return fmt.Errorf("parent of output_dir %s is not accessible: %w", parent, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("parent of output_dir %s is not a directory", parent)
	}
	return nil
}

// createExportRoot exclusively creates dir with 0700 permissions and opens it
// as an os.Root so every later write is confined beneath it.
func createExportRoot(dir string) (*os.Root, error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("output_dir %s already exists; gmail_export requires a new directory", dir)
		}
		return nil, fmt.Errorf("creating output_dir %s: %w", dir, err)
	}
	created, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("checking created output_dir %s: %w", dir, err)
	}
	if created.Mode()&fs.ModeSymlink != 0 || !created.IsDir() {
		return nil, fmt.Errorf("output_dir %s was replaced by a non-directory during creation", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("setting permissions on output_dir %s: %w", dir, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("opening output_dir %s: %w", dir, err)
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(created, opened) {
		if cerr := root.Close(); cerr != nil {
			log.Printf("gmail_export: closing output_dir %s: %v", dir, cerr)
		}
		return nil, fmt.Errorf("output_dir %s changed during creation", dir)
	}
	return root, nil
}

// === Confined writer ===

// exportFile is one MANIFEST.json file entry.
type exportFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// exportWriter writes files beneath an os.Root. It is used from one goroutine.
type exportWriter struct {
	root *os.Root
	dirs map[string]bool
}

func newExportWriter(root *os.Root) *exportWriter {
	return &exportWriter{root: root, dirs: make(map[string]bool)}
}

// ensureDir creates rel (slash-separated) and its parents with 0700.
func (w *exportWriter) ensureDir(rel string) error {
	if rel == "." || rel == "" || w.dirs[rel] {
		return nil
	}
	if err := w.ensureDir(path.Dir(rel)); err != nil {
		return err
	}
	if err := w.root.Mkdir(rel, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("creating %s: %w", rel, err)
	}
	fi, err := w.root.Lstat(rel)
	if err != nil {
		return fmt.Errorf("checking %s: %w", rel, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s exists and is not a directory", rel)
	}
	if err := w.root.Chmod(rel, 0o700); err != nil {
		return fmt.Errorf("setting permissions on %s: %w", rel, err)
	}
	w.dirs[rel] = true
	return nil
}

// writeExclusive creates rel with 0600 permissions (failing if it exists),
// writes data, syncs, and returns the size and SHA-256 of the bytes written.
func (w *exportWriter) writeExclusive(rel string, data []byte) (exportFile, error) {
	if err := w.ensureDir(path.Dir(rel)); err != nil {
		return exportFile{}, err
	}
	f, err := w.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return exportFile{}, fmt.Errorf("creating %s: %w", rel, err)
	}
	n, writeErr := f.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = fmt.Errorf("short write: %d of %d bytes", n, len(data))
	}
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = w.root.Chmod(rel, 0o600)
	}
	if writeErr != nil {
		if rmErr := w.root.Remove(rel); rmErr != nil {
			log.Printf("gmail_export: removing partial file %s: %v", rel, rmErr)
		}
		return exportFile{}, fmt.Errorf("writing %s: %w", rel, writeErr)
	}
	sum := sha256.Sum256(data[:n])
	return exportFile{Path: rel, Size: int64(n), SHA256: hex.EncodeToString(sum[:])}, nil
}

// publish writes data to a temporary name and renames it into place, so rel
// either does not exist or is complete.
func (w *exportWriter) publish(rel, tmp string, data []byte) error {
	if _, err := w.writeExclusive(tmp, data); err != nil {
		return err
	}
	if err := w.root.Rename(tmp, rel); err != nil {
		if rmErr := w.root.Remove(tmp); rmErr != nil {
			log.Printf("gmail_export: removing %s: %v", tmp, rmErr)
		}
		return fmt.Errorf("publishing %s: %w", rel, err)
	}
	d, err := w.root.Open(".")
	if err != nil {
		log.Printf("gmail_export: opening output_dir to sync after publishing %s: %v", rel, err)
		return nil
	}
	if err := d.Sync(); err != nil {
		log.Printf("gmail_export: syncing output_dir after publishing %s: %v", rel, err)
	}
	if err := d.Close(); err != nil {
		log.Printf("gmail_export: closing output_dir after publishing %s: %v", rel, err)
	}
	return nil
}

// === Export run ===

// exportIndexEntry is one deterministic index.jsonl line.
type exportIndexEntry struct {
	ID           string   `json:"id"`
	ThreadID     string   `json:"thread_id"`
	InternalDate int64    `json:"internal_date"`
	Labels       []string `json:"labels"`
	Path         string   `json:"path"`
	Size         int64    `json:"size"`
	SHA256       string   `json:"sha256"`
}

// exportManifest is MANIFEST.json, the completion marker.
type exportManifest struct {
	Format           string       `json:"format"`
	Version          int          `json:"version"`
	CreatedAt        string       `json:"created_at"`
	Query            string       `json:"query,omitempty"`
	MessageIDs       []string     `json:"message_ids,omitempty"`
	ThreadIDs        []string     `json:"thread_ids,omitempty"`
	ExpandThreads    bool         `json:"expand_threads"`
	IncludeSpamTrash bool         `json:"include_spam_trash"`
	MessageCount     int          `json:"message_count"`
	FileCount        int          `json:"file_count"`
	SizeBytes        int64        `json:"size_bytes"`
	Files            []exportFile `json:"files"`
}

// exportSummary is the tool result: counts and metadata only, no mail content.
type exportSummary struct {
	outputDir        string
	discovered       int
	skippedSpamTrash int
	written          int
	bytesWritten     int64
	earliest         int64
	latest           int64
	manifestPath     string
	errors           []exportItemError
}

func (s *exportSummary) complete() bool {
	return len(s.errors) == 0 && s.manifestPath != ""
}

func (s *exportSummary) toMap() map[string]any {
	errs := s.errors
	truncated := false
	if len(errs) > exportMaxReportedErrors {
		errs, truncated = errs[:exportMaxReportedErrors], true
	}
	if errs == nil {
		errs = []exportItemError{}
	}
	m := map[string]any{
		"complete":                 s.complete(),
		"output_dir":               s.outputDir,
		"discovered_count":         s.discovered,
		"exported_count":           s.written,
		"skipped_spam_trash_count": s.skippedSpamTrash,
		"bytes_written":            s.bytesWritten,
		"error_count":              len(s.errors),
		"errors":                   errs,
		"errors_truncated":         truncated,
	}
	if s.manifestPath != "" {
		m["manifest_path"] = s.manifestPath
	} else {
		m["note"] = "export incomplete: MANIFEST.json was not published; treat the directory as a partial archive"
	}
	if s.written > 0 && s.latest > 0 {
		m["date_range"] = map[string]string{
			"earliest": time.UnixMilli(s.earliest).UTC().Format(time.RFC3339),
			"latest":   time.UnixMilli(s.latest).UTC().Format(time.RFC3339),
		}
	}
	return m
}

func (s *exportSummary) fail(id, op string, err error) {
	reason := sanitizeExportError(err)
	log.Printf("gmail_export: %s failed id=%s: %s", op, id, reason)
	s.errors = append(s.errors, exportItemError{ID: id, Op: op, Error: reason})
}

// exportFetched is one raw fetch result handed from a worker to the writer.
type exportFetched struct {
	id   string
	msg  *gmail.Message
	data []byte
	op   string
	err  error
}

// runExport fetches every discovered message (bounded concurrency) and writes
// it, then writes index.jsonl and publishes MANIFEST.json only when discovery
// and every write succeeded.
func runExport(ctx context.Context, svc GmailService, opts exportOptions, disc *exportDiscovery, w *exportWriter) *exportSummary {
	summary := &exportSummary{
		outputDir:        opts.outputDir,
		skippedSpamTrash: disc.skippedSpamTrash,
		errors:           append([]exportItemError(nil), disc.errors...),
	}

	var ids []string
	for _, id := range disc.sortedIDs() {
		if !isArchiveSafeID(id) {
			summary.fail(id, "validate", exportLocalError("Gmail ID is not archive-safe; refusing to use it as a file name"))
			continue
		}
		ids = append(ids, id)
	}
	summary.discovered = len(disc.candidates)

	jobs := make(chan string)
	results := make(chan exportFetched, exportFetchConcurrency)
	var wg sync.WaitGroup
	for range exportFetchConcurrency {
		wg.Go(func() {
			for id := range jobs {
				results <- fetchRawMessage(ctx, svc, id)
			}
		})
	}
	go func() {
		defer close(jobs)
		for _, id := range ids {
			select {
			case jobs <- id:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	var index []exportIndexEntry
	var files []exportFile
	processed := 0
	for r := range results {
		processed++
		if r.err != nil {
			summary.fail(r.id, r.op, r.err)
			continue
		}
		rel := exportMessagePath(r.id, r.msg.InternalDate)
		file, err := w.writeExclusive(rel, r.data)
		if err != nil {
			log.Printf("gmail_export: write failed id=%s: %v", r.id, err)
			summary.errors = append(summary.errors, exportItemError{ID: r.id, Op: "write", Error: "failed to write message file"})
			continue
		}
		files = append(files, file)
		labels := slices.Clone(r.msg.LabelIds)
		slices.Sort(labels)
		if labels == nil {
			labels = []string{}
		}
		threadID := r.msg.ThreadId
		if threadID == "" {
			threadID = disc.candidates[r.id].threadID
		}
		index = append(index, exportIndexEntry{
			ID:           r.id,
			ThreadID:     threadID,
			InternalDate: r.msg.InternalDate,
			Labels:       labels,
			Path:         file.Path,
			Size:         file.Size,
			SHA256:       file.SHA256,
		})
		summary.written++
		summary.bytesWritten += file.Size
		if d := r.msg.InternalDate; d > 0 {
			if summary.earliest == 0 || d < summary.earliest {
				summary.earliest = d
			}
			if d > summary.latest {
				summary.latest = d
			}
		}
	}
	if unfetched := len(ids) - processed; unfetched > 0 {
		summary.fail("", "fetch", exportLocalError(fmt.Sprintf("export interrupted (%s): %d message(s) were not fetched", sanitizeExportError(ctx.Err()), unfetched)))
	}

	if len(summary.errors) > 0 {
		log.Printf("gmail_export: export incomplete output_dir=%s errors=%d written=%d; MANIFEST.json not published", opts.outputDir, len(summary.errors), summary.written)
		return summary
	}
	if err := ctx.Err(); err != nil {
		summary.fail("", "export", err)
		return summary
	}

	if err := publishExportManifest(w, opts, index, files, summary); err != nil {
		log.Printf("gmail_export: finalizing output_dir=%s: %v", opts.outputDir, err)
		summary.errors = append(summary.errors, exportItemError{Op: "manifest", Error: "failed to write index.jsonl or MANIFEST.json"})
	}
	return summary
}

// fetchRawMessage fetches one message in raw format and decodes its RFC 822
// bytes verbatim.
func fetchRawMessage(ctx context.Context, svc GmailService, id string) exportFetched {
	if err := ctx.Err(); err != nil {
		return exportFetched{id: id, op: "fetch", err: err}
	}
	msg, err := exportWithRetry(ctx, "fetch", id, func() (*gmail.Message, error) {
		return svc.GetMessage(ctx, id, "raw")
	})
	if err != nil {
		return exportFetched{id: id, op: "fetch", err: err}
	}
	if msg == nil {
		return exportFetched{id: id, op: "fetch", err: exportLocalError("Gmail returned no message")}
	}
	if msg.Id != "" && msg.Id != id {
		return exportFetched{id: id, op: "fetch", err: exportLocalError("Gmail returned a different message id than requested")}
	}
	// decodeGmailAttachmentData maps "" to an empty body; an empty raw
	// payload is a failure here, never an empty .eml.
	if strings.TrimSpace(msg.Raw) == "" {
		return exportFetched{id: id, op: "decode", err: exportLocalError("Gmail returned no raw RFC 822 payload")}
	}
	data, err := decodeGmailAttachmentData(msg.Raw)
	if err != nil {
		return exportFetched{id: id, op: "decode", err: exportLocalError("raw payload is not valid base64url")}
	}
	if len(data) == 0 {
		return exportFetched{id: id, op: "decode", err: exportLocalError("raw payload decoded to zero bytes")}
	}
	return exportFetched{id: id, msg: msg, data: data}
}

// exportMessagePath returns messages/<UTC YYYY>/<id>.eml for an
// archive-safe ID.
func exportMessagePath(id string, internalDateMillis int64) string {
	year := exportUndatedDir
	if internalDateMillis > 0 {
		year = time.UnixMilli(internalDateMillis).UTC().Format("2006")
	}
	return path.Join(exportMessagesDir, year, id+".eml")
}

// publishExportManifest writes index.jsonl, then publishes MANIFEST.json last.
func publishExportManifest(w *exportWriter, opts exportOptions, index []exportIndexEntry, files []exportFile, summary *exportSummary) error {
	slices.SortFunc(index, func(a, b exportIndexEntry) int { return strings.Compare(a.ID, b.ID) })
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, entry := range index {
		if err := enc.Encode(entry); err != nil {
			return fmt.Errorf("encoding index entry %s: %w", entry.ID, err)
		}
	}
	indexFile, err := w.writeExclusive(exportIndexName, buf.Bytes())
	if err != nil {
		return err
	}

	files = append(slices.Clone(files), indexFile)
	slices.SortFunc(files, func(a, b exportFile) int { return strings.Compare(a.Path, b.Path) })
	var total int64
	for _, f := range files {
		total += f.Size
	}
	manifest := exportManifest{
		Format:           exportManifestFormat,
		Version:          exportManifestVersion,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		Query:            opts.query,
		MessageIDs:       opts.messageIDs,
		ThreadIDs:        opts.threadIDs,
		ExpandThreads:    opts.expandThreads,
		IncludeSpamTrash: opts.includeSpamTrash,
		MessageCount:     len(index),
		FileCount:        len(files),
		SizeBytes:        total,
		Files:            files,
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding manifest: %w", err)
	}
	data = append(data, '\n')
	if err := w.publish(exportManifestName, exportManifestTmpName, data); err != nil {
		return err
	}
	summary.manifestPath = filepath.Join(opts.outputDir, exportManifestName)
	return nil
}
