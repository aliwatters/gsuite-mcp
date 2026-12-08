package drive

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// RegisterTools registers all Drive tools with the MCP server.
func RegisterTools(s *mcp.Server) {
	registerDriveCoreTools(s)
	registerDriveSharingTools(s)
	registerDriveCommentsTools(s)
	registerDriveRevisionsTools(s)
}

// registerDriveCoreTools registers core Drive file operations: search, get, download, upload, list, CRUD.
func registerDriveCoreTools(s *mcp.Server) {
	// drive_search - Search files with query syntax
	s.AddTool(common.NewTool("drive_search",
		common.WithDescription("Search Google Drive files including shared drives. Supports metadata queries like \"name contains 'report'\" and full-text content search with \"fullText contains 'keyword'\" (searches inside PDFs, Docs, Sheets, Slides, Office files). Combine with \"and\"/\"or\" operators. Use file_type for easy filtering by type. Each file includes id and, when Drive provides one, md5_checksum (md5Checksum is a deprecated alias kept for one release)."),
		common.WithString("query", common.Description("Drive search query (optional if name or parent_id is given). Examples: \"name contains 'budget'\", \"fullText contains 'keyword'\" (searches file content), \"fullText contains 'quarterly' and mimeType = 'application/pdf'\"")),
		common.WithString("name", common.Description("Exact file name match (combined with query and parent_id using AND)")),
		common.WithString("parent_id", common.Description("Restrict to direct children of this folder ID")),
		common.WithString("file_type", common.Description("Friendly file type filter: doc, sheet, slides, pdf, folder, image, video, audio, form, drawing. Also accepts raw mimeType strings.")),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 20)")),
		common.WithString("corpora", common.Description("Search scope: allDrives (default, includes shared drives), user (My Drive only), domain")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleDriveSearch))

	// drive_get - Get file metadata
	s.AddTool(common.NewTool("drive_get",
		common.WithDescription("Get detailed metadata for a Google Drive file. Includes id and, when Drive provides one, md5_checksum (md5Checksum is a deprecated alias kept for one release)."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveGet))

	// drive_download - Download file content
	s.AddTool(common.NewTool("drive_download",
		common.WithDescription("Download file content. Without output_path, returns text for text files and base64 for binary, capped at 10MB. With output_path, streams to a new absolute file with no size cap and returns file_id, id, name, mime_type, size, md5_checksum, md5Checksum, and output_path without content. md5_checksum is the MD5 of the bytes written; md5Checksum is a deprecated alias kept for one release. When Drive reports md5Checksum it is compared to that MD5. Google Docs/Sheets/Slides are exported (text/CSV/text) and usually have no Drive checksum; the result then notes that the MD5 is of the written bytes only."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("output_path", common.Description("Optional absolute path of a new file to stream into. The parent directory must already exist and must not be a symlink. Existing files, directories, and symlinks are refused. Omit to return content inline, capped at 10MB.")),
		common.WithAccountParam(),
	), common.Guard(common.WithLargeContentHint(HandleDriveDownload)))

	// drive_upload - Upload new file
	s.AddTool(common.NewTool("drive_upload",
		common.WithDescription("Upload a new file to Google Drive. Provide exactly one of content (inline text/base64, max 10MB) or file_path (absolute path to a local regular file, streamed with resumable upload, no size cap). Returns id, name, size, and md5_checksum. md5Checksum is a deprecated alias of md5_checksum kept for one release."),
		common.WithString("name", common.Required(), common.Description("File name")),
		common.WithString("content", common.Description("File content (text or base64-encoded). Exactly one of content or file_path is required.")),
		common.WithString("file_path", common.Description("Absolute path to a local regular file to stream (symlinks and directories are rejected). Exactly one of content or file_path is required.")),
		common.WithString("encoding", common.Description("Content encoding: utf-8 (default) or base64")),
		common.WithString("mime_type", common.Description("MIME type (auto-detected if omitted)")),
		common.WithString("parent_id", common.Description("Parent folder ID (uploads to root if omitted)")),
		common.WithString("description", common.Description("File description")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveUpload))

	// drive_update_file - Replace body and/or rename
	s.AddTool(common.NewTool("drive_update_file",
		common.WithDescription("Replace an existing Drive file's body (content or file_path) and/or rename it (name). Nothing is deleted. Returns id, name, size, and md5_checksum. md5Checksum is a deprecated alias of md5_checksum kept for one release."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("name", common.Description("New file name")),
		common.WithString("content", common.Description("New file content (text or base64-encoded); at most one of content or file_path")),
		common.WithString("file_path", common.Description("Absolute path to a local regular file to stream as the new body; at most one of content or file_path")),
		common.WithString("encoding", common.Description("Content encoding: utf-8 (default) or base64")),
		common.WithString("mime_type", common.Description("MIME type for the new body")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveUpdateFile))

	// drive_sync_dir - Sync a local directory with a Drive folder.
	s.AddTool(common.NewTool("drive_sync_dir",
		common.WithDescription(driveSyncDirDescription),
		common.WithString("direction", common.Required(), common.Enum("up", "down"), common.Description("Required direction: up (local directory to Drive) or down (Drive folder to local). No default and no bidirectional sync.")),
		common.WithString("local_dir", common.Required(), common.Description("Absolute path of the local directory. The path itself must not be a symlink. up requires an existing directory. down creates it when missing and refuses a file or symlink.")),
		common.WithString("drive_folder_id", common.Required(), common.Description("Existing Drive folder ID or folder URL. Path names are rejected. The target must be a folder.")),
		common.WithArray("include", common.Description("Optional relative POSIX globs to include. Empty includes everything not excluded. A pattern without wildcards matches that path and its descendants. A wildcard uses path.Match on the relative path, and also on the base name when the pattern has no slash."), common.WithStringItems()),
		common.WithArray("exclude", common.Description("Optional relative POSIX globs applied after include. Matches are skipped and are not deleted."), common.WithStringItems()),
		common.WithBoolean("dry_run", common.Description("When true, return planned actions and planned_bytes without changing local disk or Drive (default false).")),
		common.WithBoolean("delete_extraneous", common.Description("When true, up trashes extraneous in-scope Drive files (never permanent delete, never Workspace files) and down deletes extraneous regular files inside local_dir. Default false.")),
		common.WithNumber("concurrency", common.Description("Parallel transfers, an integer from 1 to 8 (default 4).")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveSyncDir))

	// drive_list - List files in folder
	s.AddTool(common.NewTool("drive_list",
		common.WithDescription("List files in a Google Drive folder. Each file includes id and, when Drive provides one, md5_checksum (md5Checksum is a deprecated alias kept for one release)."),
		common.WithString("folder_id", common.Description("Folder ID (default: root folder)")),
		common.WithString("name", common.Description("Exact file name match within the folder")),
		common.WithNumber("max_results", common.Description("Maximum results (1-1000, default 100)")),
		common.WithPageToken(),
		common.WithString("order_by", common.Description("Sort order: name, modifiedTime, createdTime (default: name)")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveList))

	// drive_create_folder - Create new folder
	s.AddTool(common.NewTool("drive_create_folder",
		common.WithDescription("Create a new folder in Google Drive. Returns id (folder_id is a deprecated alias kept for one release), name, created_time, and url."),
		common.WithString("name", common.Required(), common.Description("Folder name")),
		common.WithString("parent_id", common.Description("Parent folder ID (creates in root if omitted)")),
		common.WithString("description", common.Description("Folder description")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveCreateFolder))

	// drive_move - Move file to different folder
	s.AddTool(common.NewTool("drive_move",
		common.WithDescription("Move a file to a different folder in Google Drive."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("new_parent_id", common.Required(), common.Description("Destination folder ID")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveMove))

	// drive_copy - Copy a file
	s.AddTool(common.NewTool("drive_copy",
		common.WithDescription("Create a copy of a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("name", common.Description("New file name (default: Copy of original)")),
		common.WithString("parent_id", common.Description("Destination folder ID (default: same folder)")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveCopy))

	// drive_trash - Move file to trash
	s.AddTool(common.NewTool("drive_trash",
		common.WithDescription("Move a Google Drive file to trash."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveTrash))

	// drive_delete - Permanently delete file
	s.AddTool(common.NewTool("drive_delete",
		common.WithDescription("Permanently delete a Google Drive file (cannot be undone)."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveDelete))

}

// registerDriveSharingTools registers Drive sharing and permissions tools.
func registerDriveSharingTools(s *mcp.Server) {
	// drive_share - Share file with users
	s.AddTool(common.NewTool("drive_share",
		common.WithDescription("Share a Google Drive file with a user or group."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("email", common.Required(), common.Description("Email address to share with")),
		common.WithString("role", common.Description("Permission role: reader, writer, commenter (default: reader)")),
		common.WithString("type", common.Description("Permission type: user, group, domain, anyone (default: user)")),
		common.WithBoolean("send_notification", common.Description("Send notification email (default: true)")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveShare))

	// drive_get_permissions - Get file permissions
	s.AddTool(common.NewTool("drive_get_permissions",
		common.WithDescription("Get permissions/sharing settings for a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveGetPermissions))

	// drive_get_shareable_link - Get shareable link with sharing status
	s.AddTool(common.NewTool("drive_get_shareable_link",
		common.WithDescription("Get a shareable URL for a Google Drive file along with its current sharing status and permissions. Simpler than using drive_get + drive_get_permissions separately."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveGetShareableLink))

}

// registerDriveCommentsTools registers Drive comments and replies tools.
func registerDriveCommentsTools(s *mcp.Server) {
	// drive_list_comments - List comments on a file
	s.AddTool(common.NewTool("drive_list_comments",
		common.WithDescription("List comments on a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 20)")),
		common.WithBoolean("include_deleted", common.Description("Include deleted comments (default: false)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleDriveListComments))

	// drive_get_comment - Get a single comment
	s.AddTool(common.NewTool("drive_get_comment",
		common.WithDescription("Get a specific comment on a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("comment_id", common.Required(), common.Description("Comment ID")),
		common.WithBoolean("include_deleted", common.Description("Include if deleted (default: false)")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveGetComment))

	// drive_create_comment - Create a comment
	s.AddTool(common.NewTool("drive_create_comment",
		common.WithDescription("Create a comment on a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("content", common.Required(), common.Description("Comment text")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveCreateComment))

	// drive_update_comment - Update a comment
	s.AddTool(common.NewTool("drive_update_comment",
		common.WithDescription("Update a comment on a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("comment_id", common.Required(), common.Description("Comment ID")),
		common.WithString("content", common.Required(), common.Description("Updated comment text")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveUpdateComment))

	// drive_delete_comment - Delete a comment
	s.AddTool(common.NewTool("drive_delete_comment",
		common.WithDescription("Delete a comment from a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("comment_id", common.Required(), common.Description("Comment ID")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveDeleteComment))

	// drive_list_replies - List replies on a comment
	s.AddTool(common.NewTool("drive_list_replies",
		common.WithDescription("List replies on a comment of a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("comment_id", common.Required(), common.Description("Comment ID")),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 20)")),
		common.WithBoolean("include_deleted", common.Description("Include deleted replies (default: false)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleDriveListReplies))

	// drive_create_reply - Create a reply on a comment
	s.AddTool(common.NewTool("drive_create_reply",
		common.WithDescription("Create a reply on a comment of a Google Drive file. Use action 'resolve' to resolve the comment."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("comment_id", common.Required(), common.Description("Comment ID")),
		common.WithString("content", common.Required(), common.Description("Reply text")),
		common.WithString("action", common.Description("Action to perform: resolve, reopen (optional)")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveCreateReply))

}

// registerDriveRevisionsTools registers Drive revision/version history tools.
func registerDriveRevisionsTools(s *mcp.Server) {
	// drive_list_revisions - List file version history
	s.AddTool(common.NewTool("drive_list_revisions",
		common.WithDescription("List version history (revisions) for a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithNumber("max_results", common.Description("Maximum results to return (1-100, default 20)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), common.Guard(HandleDriveListRevisions))

	// drive_get_revision - Get a specific revision
	s.AddTool(common.NewTool("drive_get_revision",
		common.WithDescription("Get metadata for a specific revision of a Google Drive file."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("revision_id", common.Required(), common.Description("Revision ID")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveGetRevision))

	// drive_download_revision - Download a specific revision
	s.AddTool(common.NewTool("drive_download_revision",
		common.WithDescription("Download the content of a specific revision of a Google Drive file. Returns text for text files, base64 for binary. Max 10MB."),
		common.WithString("file_id", common.Required(), common.Description("File ID or Google Drive URL")),
		common.WithString("revision_id", common.Required(), common.Description("Revision ID")),
		common.WithAccountParam(),
	), common.Guard(HandleDriveDownloadRevision))
}
