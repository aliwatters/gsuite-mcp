package drive

import (
	"github.com/aliwatters/gsuite-mcp/internal/common"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// RegisterTools registers all Drive tools with the MCP server.
func RegisterTools(s *server.MCPServer) {
	registerDriveCoreTools(s)
	registerDriveSharingTools(s)
	registerDriveCommentsTools(s)
	registerDriveRevisionsTools(s)
}

// registerDriveCoreTools registers core Drive file operations: search, get, download, upload, list, CRUD.
func registerDriveCoreTools(s *server.MCPServer) {
	// drive_search - Search files with query syntax
	s.AddTool(mcp.NewTool("drive_search",
		mcp.WithDescription("Search Google Drive files including shared drives. Supports metadata queries like \"name contains 'report'\" and full-text content search with \"fullText contains 'keyword'\" (searches inside PDFs, Docs, Sheets, Slides, Office files). Combine with \"and\"/\"or\" operators. Use file_type for easy filtering by type. Each file includes id and, when Drive provides one, md5_checksum (md5Checksum is a deprecated alias kept for one release)."),
		mcp.WithString("query", mcp.Description("Drive search query (optional if name or parent_id is given). Examples: \"name contains 'budget'\", \"fullText contains 'keyword'\" (searches file content), \"fullText contains 'quarterly' and mimeType = 'application/pdf'\"")),
		mcp.WithString("name", mcp.Description("Exact file name match (combined with query and parent_id using AND)")),
		mcp.WithString("parent_id", mcp.Description("Restrict to direct children of this folder ID")),
		mcp.WithString("file_type", mcp.Description("Friendly file type filter: doc, sheet, slides, pdf, folder, image, video, audio, form, drawing. Also accepts raw mimeType strings.")),
		mcp.WithNumber("max_results", mcp.Description("Maximum results to return (1-100, default 20)")),
		mcp.WithString("corpora", mcp.Description("Search scope: allDrives (default, includes shared drives), user (My Drive only), domain")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), HandleDriveSearch)

	// drive_get - Get file metadata
	s.AddTool(mcp.NewTool("drive_get",
		mcp.WithDescription("Get detailed metadata for a Google Drive file. Includes id and, when Drive provides one, md5_checksum (md5Checksum is a deprecated alias kept for one release)."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), HandleDriveGet)

	// drive_download - Download file content
	s.AddTool(mcp.NewTool("drive_download",
		mcp.WithDescription("Download file content. Without output_path, returns text for text files and base64 for binary, capped at 10MB. With output_path, streams to a new absolute file with no size cap and returns file_id, id, name, mime_type, size, md5_checksum, md5Checksum, and output_path without content. md5_checksum is the MD5 of the bytes written; md5Checksum is a deprecated alias kept for one release. When Drive reports md5Checksum it is compared to that MD5. Google Docs/Sheets/Slides are exported (text/CSV/text) and usually have no Drive checksum; the result then notes that the MD5 is of the written bytes only."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("output_path", mcp.Description("Optional absolute path of a new file to stream into. The parent directory must already exist and must not be a symlink. Existing files, directories, and symlinks are refused. Omit to return content inline, capped at 10MB.")),
		common.WithAccountParam(),
	), common.WithLargeContentHint(HandleDriveDownload))

	// drive_upload - Upload new file
	s.AddTool(mcp.NewTool("drive_upload",
		mcp.WithDescription("Upload a new file to Google Drive. Provide exactly one of content (inline text/base64, max 10MB) or file_path (absolute path to a local regular file, streamed with resumable upload, no size cap). Returns id, name, size, and md5_checksum. md5Checksum is a deprecated alias of md5_checksum kept for one release."),
		mcp.WithString("name", mcp.Required(), mcp.Description("File name")),
		mcp.WithString("content", mcp.Description("File content (text or base64-encoded). Exactly one of content or file_path is required.")),
		mcp.WithString("file_path", mcp.Description("Absolute path to a local regular file to stream (symlinks and directories are rejected). Exactly one of content or file_path is required.")),
		mcp.WithString("encoding", mcp.Description("Content encoding: utf-8 (default) or base64")),
		mcp.WithString("mime_type", mcp.Description("MIME type (auto-detected if omitted)")),
		mcp.WithString("parent_id", mcp.Description("Parent folder ID (uploads to root if omitted)")),
		mcp.WithString("description", mcp.Description("File description")),
		common.WithAccountParam(),
	), HandleDriveUpload)

	// drive_update_file - Replace body and/or rename
	s.AddTool(mcp.NewTool("drive_update_file",
		mcp.WithDescription("Replace an existing Drive file's body (content or file_path) and/or rename it (name). Nothing is deleted. Returns id, name, size, and md5_checksum. md5Checksum is a deprecated alias of md5_checksum kept for one release."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("name", mcp.Description("New file name")),
		mcp.WithString("content", mcp.Description("New file content (text or base64-encoded); at most one of content or file_path")),
		mcp.WithString("file_path", mcp.Description("Absolute path to a local regular file to stream as the new body; at most one of content or file_path")),
		mcp.WithString("encoding", mcp.Description("Content encoding: utf-8 (default) or base64")),
		mcp.WithString("mime_type", mcp.Description("MIME type for the new body")),
		common.WithAccountParam(),
	), HandleDriveUpdateFile)

	// drive_sync_dir - Sync a local directory with a Drive folder.
	s.AddTool(mcp.NewTool("drive_sync_dir",
		mcp.WithDescription(driveSyncDirDescription),
		mcp.WithString("direction", mcp.Required(), mcp.Enum("up", "down"), mcp.Description("Required direction: up (local directory to Drive) or down (Drive folder to local). No default and no bidirectional sync.")),
		mcp.WithString("local_dir", mcp.Required(), mcp.Description("Absolute path of the local directory. The path itself must not be a symlink. up requires an existing directory. down creates it when missing and refuses a file or symlink.")),
		mcp.WithString("drive_folder_id", mcp.Required(), mcp.Description("Existing Drive folder ID or folder URL. Path names are rejected. The target must be a folder.")),
		mcp.WithArray("include", mcp.Description("Optional relative POSIX globs to include. Empty includes everything not excluded. A pattern without wildcards matches that path and its descendants. A wildcard uses path.Match on the relative path, and also on the base name when the pattern has no slash."), mcp.WithStringItems()),
		mcp.WithArray("exclude", mcp.Description("Optional relative POSIX globs applied after include. Matches are skipped and are not deleted."), mcp.WithStringItems()),
		mcp.WithBoolean("dry_run", mcp.Description("When true, return planned actions and planned_bytes without changing local disk or Drive (default false).")),
		mcp.WithBoolean("delete_extraneous", mcp.Description("When true, up trashes extraneous in-scope Drive files (never permanent delete, never Workspace files) and down deletes extraneous regular files inside local_dir. Default false.")),
		mcp.WithNumber("concurrency", mcp.Description("Parallel transfers, an integer from 1 to 8 (default 4).")),
		common.WithAccountParam(),
	), HandleDriveSyncDir)

	// drive_list - List files in folder
	s.AddTool(mcp.NewTool("drive_list",
		mcp.WithDescription("List files in a Google Drive folder. Each file includes id and, when Drive provides one, md5_checksum (md5Checksum is a deprecated alias kept for one release)."),
		mcp.WithString("folder_id", mcp.Description("Folder ID (default: root folder)")),
		mcp.WithString("name", mcp.Description("Exact file name match within the folder")),
		mcp.WithNumber("max_results", mcp.Description("Maximum results (1-1000, default 100)")),
		common.WithPageToken(),
		mcp.WithString("order_by", mcp.Description("Sort order: name, modifiedTime, createdTime (default: name)")),
		common.WithAccountParam(),
	), HandleDriveList)

	// drive_create_folder - Create new folder
	s.AddTool(mcp.NewTool("drive_create_folder",
		mcp.WithDescription("Create a new folder in Google Drive. Returns id (folder_id is a deprecated alias kept for one release), name, created_time, and url."),
		mcp.WithString("name", mcp.Required(), mcp.Description("Folder name")),
		mcp.WithString("parent_id", mcp.Description("Parent folder ID (creates in root if omitted)")),
		mcp.WithString("description", mcp.Description("Folder description")),
		common.WithAccountParam(),
	), HandleDriveCreateFolder)

	// drive_move - Move file to different folder
	s.AddTool(mcp.NewTool("drive_move",
		mcp.WithDescription("Move a file to a different folder in Google Drive."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("new_parent_id", mcp.Required(), mcp.Description("Destination folder ID")),
		common.WithAccountParam(),
	), HandleDriveMove)

	// drive_copy - Copy a file
	s.AddTool(mcp.NewTool("drive_copy",
		mcp.WithDescription("Create a copy of a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("name", mcp.Description("New file name (default: Copy of original)")),
		mcp.WithString("parent_id", mcp.Description("Destination folder ID (default: same folder)")),
		common.WithAccountParam(),
	), HandleDriveCopy)

	// drive_trash - Move file to trash
	s.AddTool(mcp.NewTool("drive_trash",
		mcp.WithDescription("Move a Google Drive file to trash."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), HandleDriveTrash)

	// drive_delete - Permanently delete file
	s.AddTool(mcp.NewTool("drive_delete",
		mcp.WithDescription("Permanently delete a Google Drive file (cannot be undone)."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), HandleDriveDelete)

}

// registerDriveSharingTools registers Drive sharing and permissions tools.
func registerDriveSharingTools(s *server.MCPServer) {
	// drive_share - Share file with users
	s.AddTool(mcp.NewTool("drive_share",
		mcp.WithDescription("Share a Google Drive file with a user or group."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("email", mcp.Required(), mcp.Description("Email address to share with")),
		mcp.WithString("role", mcp.Description("Permission role: reader, writer, commenter (default: reader)")),
		mcp.WithString("type", mcp.Description("Permission type: user, group, domain, anyone (default: user)")),
		mcp.WithBoolean("send_notification", mcp.Description("Send notification email (default: true)")),
		common.WithAccountParam(),
	), HandleDriveShare)

	// drive_get_permissions - Get file permissions
	s.AddTool(mcp.NewTool("drive_get_permissions",
		mcp.WithDescription("Get permissions/sharing settings for a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), HandleDriveGetPermissions)

	// drive_get_shareable_link - Get shareable link with sharing status
	s.AddTool(mcp.NewTool("drive_get_shareable_link",
		mcp.WithDescription("Get a shareable URL for a Google Drive file along with its current sharing status and permissions. Simpler than using drive_get + drive_get_permissions separately."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		common.WithAccountParam(),
	), HandleDriveGetShareableLink)

}

// registerDriveCommentsTools registers Drive comments and replies tools.
func registerDriveCommentsTools(s *server.MCPServer) {
	// drive_list_comments - List comments on a file
	s.AddTool(mcp.NewTool("drive_list_comments",
		mcp.WithDescription("List comments on a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithNumber("max_results", mcp.Description("Maximum results to return (1-100, default 20)")),
		mcp.WithBoolean("include_deleted", mcp.Description("Include deleted comments (default: false)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), HandleDriveListComments)

	// drive_get_comment - Get a single comment
	s.AddTool(mcp.NewTool("drive_get_comment",
		mcp.WithDescription("Get a specific comment on a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("comment_id", mcp.Required(), mcp.Description("Comment ID")),
		mcp.WithBoolean("include_deleted", mcp.Description("Include if deleted (default: false)")),
		common.WithAccountParam(),
	), HandleDriveGetComment)

	// drive_create_comment - Create a comment
	s.AddTool(mcp.NewTool("drive_create_comment",
		mcp.WithDescription("Create a comment on a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("content", mcp.Required(), mcp.Description("Comment text")),
		common.WithAccountParam(),
	), HandleDriveCreateComment)

	// drive_update_comment - Update a comment
	s.AddTool(mcp.NewTool("drive_update_comment",
		mcp.WithDescription("Update a comment on a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("comment_id", mcp.Required(), mcp.Description("Comment ID")),
		mcp.WithString("content", mcp.Required(), mcp.Description("Updated comment text")),
		common.WithAccountParam(),
	), HandleDriveUpdateComment)

	// drive_delete_comment - Delete a comment
	s.AddTool(mcp.NewTool("drive_delete_comment",
		mcp.WithDescription("Delete a comment from a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("comment_id", mcp.Required(), mcp.Description("Comment ID")),
		common.WithAccountParam(),
	), HandleDriveDeleteComment)

	// drive_list_replies - List replies on a comment
	s.AddTool(mcp.NewTool("drive_list_replies",
		mcp.WithDescription("List replies on a comment of a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("comment_id", mcp.Required(), mcp.Description("Comment ID")),
		mcp.WithNumber("max_results", mcp.Description("Maximum results to return (1-100, default 20)")),
		mcp.WithBoolean("include_deleted", mcp.Description("Include deleted replies (default: false)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), HandleDriveListReplies)

	// drive_create_reply - Create a reply on a comment
	s.AddTool(mcp.NewTool("drive_create_reply",
		mcp.WithDescription("Create a reply on a comment of a Google Drive file. Use action 'resolve' to resolve the comment."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("comment_id", mcp.Required(), mcp.Description("Comment ID")),
		mcp.WithString("content", mcp.Required(), mcp.Description("Reply text")),
		mcp.WithString("action", mcp.Description("Action to perform: resolve, reopen (optional)")),
		common.WithAccountParam(),
	), HandleDriveCreateReply)

}

// registerDriveRevisionsTools registers Drive revision/version history tools.
func registerDriveRevisionsTools(s *server.MCPServer) {
	// drive_list_revisions - List file version history
	s.AddTool(mcp.NewTool("drive_list_revisions",
		mcp.WithDescription("List version history (revisions) for a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithNumber("max_results", mcp.Description("Maximum results to return (1-100, default 20)")),
		common.WithPageToken(),
		common.WithAccountParam(),
	), HandleDriveListRevisions)

	// drive_get_revision - Get a specific revision
	s.AddTool(mcp.NewTool("drive_get_revision",
		mcp.WithDescription("Get metadata for a specific revision of a Google Drive file."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("revision_id", mcp.Required(), mcp.Description("Revision ID")),
		common.WithAccountParam(),
	), HandleDriveGetRevision)

	// drive_download_revision - Download a specific revision
	s.AddTool(mcp.NewTool("drive_download_revision",
		mcp.WithDescription("Download the content of a specific revision of a Google Drive file. Returns text for text files, base64 for binary. Max 10MB."),
		mcp.WithString("file_id", mcp.Required(), mcp.Description("File ID or Google Drive URL")),
		mcp.WithString("revision_id", mcp.Required(), mcp.Description("Revision ID")),
		common.WithAccountParam(),
	), HandleDriveDownloadRevision)
}
