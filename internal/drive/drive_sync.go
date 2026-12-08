package drive

import (
	"cmp"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"math/rand/v2"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

const driveSyncDirDescription = `Sync a local directory with one Drive folder in an explicit direction. "up" treats the local directory as the source of truth and creates, updates, or server-side moves files in Drive. "down" treats the Drive folder as the source of truth and creates or updates local files. Direction is required; there is no bidirectional sync.

Unchanged files are skipped when Drive md5Checksum matches a streaming local MD5, or when Drive has no checksum and size plus modification time match (within 2 seconds). include and exclude are optional lists of relative POSIX globs. A pattern with no wildcard matches that path and everything under it. A wildcard pattern uses path.Match against the relative path, and also against the base name when the pattern has no slash. exclude wins. Filtered paths are skipped and are never deleted.

dry_run (default false) returns the plan and planned_bytes without writing. delete_extraneous (default false) must be true before anything is removed. Up trashes extraneous Drive files and empty in-scope folders with UpdateFile trashed=true and never calls permanent delete. Down removes extraneous regular files strictly inside local_dir, then empty directories. Symlinks are skipped with a warning and are never followed, uploaded, or used as deletion targets. Google Workspace files (every application/vnd.google-apps.* type except folders) are skipped with a warning in both directions and are never trashed. concurrency is an integer from 1 to 8 (default 4). Transient Drive rate limits and 5xx responses are retried with backoff.`

const (
	actionCreated  = "created"
	actionUpdated  = "updated"
	actionMoved    = "moved"
	actionTrashed  = "trashed"
	actionDeleted  = "deleted"
	actionSkipped  = "skipped_unchanged"
	actionFiltered = "skipped_filtered"
	actionWarning  = "warning"
	actionFailed   = "failed"

	driveFolderMIME  = "application/vnd.google-apps.folder"
	syncListFields   = "nextPageToken,files(id,name,mimeType,size,md5Checksum,modifiedTime,parents,trashed,driveId)"
	syncFolderFields = "id,name,mimeType,trashed"

	defaultSyncConcurrency = 4
	maxSyncConcurrency     = 8
	syncMaxAttempts        = 5
	syncPageSize           = 1000
	maxListPages           = 10000
	modTimeSkew            = 2 * time.Second
)

// driveFolderInURL extracts a folder id from Drive URLs such as
// https://drive.google.com/drive/folders/FOLDER_ID or .../u/0/folders/FOLDER_ID.
var driveFolderInURL = regexp.MustCompile(`/folders/([a-zA-Z0-9_-]+)`)

type retrySleepCtxKey struct{}

type syncRequest struct {
	direction   string
	localDir    string
	folderID    string
	include     []string
	exclude     []string
	dryRun      bool
	deleteExtra bool
	concurrency int
}

type syncFileAction struct {
	RelativePath string `json:"relative_path"`
	Action       string `json:"action"`
	FileID       string `json:"file_id,omitempty"`
	Size         int64  `json:"size"`
	Reason       string `json:"reason,omitempty"`
	Error        string `json:"error,omitempty"`
}

type syncSummary struct {
	Created          int   `json:"created"`
	Updated          int   `json:"updated"`
	Moved            int   `json:"moved"`
	Trashed          int   `json:"trashed"`
	Deleted          int   `json:"deleted"`
	SkippedUnchanged int   `json:"skipped_unchanged"`
	SkippedFiltered  int   `json:"skipped_filtered"`
	Warnings         int   `json:"warnings"`
	Failed           int   `json:"failed"`
	PlannedBytes     int64 `json:"planned_bytes"`
	TransferredBytes int64 `json:"transferred_bytes"`
}

type syncOutcome struct {
	Direction        string           `json:"direction"`
	DryRun           bool             `json:"dry_run"`
	DeleteExtraneous bool             `json:"delete_extraneous"`
	LocalDir         string           `json:"local_dir"`
	DriveFolderID    string           `json:"drive_folder_id"`
	Summary          syncSummary      `json:"summary"`
	Actions          []syncFileAction `json:"actions"`
	Warnings         []string         `json:"warnings"`
}

type mutation struct {
	kind     string
	rel      string
	fromRel  string
	srcName  string
	size     int64
	fileID   string
	reason   string
	abs      string
	mod      time.Time
	md5      string
	modified string
	parents  []string
	isDir    bool
}

type syncPlan struct {
	dirIDs           map[string]string
	dirCreates       []mutation
	moves            []mutation
	writes           []mutation
	fileTrashes      []mutation
	dirTrashes       []mutation
	localDirs        []mutation
	localFileDeletes []mutation
	localDirDeletes  []mutation
}

type remoteEntry struct {
	id       string
	name     string
	rel      string
	mime     string
	size     int64
	md5      string
	modified string
	parents  []string
}

type remoteTree struct {
	files    map[string]*remoteEntry
	dirs     map[string]*remoteEntry
	pinned   map[string]bool
	warnings []pathNote
}

type localFile struct {
	rel      string
	abs      string
	size     int64
	mod      time.Time
	hashOnce sync.Once
	hash     string
	hashErr  error
}

type localTree struct {
	files    map[string]*localFile
	dirs     map[string]bool
	links    map[string]bool // symlinks and paths that could not be read; never synced or removed
	warnings []pathNote
	failures []pathNote
}

type pathNote struct {
	rel string
	msg string
}

type recorder struct {
	mu          sync.Mutex
	actions     []syncFileAction
	warnings    []string
	transferred int64
}

type syncEngine struct {
	ctx          context.Context
	srv          DriveService
	req          syncRequest
	rec          *recorder
	plannedBytes int64
	failedFrom   map[string]bool
}

type none struct{}

// TestableDriveSyncDir syncs a local directory and a Drive folder in one direction.
func TestableDriveSyncDir(ctx context.Context, request *mcp.CallToolRequest, deps *DriveHandlerDeps) (*mcp.CallToolResult, error) {
	args := common.Args(request)
	if args == nil {
		args = map[string]any{}
	}
	req, errResult := parseSyncRequest(args)
	if errResult != nil {
		return errResult, nil
	}
	root, err := inspectLocalRoot(req.localDir, req.direction)
	if err != nil {
		return common.NewToolResultError(err.Error()), nil
	}
	req.localDir = root

	srv, errResult, ok := ResolveDriveServiceOrError(ctx, request, deps)
	if !ok {
		return errResult, nil
	}
	eng := &syncEngine{ctx: ctx, srv: srv, req: req, rec: &recorder{}}
	out, errResult := eng.run()
	if errResult != nil {
		return errResult, nil
	}
	return common.MarshalToolResult(out)
}

func (e *syncEngine) run() (*syncOutcome, *mcp.CallToolResult) {
	folder, err := driveRetry(e.ctx, "get folder "+e.req.folderID, func() (*drive.File, error) {
		return e.srv.GetFile(e.ctx, e.req.folderID, syncFolderFields)
	})
	if err != nil {
		log.Printf("drive: sync folder lookup %q failed: %v", e.req.folderID, err)
		return nil, common.NewToolResultError(fmt.Sprintf("Drive folder %q: %v", e.req.folderID, err))
	}
	if folder.Trashed {
		return nil, common.NewToolResultError(fmt.Sprintf("drive_folder_id %q is in the trash", e.req.folderID))
	}
	if folder.MimeType != driveFolderMIME {
		got := folder.MimeType
		if got == "" {
			got = "unknown type"
		}
		return nil, common.NewToolResultError(fmt.Sprintf("drive_folder_id %q is %s, not a folder", e.req.folderID, got))
	}

	tree, err := listRemoteTree(e.ctx, e.srv, e.req.folderID)
	if err != nil {
		log.Printf("drive: sync list %q failed: %v", e.req.folderID, err)
		return nil, common.NewToolResultError(err.Error())
	}
	for _, note := range tree.warnings {
		e.rec.warn(note.rel, note.msg)
	}

	local, err := walkLocal(e.req.localDir)
	if err != nil {
		log.Printf("drive: sync walk %q failed: %v", e.req.localDir, err)
		return nil, common.NewToolResultError(err.Error())
	}
	for _, note := range local.warnings {
		e.rec.warn(note.rel, note.msg)
	}
	for _, note := range local.failures {
		e.rec.fail(note.rel, errors.New(note.msg))
	}

	var plan *syncPlan
	if e.req.direction == "up" {
		plan = e.planUp(tree, local)
		if err := e.executeUp(plan); err != nil {
			log.Printf("drive: sync up %q failed: %v", e.req.localDir, err)
			return nil, common.NewToolResultError(err.Error())
		}
	} else {
		plan = e.planDown(tree, local)
		if err := e.executeDown(plan); err != nil {
			log.Printf("drive: sync down %q failed: %v", e.req.localDir, err)
			return nil, common.NewToolResultError(err.Error())
		}
	}
	return e.outcome(), nil
}

func parseSyncRequest(args map[string]any) (syncRequest, *mcp.CallToolResult) {
	direction, errResult := requireDirection(args)
	if errResult != nil {
		return syncRequest{}, errResult
	}
	localDir, errResult := common.RequireStringArg(args, "local_dir")
	if errResult != nil {
		return syncRequest{}, errResult
	}
	rawFolder, errResult := common.RequireStringArg(args, "drive_folder_id")
	if errResult != nil {
		return syncRequest{}, errResult
	}
	folderID, err := extractDriveFolderID(rawFolder)
	if err != nil {
		return syncRequest{}, common.NewToolResultError(err.Error())
	}
	include, errResult := parseStringList(args, "include")
	if errResult != nil {
		return syncRequest{}, errResult
	}
	exclude, errResult := parseStringList(args, "exclude")
	if errResult != nil {
		return syncRequest{}, errResult
	}
	dryRun, errResult := parseOptionalBool(args, "dry_run", false)
	if errResult != nil {
		return syncRequest{}, errResult
	}
	deleteExtra, errResult := parseOptionalBool(args, "delete_extraneous", false)
	if errResult != nil {
		return syncRequest{}, errResult
	}
	concurrency, errResult := parseConcurrency(args)
	if errResult != nil {
		return syncRequest{}, errResult
	}
	return syncRequest{
		direction:   direction,
		localDir:    localDir,
		folderID:    folderID,
		include:     include,
		exclude:     exclude,
		dryRun:      dryRun,
		deleteExtra: deleteExtra,
		concurrency: concurrency,
	}, nil
}

func requireDirection(args map[string]any) (string, *mcp.CallToolResult) {
	raw, present := args["direction"]
	if !present || raw == nil {
		return "", common.NewToolResultError("direction parameter is required")
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
		return "", common.NewToolResultError("direction parameter is required")
	}
	direction, errResult := common.ParseEnumArg(args, "direction", "", "up", "down")
	if errResult != nil {
		return "", errResult
	}
	if direction == "" {
		return "", common.NewToolResultError("direction parameter is required")
	}
	return direction, nil
}

func parseOptionalBool(args map[string]any, key string, def bool) (bool, *mcp.CallToolResult) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return def, nil
	}
	b, ok := raw.(bool)
	if !ok {
		return false, common.NewToolResultError(fmt.Sprintf("%s: expected a boolean, got %T", key, raw))
	}
	return b, nil
}

func parseConcurrency(args map[string]any) (int, *mcp.CallToolResult) {
	raw, ok := args["concurrency"]
	if !ok || raw == nil {
		return defaultSyncConcurrency, nil
	}
	var n int
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return 0, common.NewToolResultError("concurrency must be an integer from 1 to 8")
		}
		n = int(v)
	case int:
		n = v
	case int64:
		n = int(v)
	default:
		return 0, common.NewToolResultError(fmt.Sprintf("concurrency: expected a number, got %T", raw))
	}
	if n < 1 || n > maxSyncConcurrency {
		return 0, common.NewToolResultError(fmt.Sprintf("concurrency must be an integer from 1 to 8, got %d", n))
	}
	return n, nil
}

func parseStringList(args map[string]any, key string) ([]string, *mcp.CallToolResult) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil, nil
	}
	var items []string
	switch v := raw.(type) {
	case []string:
		items = slices.Clone(v)
	case []any:
		items = make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, common.NewToolResultError(fmt.Sprintf("%s[%d]: expected a string, got %T", key, i, item))
			}
			items[i] = s
		}
	default:
		return nil, common.NewToolResultError(fmt.Sprintf("%s: expected an array of strings, got %T", key, raw))
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if err := validateGlob(item); err != nil {
			return nil, common.NewToolResultError(fmt.Sprintf("%s: %v", key, err))
		}
		out = append(out, item)
	}
	return out, nil
}

func validateGlob(pattern string) error {
	if pattern == "" || strings.ContainsRune(pattern, 0) || strings.Contains(pattern, `\`) {
		return fmt.Errorf("invalid glob %q", pattern)
	}
	if strings.HasPrefix(pattern, "/") {
		return fmt.Errorf("glob %q must be a relative path", pattern)
	}
	for seg := range strings.SplitSeq(pattern, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid glob %q", pattern)
		}
	}
	if _, err := path.Match(pattern, "x"); err != nil {
		return fmt.Errorf("invalid glob %q: %w", pattern, err)
	}
	return nil
}

func extractDriveFolderID(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("drive_folder_id parameter is required")
	}
	if m := driveFolderInURL.FindStringSubmatch(raw); len(m) == 2 {
		return m[1], nil
	}
	id := common.ExtractGoogleResourceID(raw)
	if strings.ContainsAny(id, "/\\ \t") {
		return "", fmt.Errorf("drive_folder_id must be a Drive folder ID or folder URL, not a path")
	}
	return id, nil
}

func inspectLocalRoot(raw, direction string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("local_dir contains a NUL byte")
	}
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("local_dir %q must be an absolute path", raw)
	}
	cleaned := filepath.Clean(raw)
	if cleaned == string(filepath.Separator) || filepath.Dir(cleaned) == cleaned {
		return "", fmt.Errorf("local_dir %q must be a directory below the filesystem root", raw)
	}
	info, err := os.Lstat(cleaned)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return "", fmt.Errorf("local_dir %q: %w", cleaned, err)
	}
	if !missing {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("local_dir %q is a symlink", cleaned)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("local_dir %q is not a directory", cleaned)
		}
		return cleaned, nil
	}
	if direction == "up" {
		return "", fmt.Errorf("local_dir %q does not exist", cleaned)
	}
	parent := filepath.Dir(cleaned)
	parentInfo, err := os.Stat(parent)
	if err != nil {
		return "", fmt.Errorf("local_dir %q: parent directory %q: %w", cleaned, parent, err)
	}
	if !parentInfo.IsDir() {
		return "", fmt.Errorf("local_dir %q: parent %q is not a directory", cleaned, parent)
	}
	return cleaned, nil
}

func ensureLocalRoot(root string) error {
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(root, 0o755); err != nil {
			return fmt.Errorf("creating local_dir %q: %w", root, err)
		}
		info, err = os.Lstat(root)
	}
	if err != nil {
		return fmt.Errorf("local_dir %q: %w", root, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("local_dir %q is a symlink", root)
	}
	if !info.IsDir() {
		return fmt.Errorf("local_dir %q is not a directory", root)
	}
	return nil
}

func (e *syncEngine) planUp(tree *remoteTree, local *localTree) *syncPlan {
	plan := &syncPlan{dirIDs: map[string]string{"": e.req.folderID}}
	for rel, dir := range tree.dirs {
		plan.dirIDs[rel] = dir.id
	}
	needed := map[string]struct{}{}
	anchored := map[string]bool{}
	var pending []*localFile

	for _, rel := range sortedKeys(local.files) {
		lf := local.files[rel]
		if blockedRel(rel, local.links) {
			continue
		}
		if !pathInScope(rel, e.req.include, e.req.exclude) {
			e.rec.add(syncFileAction{RelativePath: rel, Action: actionFiltered, Size: lf.size, Reason: "excluded by include/exclude"})
			continue
		}
		rem := tree.files[rel]
		if rem != nil && isWorkspaceMIME(rem.mime) {
			e.rec.warn(rel, fmt.Sprintf("skipped Google Workspace file (%s); native documents are not synced or trashed", rem.mime))
			anchored[rem.id] = true
			continue
		}
		if rem != nil {
			same, err := unchanged(lf, rem)
			if err != nil {
				e.rec.fail(rel, err)
				anchored[rem.id] = true
				continue
			}
			if same {
				e.rec.add(syncFileAction{RelativePath: rel, Action: actionSkipped, FileID: rem.id, Size: lf.size, Reason: skipReason(rem)})
				anchored[rem.id] = true
				continue
			}
			e.queueWrite(plan, mutation{
				kind: actionUpdated, rel: rel, size: lf.size, fileID: rem.id, abs: lf.abs, mod: lf.mod,
			})
			anchored[rem.id] = true
			addNeededDir(needed, parentRel(rel), plan.dirIDs)
			continue
		}
		pending = append(pending, lf)
	}

	cands := map[string][]*remoteEntry{}
	extraneous := map[string]*remoteEntry{}
	for _, rel := range sortedKeys(tree.files) {
		rem := tree.files[rel]
		if anchored[rem.id] || blockedRel(rel, local.links) || !pathInScope(rel, e.req.include, e.req.exclude) {
			continue
		}
		if isWorkspaceMIME(rem.mime) {
			e.rec.warn(rel, fmt.Sprintf("skipped Google Workspace file (%s); native documents are not synced or trashed", rem.mime))
			continue
		}
		extraneous[rem.id] = rem
		if rem.md5 != "" {
			cands[md5Key(rem.md5, rem.size)] = append(cands[md5Key(rem.md5, rem.size)], rem)
		}
	}
	for key, list := range cands {
		slices.SortFunc(list, func(a, b *remoteEntry) int { return cmpRel(a.rel, b.rel) })
		cands[key] = list
	}

	for _, lf := range pending {
		sum, err := lf.checksum()
		if err != nil {
			e.rec.fail(lf.rel, err)
			continue
		}
		key := md5Key(sum, lf.size)
		if list := cands[key]; len(list) > 0 {
			src := list[0]
			cands[key] = list[1:]
			delete(extraneous, src.id)
			reason := "moved"
			if parentRel(lf.rel) == parentRel(src.rel) {
				reason = "renamed"
			}
			plan.moves = append(plan.moves, mutation{
				kind: actionMoved, rel: lf.rel, fromRel: src.rel, srcName: src.name,
				size: lf.size, fileID: src.id, abs: lf.abs, reason: reason, parents: slices.Clone(src.parents),
			})
			addNeededDir(needed, parentRel(lf.rel), plan.dirIDs)
			continue
		}
		e.queueWrite(plan, mutation{kind: actionCreated, rel: lf.rel, size: lf.size, abs: lf.abs, mod: lf.mod})
		addNeededDir(needed, parentRel(lf.rel), plan.dirIDs)
	}

	for _, rel := range sortedBoolKeys(local.dirs) {
		if blockedRel(rel, local.links) || !dirInSyncScope(rel, e.req.include, e.req.exclude) {
			continue
		}
		addNeededDir(needed, rel, plan.dirIDs)
	}

	plan.dirCreates = mutationsForDirs(needed)
	if e.req.deleteExtra {
		extras := slices.Collect(maps.Values(extraneous))
		slices.SortFunc(extras, func(a, b *remoteEntry) int { return cmpRel(a.rel, b.rel) })
		for _, rem := range extras {
			plan.fileTrashes = append(plan.fileTrashes, mutation{
				kind: actionTrashed, rel: rem.rel, size: rem.size, fileID: rem.id, reason: "extraneous file",
			})
		}
		plan.dirTrashes = e.remoteDirsToTrash(tree, local, plan)
	}
	return plan
}

func (e *syncEngine) planDown(tree *remoteTree, local *localTree) *syncPlan {
	plan := &syncPlan{dirIDs: map[string]string{}}
	needed := map[string]struct{}{}

	for _, rel := range sortedKeys(tree.files) {
		rem := tree.files[rel]
		if blockedRel(rel, local.links) {
			continue
		}
		if !pathInScope(rel, e.req.include, e.req.exclude) {
			e.rec.add(syncFileAction{RelativePath: rel, Action: actionFiltered, FileID: rem.id, Size: rem.size, Reason: "excluded by include/exclude"})
			continue
		}
		if isWorkspaceMIME(rem.mime) {
			e.rec.warn(rel, fmt.Sprintf("skipped Google Workspace file (%s); native documents are not synced or trashed", rem.mime))
			continue
		}
		lf := local.files[rel]
		kind := actionCreated
		if lf != nil {
			same, err := unchanged(lf, rem)
			if err != nil {
				e.rec.fail(rel, err)
				continue
			}
			if same {
				e.rec.add(syncFileAction{RelativePath: rel, Action: actionSkipped, FileID: relID(rem), Size: rem.size, Reason: skipReason(rem)})
				continue
			}
			kind = actionUpdated
		}
		e.queueWrite(plan, mutation{
			kind: kind, rel: rel, size: rem.size, fileID: rem.id, md5: rem.md5, modified: rem.modified,
		})
		addNeededDir(needed, parentRel(rel), nil)
	}

	for _, rel := range sortedKeys(tree.dirs) {
		if blockedRel(rel, local.links) {
			continue
		}
		if !dirInSyncScope(rel, e.req.include, e.req.exclude) {
			continue
		}
		addNeededDir(needed, rel, nil)
	}
	for rel := range needed {
		if local.dirs[rel] {
			delete(needed, rel)
		}
	}
	plan.localDirs = mutationsForLocalDirs(needed)

	if e.req.deleteExtra {
		for _, rel := range sortedKeys(local.files) {
			if blockedRel(rel, local.links) || !pathInScope(rel, e.req.include, e.req.exclude) {
				continue
			}
			if _, ok := tree.files[rel]; ok {
				continue
			}
			plan.localFileDeletes = append(plan.localFileDeletes, mutation{
				kind: actionDeleted, rel: rel, size: local.files[rel].size, abs: local.files[rel].abs, reason: "extraneous file",
			})
		}
		plan.localDirDeletes = e.localDirsToDelete(tree, local)
	}
	return plan
}

func (e *syncEngine) queueWrite(plan *syncPlan, m mutation) {
	e.plannedBytes += m.size
	plan.writes = append(plan.writes, m)
}

func (e *syncEngine) remoteDirsToTrash(tree *remoteTree, local *localTree, plan *syncPlan) []mutation {
	keep := map[string]bool{}
	movedFrom := map[string]bool{}
	for _, m := range plan.moves {
		movedFrom[m.fromRel] = true
		keepParents(keep, m.rel)
	}
	trashed := map[string]bool{}
	for _, m := range plan.fileTrashes {
		trashed[m.rel] = true
	}
	for _, rem := range tree.files {
		if trashed[rem.rel] || movedFrom[rem.rel] {
			continue
		}
		keepParents(keep, rem.rel)
	}
	for _, m := range plan.writes {
		keepParents(keep, m.rel)
	}
	// A skipped child (duplicate name, unsupported name, or a folder id already
	// visited) is still in Drive. Trashing its parent would trash that child.
	for rel := range tree.pinned {
		keep[rel] = true
		keepParents(keep, rel)
	}
	for rel := range local.dirs {
		if blockedRel(rel, local.links) || !dirInSyncScope(rel, e.req.include, e.req.exclude) {
			continue
		}
		keep[rel] = true
		keepParents(keep, rel)
	}
	var out []mutation
	for _, rel := range sortedKeys(tree.dirs) {
		if keep[rel] || blockedRel(rel, local.links) || excludedPath(rel, e.req.exclude) {
			continue
		}
		if !dirInSyncScope(rel, e.req.include, e.req.exclude) {
			continue
		}
		out = append(out, mutation{
			kind: actionTrashed, rel: rel, fileID: tree.dirs[rel].id, isDir: true, reason: "empty extraneous directory",
		})
	}
	sortMutations(out, true)
	return out
}

func (e *syncEngine) localDirsToDelete(tree *remoteTree, local *localTree) []mutation {
	var out []mutation
	for _, rel := range sortedBoolKeys(local.dirs) {
		if blockedRel(rel, local.links) || excludedPath(rel, e.req.exclude) {
			continue
		}
		if !dirInSyncScope(rel, e.req.include, e.req.exclude) {
			continue
		}
		if _, ok := tree.dirs[rel]; ok {
			continue
		}
		abs, err := localAbs(e.req.localDir, rel)
		if err != nil {
			e.rec.fail(rel, err)
			continue
		}
		out = append(out, mutation{kind: actionDeleted, rel: rel, abs: abs, isDir: true, reason: "empty extraneous directory"})
	}
	sortMutations(out, true)
	return out
}

func (e *syncEngine) executeUp(plan *syncPlan) error {
	if e.req.dryRun {
		e.recordPlan(plan)
		return nil
	}
	e.failedFrom = map[string]bool{}
	dirIDs := maps.Clone(plan.dirIDs)
	failedDirs := map[string]bool{}
	sortMutations(plan.dirCreates, false)
	for _, m := range plan.dirCreates {
		if err := e.ctx.Err(); err != nil {
			e.rec.fail(m.rel, err)
			failedDirs[m.rel] = true
			continue
		}
		if parentFailed(m.rel, failedDirs) {
			e.rec.fail(m.rel, errors.New("parent folder was not created"))
			failedDirs[m.rel] = true
			continue
		}
		id, err := e.createRemoteDir(m.rel, dirIDs)
		if err != nil {
			e.rec.fail(m.rel, err)
			failedDirs[m.rel] = true
			continue
		}
		dirIDs[m.rel] = id
		e.rec.add(syncFileAction{RelativePath: m.rel, Action: actionCreated, FileID: id, Reason: "directory"})
	}
	for _, m := range plan.moves {
		e.performMove(m, dirIDs, failedDirs)
	}
	e.runWrites(plan.writes, dirIDs, failedDirs)
	e.runTrashes(plan.fileTrashes)
	e.runTrashes(plan.dirTrashes)
	return nil
}

func (e *syncEngine) executeDown(plan *syncPlan) error {
	if e.req.dryRun {
		e.recordPlan(plan)
		return nil
	}
	if err := ensureLocalRoot(e.req.localDir); err != nil {
		return err
	}
	failedDirs := map[string]bool{}
	sortMutations(plan.localDirs, false)
	for _, m := range plan.localDirs {
		if err := e.ctx.Err(); err != nil {
			e.rec.fail(m.rel, err)
			failedDirs[m.rel] = true
			continue
		}
		if parentFailed(m.rel, failedDirs) {
			e.rec.fail(m.rel, errors.New("parent directory was not created"))
			failedDirs[m.rel] = true
			continue
		}
		if err := mkdirAllWithin(e.req.localDir, m.rel); err != nil {
			e.rec.fail(m.rel, err)
			failedDirs[m.rel] = true
			continue
		}
		e.rec.add(syncFileAction{RelativePath: m.rel, Action: actionCreated, Reason: "directory"})
	}
	e.runWrites(plan.writes, nil, failedDirs)
	for _, m := range plan.localFileDeletes {
		if err := e.ctx.Err(); err != nil {
			e.rec.fail(m.rel, err)
			continue
		}
		abs := m.abs
		if abs == "" {
			var err error
			abs, err = localAbs(e.req.localDir, m.rel)
			if err != nil {
				e.rec.fail(m.rel, err)
				continue
			}
		}
		if err := removeFileWithin(e.req.localDir, abs); err != nil {
			e.rec.fail(m.rel, err)
			continue
		}
		e.rec.add(syncFileAction{RelativePath: m.rel, Action: actionDeleted, Size: m.size, Reason: m.reason})
	}
	for _, m := range plan.localDirDeletes {
		if err := e.ctx.Err(); err != nil {
			e.rec.fail(m.rel, err)
			continue
		}
		err := removeEmptyDirWithin(e.req.localDir, m.abs)
		if errors.Is(err, errNotEmpty) {
			continue
		}
		if err != nil {
			e.rec.fail(m.rel, err)
			continue
		}
		e.rec.add(syncFileAction{RelativePath: m.rel, Action: actionDeleted, Reason: m.reason})
	}
	return nil
}

func (e *syncEngine) recordPlan(plan *syncPlan) {
	groups := [][]mutation{
		plan.dirCreates, plan.moves, plan.writes, plan.fileTrashes, plan.dirTrashes,
		plan.localDirs, plan.localFileDeletes, plan.localDirDeletes,
	}
	for _, group := range groups {
		for _, m := range group {
			e.rec.add(m.asAction())
		}
	}
}

func (m mutation) asAction() syncFileAction {
	reason := m.reason
	if m.isDir && reason == "" {
		reason = "directory"
	}
	if m.kind == actionMoved && reason == "" {
		reason = "moved"
	}
	return syncFileAction{
		RelativePath: m.rel, Action: m.kind, FileID: m.fileID, Size: m.size, Reason: reason,
	}
}

func (e *syncEngine) createRemoteDir(rel string, dirIDs map[string]string) (string, error) {
	parent := dirIDs[parentRel(rel)]
	if parent == "" {
		return "", fmt.Errorf("parent folder for %q does not exist", rel)
	}
	created, err := driveRetry(e.ctx, "create folder "+rel, func() (*drive.File, error) {
		return e.srv.CreateFile(e.ctx, &drive.File{
			Name:     path.Base(rel),
			MimeType: driveFolderMIME,
			Parents:  []string{parent},
		}, nil)
	})
	if err != nil {
		return "", err
	}
	if created == nil || created.Id == "" {
		return "", fmt.Errorf("Drive did not return an id for folder %q", rel)
	}
	return created.Id, nil
}

func (e *syncEngine) performMove(m mutation, dirIDs map[string]string, failedDirs map[string]bool) {
	fail := func(err error) {
		// The source file is still in its old folder. Keep that folder so a
		// later trash cannot take the file with it.
		e.failedFrom[m.fromRel] = true
		e.rec.fail(m.rel, err)
	}
	if err := e.ctx.Err(); err != nil {
		fail(err)
		return
	}
	if parentFailed(m.rel, failedDirs) {
		fail(errors.New("parent folder was not created"))
		return
	}
	destParent := dirIDs[parentRel(m.rel)]
	if destParent == "" {
		fail(fmt.Errorf("destination folder %q does not exist", parentRel(m.rel)))
		return
	}
	newName := path.Base(m.rel)
	if newName != m.srcName {
		if _, err := driveRetry(e.ctx, "rename "+m.fromRel+" to "+m.rel, func() (*drive.File, error) {
			return e.srv.UpdateFile(e.ctx, m.fileID, &drive.File{Name: newName})
		}); err != nil {
			fail(err)
			return
		}
	}
	reason := "renamed"
	if !slices.Contains(m.parents, destParent) {
		reason = "moved"
		prev := strings.Join(m.parents, ",")
		if _, err := driveRetry(e.ctx, "move "+m.fromRel+" to "+m.rel, func() (*drive.File, error) {
			return e.srv.MoveFile(e.ctx, m.fileID, destParent, prev)
		}); err != nil {
			fail(err)
			return
		}
	}
	e.rec.add(syncFileAction{RelativePath: m.rel, Action: actionMoved, FileID: m.fileID, Size: m.size, Reason: reason})
}

func (e *syncEngine) runWrites(writes []mutation, dirIDs map[string]string, failedDirs map[string]bool) {
	tasks := make([]func(context.Context), len(writes))
	for i, m := range writes {
		tasks[i] = func(ctx context.Context) {
			e.performWrite(ctx, m, dirIDs, failedDirs)
		}
	}
	runBounded(e.ctx, e.req.concurrency, tasks)
}

func (e *syncEngine) performWrite(ctx context.Context, m mutation, dirIDs map[string]string, failedDirs map[string]bool) {
	if err := ctx.Err(); err != nil {
		e.rec.fail(m.rel, err)
		return
	}
	if parentFailed(m.rel, failedDirs) {
		e.rec.fail(m.rel, errors.New("parent directory was not created"))
		return
	}
	if e.req.direction == "up" {
		e.upload(ctx, m, dirIDs)
		return
	}
	e.download(ctx, m)
}

func (e *syncEngine) upload(ctx context.Context, m mutation, dirIDs map[string]string) {
	mod := ""
	if !m.mod.IsZero() {
		mod = m.mod.UTC().Format(time.RFC3339)
	}
	var fileID string
	var err error
	if m.kind == actionUpdated {
		fileID = m.fileID
		_, err = driveRetry(ctx, "update "+m.rel, func() (*drive.File, error) {
			f, openErr := os.Open(m.abs)
			if openErr != nil {
				return nil, openErr
			}
			defer f.Close()
			return e.srv.UpdateFileContent(ctx, m.fileID, &drive.File{ModifiedTime: mod}, f)
		})
	} else {
		parent := dirIDs[parentRel(m.rel)]
		if parent == "" {
			e.rec.fail(m.rel, fmt.Errorf("parent folder for %q does not exist", m.rel))
			return
		}
		var created *drive.File
		created, err = driveRetry(ctx, "upload "+m.rel, func() (*drive.File, error) {
			f, openErr := os.Open(m.abs)
			if openErr != nil {
				return nil, openErr
			}
			defer f.Close()
			return e.srv.CreateFile(ctx, &drive.File{
				Name:         path.Base(m.rel),
				Parents:      []string{parent},
				MimeType:     fileMIME(m.rel),
				ModifiedTime: mod,
			}, f)
		})
		if err == nil {
			if created == nil || created.Id == "" {
				err = fmt.Errorf("Drive did not return an id for %q", m.rel)
			} else {
				fileID = created.Id
			}
		}
	}
	if err != nil {
		e.rec.fail(m.rel, err)
		return
	}
	e.rec.noteTransfer(m.size)
	e.rec.add(syncFileAction{RelativePath: m.rel, Action: m.kind, FileID: fileID, Size: m.size})
}

func (e *syncEngine) download(ctx context.Context, m mutation) {
	abs, err := localAbs(e.req.localDir, m.rel)
	if err != nil {
		e.rec.fail(m.rel, err)
		return
	}
	var written int64
	_, err = driveRetry(ctx, "download "+m.rel, func() (none, error) {
		body, dlErr := e.srv.DownloadFile(ctx, m.fileID)
		if dlErr != nil {
			return none{}, dlErr
		}
		if body == nil {
			return none{}, fmt.Errorf("empty response body")
		}
		defer body.Close()
		n, _, werr := streamReaderAtomic(body, abs, m.md5)
		if werr != nil {
			return none{}, werr
		}
		written = n
		return none{}, nil
	})
	if err != nil {
		e.rec.fail(m.rel, err)
		return
	}
	if ts, ok := parseDriveTime(m.modified); ok {
		if cErr := os.Chtimes(abs, ts, ts); cErr != nil {
			log.Printf("drive: sync set modification time for %q: %v", abs, cErr)
			e.rec.warn(m.rel, fmt.Sprintf("updated content but could not set modification time: %v", cErr))
		}
	}
	e.rec.noteTransfer(written)
	e.rec.add(syncFileAction{RelativePath: m.rel, Action: m.kind, FileID: m.fileID, Size: written})
}

func (e *syncEngine) moveFailedUnder(dir string) bool {
	prefix := dir + "/"
	for rel := range e.failedFrom {
		if rel == dir || strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func (e *syncEngine) runTrashes(items []mutation) {
	tasks := make([]func(context.Context), len(items))
	for i, m := range items {
		tasks[i] = func(ctx context.Context) {
			if err := ctx.Err(); err != nil {
				e.rec.fail(m.rel, err)
				return
			}
			if m.isDir && e.moveFailedUnder(m.rel) {
				e.rec.warn(m.rel, "left in place because a move out of this folder failed")
				return
			}
			if _, err := driveRetry(ctx, "trash "+m.rel, func() (*drive.File, error) {
				return e.srv.UpdateFile(ctx, m.fileID, &drive.File{Trashed: true})
			}); err != nil {
				e.rec.fail(m.rel, err)
				return
			}
			e.rec.add(m.asAction())
		}
	}
	runBounded(e.ctx, e.req.concurrency, tasks)
}

func (r *recorder) add(a syncFileAction) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.actions = append(r.actions, a)
	if a.Action == actionWarning {
		msg := a.Reason
		if a.RelativePath != "" {
			msg = a.RelativePath + ": " + a.Reason
		}
		r.warnings = append(r.warnings, msg)
	}
}

func (r *recorder) warn(rel, reason string) {
	r.add(syncFileAction{RelativePath: rel, Action: actionWarning, Reason: reason})
}

func (r *recorder) fail(rel string, err error) {
	log.Printf("drive: sync %q failed: %v", rel, err)
	r.add(syncFileAction{RelativePath: rel, Action: actionFailed, Error: err.Error()})
}

func (r *recorder) noteTransfer(n int64) {
	if n <= 0 {
		return
	}
	r.mu.Lock()
	r.transferred += n
	r.mu.Unlock()
}

func (e *syncEngine) outcome() *syncOutcome {
	e.rec.mu.Lock()
	actions := slices.Clone(e.rec.actions)
	warnings := slices.Clone(e.rec.warnings)
	transferred := e.rec.transferred
	e.rec.mu.Unlock()
	if actions == nil {
		actions = []syncFileAction{}
	}
	if warnings == nil {
		warnings = []string{}
	}
	slices.SortFunc(actions, func(a, b syncFileAction) int {
		if c := cmpRel(a.RelativePath, b.RelativePath); c != 0 {
			return c
		}
		return cmpRel(a.Action, b.Action)
	})
	slices.Sort(warnings)
	summary := summarize(actions)
	summary.PlannedBytes = e.plannedBytes
	summary.TransferredBytes = transferred
	summary.Warnings = len(warnings)
	return &syncOutcome{
		Direction:        e.req.direction,
		DryRun:           e.req.dryRun,
		DeleteExtraneous: e.req.deleteExtra,
		LocalDir:         e.req.localDir,
		DriveFolderID:    e.req.folderID,
		Summary:          summary,
		Actions:          actions,
		Warnings:         warnings,
	}
}

func summarize(actions []syncFileAction) syncSummary {
	var summary syncSummary
	for _, a := range actions {
		switch a.Action {
		case actionCreated:
			summary.Created++
		case actionUpdated:
			summary.Updated++
		case actionMoved:
			summary.Moved++
		case actionTrashed:
			summary.Trashed++
		case actionDeleted:
			summary.Deleted++
		case actionSkipped:
			summary.SkippedUnchanged++
		case actionFiltered:
			summary.SkippedFiltered++
		case actionWarning:
			summary.Warnings++
		case actionFailed:
			summary.Failed++
		}
	}
	return summary
}

func listRemoteTree(ctx context.Context, srv DriveService, rootID string) (*remoteTree, error) {
	tree := &remoteTree{files: map[string]*remoteEntry{}, dirs: map[string]*remoteEntry{}}
	type queued struct {
		id  string
		rel string
	}
	queue := []queued{{id: rootID, rel: ""}}
	seen := map[string]struct{}{rootID: {}}
	for i := 0; i < len(queue); i++ {
		item := queue[i]
		children, err := listChildren(ctx, srv, item.id)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(children, func(a, b *drive.File) int {
			if c := cmpRel(a.Name, b.Name); c != 0 {
				return c
			}
			return cmpRel(a.Id, b.Id)
		})
		for _, file := range children {
			if file == nil || file.Trashed || file.Id == "" {
				continue
			}
			if !validDriveName(file.Name) {
				tree.pin(item.rel)
				tree.warnings = append(tree.warnings, pathNote{
					rel: file.Name,
					msg: fmt.Sprintf("skipped Drive item %s with unsupported name %q", file.Id, file.Name),
				})
				continue
			}
			rel := file.Name
			if item.rel != "" {
				rel = item.rel + "/" + file.Name
			}
			parents := slices.Clone(file.Parents)
			if len(parents) == 0 {
				parents = []string{item.id}
			}
			entry := &remoteEntry{
				id: file.Id, name: file.Name, rel: rel, mime: file.MimeType,
				size: file.Size, md5: file.Md5Checksum, modified: file.ModifiedTime, parents: parents,
			}
			if file.MimeType == driveFolderMIME {
				if _, ok := seen[file.Id]; ok {
					tree.pin(item.rel)
					tree.warnings = append(tree.warnings, pathNote{rel: rel, msg: fmt.Sprintf("Drive folder id %s is already in the tree and was left unchanged", file.Id)})
					continue
				}
				if _, ok := tree.dirs[rel]; ok {
					tree.pin(item.rel)
					tree.warnings = append(tree.warnings, pathNote{rel: rel, msg: fmt.Sprintf("duplicate Drive folder id %s was left unchanged", file.Id)})
					continue
				}
				seen[file.Id] = struct{}{}
				tree.dirs[rel] = entry
				queue = append(queue, queued{id: file.Id, rel: rel})
				continue
			}
			if _, ok := tree.files[rel]; ok {
				tree.pin(item.rel)
				tree.warnings = append(tree.warnings, pathNote{rel: rel, msg: fmt.Sprintf("duplicate Drive file id %s was left unchanged", file.Id)})
				continue
			}
			tree.files[rel] = entry
		}
	}
	return tree, nil
}

func (tree *remoteTree) pin(rel string) {
	if rel == "" {
		return
	}
	if tree.pinned == nil {
		tree.pinned = map[string]bool{}
	}
	tree.pinned[rel] = true
}

func listChildren(ctx context.Context, srv DriveService, parentID string) ([]*drive.File, error) {
	var all []*drive.File
	seenTokens := map[string]struct{}{}
	token := ""
	for page := 0; ; page++ {
		if page >= maxListPages {
			return nil, fmt.Errorf("listing %s exceeded %d pages", parentID, maxListPages)
		}
		pageToken := token
		resp, err := driveRetry(ctx, "list children of "+parentID, func() (*drive.FileList, error) {
			return srv.ListFiles(ctx, &ListFilesOptions{
				Query:     fmt.Sprintf("'%s' in parents and trashed = false", escapeDriveQueryValue(parentID)),
				PageSize:  syncPageSize,
				PageToken: pageToken,
				Fields:    syncListFields,
				Corpora:   "allDrives",
			})
		})
		if err != nil {
			return nil, fmt.Errorf("listing children of %s: %w", parentID, err)
		}
		if resp == nil {
			return nil, fmt.Errorf("listing children of %s: empty response", parentID)
		}
		all = append(all, resp.Files...)
		if resp.NextPageToken == "" {
			return all, nil
		}
		if _, ok := seenTokens[resp.NextPageToken]; ok {
			return nil, fmt.Errorf("listing %s returned a duplicate page token", parentID)
		}
		seenTokens[resp.NextPageToken] = struct{}{}
		token = resp.NextPageToken
	}
}

func walkLocal(root string) (*localTree, error) {
	tree := &localTree{
		files: map[string]*localFile{},
		dirs:  map[string]bool{},
		links: map[string]bool{},
	}
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return tree, nil
	}
	if err != nil {
		return nil, fmt.Errorf("local_dir %q: %w", root, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("local_dir %q is not a directory", root)
	}
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if p == root {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if err := validateRel(rel); err != nil {
			tree.warnings = append(tree.warnings, pathNote{rel: rel, msg: err.Error()})
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if walkErr != nil {
			// The contents are unknown, so nothing under rel may be treated
			// as extraneous on the other side. Block it like a symlink.
			tree.links[rel] = true
			tree.failures = append(tree.failures, pathNote{rel: rel, msg: walkErr.Error()})
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			tree.links[rel] = true
			tree.warnings = append(tree.warnings, pathNote{rel: rel, msg: "skipped symlink; links are not followed, uploaded, or deleted"})
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			tree.links[rel] = true
			tree.failures = append(tree.failures, pathNote{rel: rel, msg: err.Error()})
			return nil
		}
		if d.IsDir() {
			tree.dirs[rel] = true
			return nil
		}
		if !info.Mode().IsRegular() {
			tree.warnings = append(tree.warnings, pathNote{rel: rel, msg: "skipped non-regular file"})
			return nil
		}
		tree.files[rel] = &localFile{rel: rel, abs: p, size: info.Size(), mod: info.ModTime()}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking %q: %w", root, err)
	}
	return tree, nil
}

func (f *localFile) checksum() (string, error) {
	f.hashOnce.Do(func() {
		f.hash, f.hashErr = hashFile(f.abs)
	})
	return f.hash, f.hashErr
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := md5.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", fmt.Errorf("hashing %s: %w", path, err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func unchanged(local *localFile, remote *remoteEntry) (bool, error) {
	if local.size != remote.size {
		return false, nil
	}
	if remote.md5 != "" {
		sum, err := local.checksum()
		if err != nil {
			return false, err
		}
		return strings.EqualFold(sum, remote.md5), nil
	}
	return modTimeClose(local.mod, remote.modified), nil
}

func skipReason(remote *remoteEntry) string {
	if remote.md5 != "" {
		return "md5 checksum matches"
	}
	return "size and modification time match"
}

func modTimeClose(local time.Time, remote string) bool {
	rt, ok := parseDriveTime(remote)
	if !ok || local.IsZero() {
		return false
	}
	d := local.Sub(rt)
	if d < 0 {
		d = -d
	}
	return d <= modTimeSkew
}

func parseDriveTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339, value); err == nil {
		return ts, true
	}
	return time.Time{}, false
}

func isWorkspaceMIME(mimeType string) bool {
	return strings.HasPrefix(mimeType, "application/vnd.google-apps.") && mimeType != driveFolderMIME
}

func fileMIME(name string) string {
	mt := mime.TypeByExtension(filepath.Ext(name))
	if mt == "" {
		return "application/octet-stream"
	}
	if base, _, ok := strings.Cut(mt, ";"); ok {
		mt = strings.TrimSpace(base)
	}
	if mt == "" {
		return "application/octet-stream"
	}
	return mt
}

func validDriveName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, "/\\\x00")
}

func pathInScope(rel string, includes, excludes []string) bool {
	if excludedPath(rel, excludes) {
		return false
	}
	if len(includes) == 0 {
		return true
	}
	return matchesAny(rel, includes)
}

func dirInSyncScope(rel string, includes, excludes []string) bool {
	if excludedPath(rel, excludes) {
		return false
	}
	if len(includes) == 0 {
		return true
	}
	return matchesAny(rel, includes)
}

func excludedPath(rel string, excludes []string) bool {
	if len(excludes) == 0 || rel == "" || rel == "." {
		return false
	}
	cur := ""
	for seg := range strings.SplitSeq(rel, "/") {
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		if matchesAny(cur, excludes) {
			return true
		}
	}
	return false
}

func matchesAny(rel string, patterns []string) bool {
	for _, pattern := range patterns {
		if globMatch(pattern, rel) {
			return true
		}
	}
	return false
}

func globMatch(pattern, rel string) bool {
	if pattern == rel || (!hasMeta(pattern) && strings.HasPrefix(rel, pattern+"/")) {
		return true
	}
	if ok, err := path.Match(pattern, rel); err == nil && ok {
		return true
	}
	if !strings.Contains(pattern, "/") {
		if ok, err := path.Match(pattern, path.Base(rel)); err == nil && ok {
			return true
		}
	}
	return false
}

func hasMeta(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[")
}

func blockedRel(rel string, links map[string]bool) bool {
	if links[rel] {
		return true
	}
	for p := parentRel(rel); p != ""; p = parentRel(p) {
		if links[p] {
			return true
		}
	}
	return false
}

func parentRel(rel string) string {
	p := path.Dir(rel)
	if p == "." || p == "/" {
		return ""
	}
	return p
}

func keepParents(dst map[string]bool, rel string) {
	for p := parentRel(rel); p != ""; p = parentRel(p) {
		dst[p] = true
	}
}

func parentFailed(rel string, failed map[string]bool) bool {
	for p := parentRel(rel); p != ""; p = parentRel(p) {
		if failed[p] {
			return true
		}
	}
	return false
}

func addNeededDir(needed map[string]struct{}, rel string, known map[string]string) {
	for p := rel; p != ""; p = parentRel(p) {
		if known != nil {
			if _, ok := known[p]; ok {
				return
			}
		}
		if _, ok := needed[p]; ok {
			continue
		}
		needed[p] = struct{}{}
	}
}

func mutationsForDirs(needed map[string]struct{}) []mutation {
	out := make([]mutation, 0, len(needed))
	for rel := range needed {
		out = append(out, mutation{kind: actionCreated, rel: rel, isDir: true, reason: "directory"})
	}
	sortMutations(out, false)
	return out
}

func mutationsForLocalDirs(needed map[string]struct{}) []mutation {
	out := make([]mutation, 0, len(needed))
	for rel := range needed {
		out = append(out, mutation{kind: actionCreated, rel: rel, isDir: true, reason: "directory"})
	}
	sortMutations(out, false)
	return out
}

func sortMutations(ms []mutation, deepFirst bool) {
	slices.SortFunc(ms, func(a, b mutation) int {
		da, db := strings.Count(a.rel, "/"), strings.Count(b.rel, "/")
		if da != db {
			if deepFirst {
				return cmpRelCount(db, da)
			}
			return cmpRelCount(da, db)
		}
		return cmpRel(a.rel, b.rel)
	})
}

func cmpRel(a, b string) int {
	return cmp.Compare(a, b)
}

func cmpRelCount(a, b int) int {
	return cmp.Compare(a, b)
}

func md5Key(sum string, size int64) string {
	return strings.ToLower(sum) + "|" + strconv.FormatInt(size, 10)
}

func relID(rem *remoteEntry) string {
	if rem == nil {
		return ""
	}
	return rem.id
}

func sortedKeys[T any](m map[string]T) []string {
	return slices.Sorted(maps.Keys(m))
}

func sortedBoolKeys(m map[string]bool) []string {
	return slices.Sorted(maps.Keys(m))
}

func validateRel(rel string) error {
	if rel == "" || rel == "." || strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") {
		return fmt.Errorf("invalid relative path %q", rel)
	}
	for seg := range strings.SplitSeq(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid relative path %q", rel)
		}
	}
	return nil
}

func localAbs(root, rel string) (string, error) {
	if err := validateRel(rel); err != nil {
		return "", err
	}
	abs := filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
	back, err := filepath.Rel(root, abs)
	if err != nil {
		return "", err
	}
	if back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes %q", rel, root)
	}
	return abs, nil
}

func mkdirAllWithin(root, rel string) error {
	if err := validateRel(rel); err != nil {
		return err
	}
	cur := root
	for seg := range strings.SplitSeq(rel, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing to use symlink directory %q", cur)
			}
			if !info.IsDir() {
				return fmt.Errorf("%q is not a directory", cur)
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("creating %q: %w", cur, err)
		}
		if mkErr := os.Mkdir(cur, 0o755); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
			return fmt.Errorf("creating %q: %w", cur, mkErr)
		}
		info, err = os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("creating %q: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("refusing to use %q", cur)
		}
	}
	return nil
}

var errNotEmpty = errors.New("directory not empty")

func removeFileWithin(root, abs string) error {
	if err := guardWithin(root, abs); err != nil {
		return err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to delete %q", abs)
	}
	if err := os.Remove(abs); err != nil {
		return fmt.Errorf("deleting %q: %w", abs, err)
	}
	return nil
}

func removeEmptyDirWithin(root, abs string) error {
	root = filepath.Clean(root)
	abs = filepath.Clean(abs)
	if abs == root {
		return fmt.Errorf("refusing to delete local_dir %q", root)
	}
	if err := guardWithin(root, abs); err != nil {
		return err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("refusing to delete %q", abs)
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return errNotEmpty
	}
	if err := os.Remove(abs); err != nil {
		return fmt.Errorf("deleting %q: %w", abs, err)
	}
	return nil
}

func guardWithin(root, abs string) error {
	root = filepath.Clean(root)
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return fmt.Errorf("refusing to touch %q: %w", abs, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("refusing to touch %q outside %q", abs, root)
	}
	cur := root
	for seg := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("refusing to touch %q", abs)
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("checking %q: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to follow symlink %q", cur)
		}
	}
	return nil
}

func driveRetry[T any](ctx context.Context, op string, fn func() (T, error)) (T, error) {
	backoff := 200 * time.Millisecond
	var zero T
	var last error
	for attempt := 1; attempt <= syncMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		value, err := fn()
		if err == nil {
			return value, nil
		}
		last = err
		if attempt == syncMaxAttempts || !retryableDriveError(err) {
			if retryableDriveError(err) {
				log.Printf("drive: %s failed after %d attempts: %v", op, attempt, err)
			}
			return zero, err
		}
		delay := backoff + time.Duration(rand.IntN(100))*time.Millisecond
		log.Printf("drive: retrying %s after transient error (attempt %d/%d, backoff %s): %v", op, attempt, syncMaxAttempts, delay, err)
		if err := retrySleep(ctx, delay); err != nil {
			return zero, err
		}
		if backoff < 8*time.Second {
			backoff *= 2
		}
	}
	return zero, last
}

func retrySleep(ctx context.Context, delay time.Duration) error {
	if fn, ok := ctx.Value(retrySleepCtxKey{}).(func(context.Context, time.Duration) error); ok && fn != nil {
		return fn(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
		return nil
	}
}

func withRetrySleeper(ctx context.Context, fn func(context.Context, time.Duration) error) context.Context {
	return context.WithValue(ctx, retrySleepCtxKey{}, fn)
}

func retryableDriveError(err error) bool {
	gerr, ok := errors.AsType[*googleapi.Error](err)
	if !ok {
		return false
	}
	switch gerr.Code {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	case http.StatusForbidden:
		for _, item := range gerr.Errors {
			if item.Reason == "rateLimitExceeded" || item.Reason == "userRateLimitExceeded" {
				return true
			}
		}
	}
	return false
}

func runBounded(ctx context.Context, n int, tasks []func(context.Context)) {
	if len(tasks) == 0 {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > len(tasks) {
		n = len(tasks)
	}
	jobs := make(chan func(context.Context))
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			for task := range jobs {
				task(ctx)
			}
		})
	}
	for _, task := range tasks {
		jobs <- task
	}
	close(jobs)
	wg.Wait()
}
