package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/api/drive/v3"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestDriveListPaginationMetadata(t *testing.T) {
	for _, tc := range []struct {
		name      string
		nextToken string
		truncated bool
	}{
		{name: "additional page", nextToken: "next-page", truncated: true},
		{name: "complete", truncated: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()
			fixtures.MockService.ListFilesFunc = func(_ context.Context, _ *ListFilesOptions) (*drive.FileList, error) {
				return &drive.FileList{NextPageToken: tc.nextToken}, nil
			}
			result, err := TestableDriveList(context.Background(), common.CreateMCPRequest(map[string]any{}), fixtures.Deps)
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError || len(result.Content) != 1 {
				t.Fatalf("unexpected tool result: %#v", result)
			}
			content, ok := result.Content[0].(*mcp.TextContent)
			if !ok {
				t.Fatalf("content type = %T", result.Content[0])
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(content.Text), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["next_page_token"] != tc.nextToken || payload["truncated"] != tc.truncated {
				t.Fatalf("pagination metadata = %#v", payload)
			}
		})
	}
}

// TestDriveServiceCreateFile tests the CreateFile method of the DriveService interface.
func TestDriveServiceCreateFile(t *testing.T) {
	tests := []struct {
		name      string
		file      *drive.File
		content   string
		wantID    string
		wantName  string
		wantSize  int64
		wantErr   bool
		setupMock func(mock *MockDriveService)
	}{
		{
			name: "create file with content",
			file: &drive.File{
				Name:     "test.txt",
				MimeType: "text/plain",
			},
			content:  "Hello, World!",
			wantID:   "newfile001",
			wantName: "test.txt",
			wantSize: 13,
		},
		{
			name: "create file in folder",
			file: &drive.File{
				Name:    "document.txt",
				Parents: []string{"folder123"},
			},
			content:  "File content",
			wantID:   "newfile001",
			wantName: "document.txt",
			wantSize: 12,
		},
		{
			name: "create empty file",
			file: &drive.File{
				Name: "empty.txt",
			},
			content:  "",
			wantID:   "newfile001",
			wantName: "empty.txt",
			wantSize: 0,
		},
		{
			name: "create file with description",
			file: &drive.File{
				Name:        "described.txt",
				Description: "A test file with description",
			},
			content:  "Content",
			wantID:   "newfile001",
			wantName: "described.txt",
			wantSize: 7,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			if tt.setupMock != nil {
				tt.setupMock(fixtures.MockService)
			}

			var contentReader io.Reader
			if tt.content != "" {
				contentReader = strings.NewReader(tt.content)
			}

			result, err := fixtures.MockService.CreateFile(context.Background(), tt.file, contentReader)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if result.Id != tt.wantID {
				t.Errorf("got id %q, want %q", result.Id, tt.wantID)
			}

			if result.Name != tt.wantName {
				t.Errorf("got name %q, want %q", result.Name, tt.wantName)
			}

			if result.Size != tt.wantSize {
				t.Errorf("got size %d, want %d", result.Size, tt.wantSize)
			}
		})
	}
}

// TestDriveServiceListFiles tests the ListFiles method of the DriveService interface.
func TestDriveServiceListFiles(t *testing.T) {
	tests := []struct {
		name      string
		opts      *ListFilesOptions
		wantCount int
		wantErr   bool
		setupMock func(mock *MockDriveService)
	}{
		{
			name:      "list all files",
			opts:      nil,
			wantCount: 3,
		},
		{
			name: "list with page size",
			opts: &ListFilesOptions{
				PageSize: 10,
			},
			wantCount: 3,
		},
		{
			name: "list with query",
			opts: &ListFilesOptions{
				Query: "name contains 'Document'",
			},
			wantCount: 3, // Mock returns same data
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			if tt.setupMock != nil {
				tt.setupMock(fixtures.MockService)
			}

			result, err := fixtures.MockService.ListFiles(context.Background(), tt.opts)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(result.Files) != tt.wantCount {
				t.Errorf("got %d files, want %d", len(result.Files), tt.wantCount)
			}
		})
	}
}

// TestDriveServiceGetFile tests the GetFile method of the DriveService interface.
func TestDriveServiceGetFile(t *testing.T) {
	tests := []struct {
		name     string
		fileID   string
		wantName string
		wantErr  bool
	}{
		{
			name:     "get document",
			fileID:   "file001",
			wantName: "Document.docx",
		},
		{
			name:     "get spreadsheet",
			fileID:   "file002",
			wantName: "Spreadsheet.xlsx",
		},
		{
			name:     "get folder",
			fileID:   "folder001",
			wantName: "My Folder",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			result, err := fixtures.MockService.GetFile(context.Background(), tt.fileID, "")

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if result.Name != tt.wantName {
				t.Errorf("got name %q, want %q", result.Name, tt.wantName)
			}
		})
	}
}

// TestDriveServiceCopyFile tests the CopyFile method of the DriveService interface.
func TestDriveServiceCopyFile(t *testing.T) {
	tests := []struct {
		name    string
		fileID  string
		newFile *drive.File
		wantID  string
		wantErr bool
	}{
		{
			name:   "copy file",
			fileID: "file001",
			newFile: &drive.File{
				Name: "Document Copy.docx",
			},
			wantID: "copy_file001",
		},
		{
			name:   "copy file to folder",
			fileID: "file002",
			newFile: &drive.File{
				Name:    "Spreadsheet Copy.xlsx",
				Parents: []string{"folder001"},
			},
			wantID: "copy_file002",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			result, err := fixtures.MockService.CopyFile(context.Background(), tt.fileID, tt.newFile)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if result.Id != tt.wantID {
				t.Errorf("got id %q, want %q", result.Id, tt.wantID)
			}
		})
	}
}

// TestDriveServiceDeleteFile tests the DeleteFile method of the DriveService interface.
func TestDriveServiceDeleteFile(t *testing.T) {
	tests := []struct {
		name    string
		fileID  string
		wantErr bool
	}{
		{
			name:   "delete file",
			fileID: "file001",
		},
		{
			name:   "delete folder",
			fileID: "folder001",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			err := fixtures.MockService.DeleteFile(context.Background(), tt.fileID)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestDriveServiceDownloadFile tests the DownloadFile method of the DriveService interface.
func TestDriveServiceDownloadFile(t *testing.T) {
	tests := []struct {
		name        string
		fileID      string
		wantContent string
		wantErr     bool
	}{
		{
			name:        "download file",
			fileID:      "file001",
			wantContent: "Test file content for file001",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			result, err := fixtures.MockService.DownloadFile(context.Background(), tt.fileID)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			defer result.Close()
			content, _ := io.ReadAll(result)

			if string(content) != tt.wantContent {
				t.Errorf("got content %q, want %q", string(content), tt.wantContent)
			}
		})
	}
}

// TestDriveServiceListPermissions tests the ListPermissions method of the DriveService interface.
func TestDriveServiceListPermissions(t *testing.T) {
	tests := []struct {
		name      string
		fileID    string
		wantCount int
		wantErr   bool
	}{
		{
			name:      "list permissions",
			fileID:    "file001",
			wantCount: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			result, err := fixtures.MockService.ListPermissions(context.Background(), tt.fileID)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(result.Permissions) != tt.wantCount {
				t.Errorf("got %d permissions, want %d", len(result.Permissions), tt.wantCount)
			}
		})
	}
}

// TestDriveServiceCreatePermission tests the CreatePermission method of the DriveService interface.
func TestDriveServiceCreatePermission(t *testing.T) {
	tests := []struct {
		name             string
		fileID           string
		permission       *drive.Permission
		sendNotification bool
		wantID           string
		wantErr          bool
	}{
		{
			name:   "share with user as writer",
			fileID: "file001",
			permission: &drive.Permission{
				Type:         "user",
				Role:         "writer",
				EmailAddress: "user@example.com",
			},
			sendNotification: true,
			wantID:           "newperm001",
		},
		{
			name:   "share with anyone as reader",
			fileID: "file001",
			permission: &drive.Permission{
				Type: "anyone",
				Role: "reader",
			},
			sendNotification: false,
			wantID:           "newperm001",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()

			result, err := fixtures.MockService.CreatePermission(context.Background(), tt.fileID, tt.permission, tt.sendNotification)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if result.Id != tt.wantID {
				t.Errorf("got id %q, want %q", result.Id, tt.wantID)
			}
		})
	}
}

// TestDriveSearchCorpora tests that TestableDriveSearch passes the corpora parameter correctly.
func TestDriveSearchCorpora(t *testing.T) {
	tests := []struct {
		name        string
		args        map[string]any
		wantCorpora string
	}{
		{
			name:        "default corpora is allDrives",
			args:        map[string]any{"query": "test"},
			wantCorpora: "allDrives",
		},
		{
			name:        "explicit corpora user",
			args:        map[string]any{"query": "test", "corpora": "user"},
			wantCorpora: "user",
		},
		{
			name:        "explicit corpora domain",
			args:        map[string]any{"query": "test", "corpora": "domain"},
			wantCorpora: "domain",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()
			var capturedOpts *ListFilesOptions
			fixtures.MockService.ListFilesFunc = func(_ context.Context, opts *ListFilesOptions) (*drive.FileList, error) {
				capturedOpts = opts
				return &drive.FileList{}, nil
			}

			request := common.CreateMCPRequest(tt.args)
			_, err := TestableDriveSearch(context.Background(), request, fixtures.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if capturedOpts == nil {
				t.Fatal("ListFiles was not called")
			}
			if capturedOpts.Corpora != tt.wantCorpora {
				t.Errorf("got corpora %q, want %q", capturedOpts.Corpora, tt.wantCorpora)
			}
		})
	}
}

// TestDriveListCorpora tests that TestableDriveList passes corpora for shared drive support.
func TestDriveListCorpora(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	var capturedOpts *ListFilesOptions
	fixtures.MockService.ListFilesFunc = func(_ context.Context, opts *ListFilesOptions) (*drive.FileList, error) {
		capturedOpts = opts
		return &drive.FileList{}, nil
	}

	request := common.CreateMCPRequest(map[string]any{})
	_, err := TestableDriveList(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedOpts == nil {
		t.Fatal("ListFiles was not called")
	}
	if capturedOpts.Corpora != "allDrives" {
		t.Errorf("got corpora %q, want %q", capturedOpts.Corpora, "allDrives")
	}
}

// TestExtractFileID tests the common.ExtractGoogleResourceID helper function (formerly extractFileID).
func TestExtractFileID(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "plain id",
			input: "1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms",
			want:  "1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms",
		},
		{
			name:  "file view url",
			input: "https://drive.google.com/file/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/view",
			want:  "1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms",
		},
		{
			name:  "file open url",
			input: "https://drive.google.com/open?id=1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms",
			want:  "1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms",
		},
		{
			name:  "docs url",
			input: "https://docs.google.com/document/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/edit",
			want:  "1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms",
		},
		{
			name:  "sheets url",
			input: "https://docs.google.com/spreadsheets/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/edit",
			want:  "1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := common.ExtractGoogleResourceID(tt.input)
			if got != tt.want {
				t.Errorf("ExtractGoogleResourceID(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// TestFormatFile tests the formatFile helper function.
func TestFormatFile(t *testing.T) {
	file := &drive.File{
		Id:          "test123",
		Name:        "Test File.txt",
		MimeType:    "text/plain",
		Size:        1024,
		Md5Checksum: "abc123",
		CreatedTime: "2024-02-01T12:00:00Z",
	}

	result := formatFile(file)

	if result["id"] != "test123" {
		t.Errorf("got id %v, want test123", result["id"])
	}
	if result["name"] != "Test File.txt" {
		t.Errorf("got name %v, want 'Test File.txt'", result["name"])
	}
	if result["mime_type"] != "text/plain" {
		t.Errorf("got mime_type %v, want text/plain", result["mime_type"])
	}
	if result["size"] != int64(1024) {
		t.Errorf("got size %v, want 1024", result["size"])
	}
	if result["md5_checksum"] != "abc123" || result["md5Checksum"] != "abc123" {
		t.Errorf("got md5_checksum %v md5Checksum %v, want abc123 for both", result["md5_checksum"], result["md5Checksum"])
	}

	empty := formatFile(&drive.File{Id: "n", Name: "n", MimeType: "text/plain"})
	if _, ok := empty["md5_checksum"]; ok {
		t.Error("md5_checksum must be omitted when Drive has no checksum")
	}
	if _, ok := empty["md5Checksum"]; ok {
		t.Error("deprecated md5Checksum must be omitted when Drive has no checksum")
	}
}

// TestFormatFileFull tests the formatFileFull helper function.
func TestFormatFileFull(t *testing.T) {
	file := &drive.File{
		Id:             "test123",
		Name:           "Test File.txt",
		MimeType:       "text/plain",
		Size:           1024,
		CreatedTime:    "2024-02-01T12:00:00Z",
		ModifiedTime:   "2024-02-01T14:00:00Z",
		WebViewLink:    "https://drive.google.com/file/d/test123/view",
		WebContentLink: "https://drive.google.com/uc?id=test123",
		Description:    "A test file",
		Parents:        []string{"folder001"},
		Starred:        true,
		Trashed:        false,
	}

	result := formatFileFull(file)

	if result["id"] != "test123" {
		t.Errorf("got id %v, want test123", result["id"])
	}
	if result["description"] != "A test file" {
		t.Errorf("got description %v, want 'A test file'", result["description"])
	}
	// The function stores web_view_link as "url" in formatFile
	if result["url"] != "https://drive.google.com/file/d/test123/view" {
		t.Errorf("got url %v, want 'https://drive.google.com/file/d/test123/view'", result["url"])
	}
	// download_url comes from WebContentLink
	if result["download_url"] != "https://drive.google.com/uc?id=test123" {
		t.Errorf("got download_url %v, want 'https://drive.google.com/uc?id=test123'", result["download_url"])
	}
	// starred is only included if true
	if result["starred"] != true {
		t.Errorf("got starred %v, want true", result["starred"])
	}

	parents := result["parents"].([]string)
	if len(parents) != 1 || parents[0] != "folder001" {
		t.Errorf("got parents %v, want [folder001]", parents)
	}
}

// TestIsTextMimeType tests the isTextMimeType helper function.
func TestIsTextMimeType(t *testing.T) {
	tests := []struct {
		mimeType string
		want     bool
	}{
		{"text/plain", true},
		{"text/html", true},
		{"text/csv", true},
		{"application/json", true},
		{"application/xml", true},
		{"application/javascript", true},
		{"application/pdf", false},
		{"image/png", false},
		{"application/octet-stream", false},
		{"application/vnd.google-apps.document", false},
	}

	for _, tt := range tests {
		t.Run(tt.mimeType, func(t *testing.T) {
			got := isTextMimeType(tt.mimeType)
			if got != tt.want {
				t.Errorf("isTextMimeType(%q) = %v, want %v", tt.mimeType, got, tt.want)
			}
		})
	}
}

// TestDriveSearchFileType tests the file_type filter in TestableDriveSearch.
func TestDriveSearchFileType(t *testing.T) {
	tests := []struct {
		name      string
		args      map[string]any
		wantQuery string
	}{
		{
			name:      "friendly name doc",
			args:      map[string]any{"query": "test", "file_type": "doc"},
			wantQuery: "(test) and mimeType = 'application/vnd.google-apps.document'",
		},
		{
			name:      "friendly name sheet",
			args:      map[string]any{"query": "test", "file_type": "sheet"},
			wantQuery: "(test) and mimeType = 'application/vnd.google-apps.spreadsheet'",
		},
		{
			name:      "friendly name slides",
			args:      map[string]any{"query": "test", "file_type": "slides"},
			wantQuery: "(test) and mimeType = 'application/vnd.google-apps.presentation'",
		},
		{
			name:      "friendly name pdf",
			args:      map[string]any{"query": "test", "file_type": "pdf"},
			wantQuery: "(test) and mimeType = 'application/pdf'",
		},
		{
			name:      "friendly name folder",
			args:      map[string]any{"query": "test", "file_type": "folder"},
			wantQuery: "(test) and mimeType = 'application/vnd.google-apps.folder'",
		},
		{
			name:      "friendly name image uses contains",
			args:      map[string]any{"query": "test", "file_type": "image"},
			wantQuery: "(test) and mimeType contains 'image/'",
		},
		{
			name:      "raw mimeType passthrough",
			args:      map[string]any{"query": "test", "file_type": "application/zip"},
			wantQuery: "(test) and mimeType = 'application/zip'",
		},
		{
			name:      "no file_type leaves query unchanged",
			args:      map[string]any{"query": "test"},
			wantQuery: "test",
		},
		{
			name:      "case insensitive friendly name",
			args:      map[string]any{"query": "test", "file_type": "PDF"},
			wantQuery: "(test) and mimeType = 'application/pdf'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixtures := NewDriveTestFixtures()
			var capturedOpts *ListFilesOptions
			fixtures.MockService.ListFilesFunc = func(_ context.Context, opts *ListFilesOptions) (*drive.FileList, error) {
				capturedOpts = opts
				return &drive.FileList{}, nil
			}

			request := common.CreateMCPRequest(tt.args)
			_, err := TestableDriveSearch(context.Background(), request, fixtures.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if capturedOpts == nil {
				t.Fatal("ListFiles was not called")
			}
			if capturedOpts.Query != tt.wantQuery {
				t.Errorf("got query %q, want %q", capturedOpts.Query, tt.wantQuery)
			}
		})
	}
}

// TestDriveGetShareableLink tests TestableDriveGetShareableLink.
func TestDriveGetShareableLink(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.GetFileFunc = func(_ context.Context, fileID string, fields string) (*drive.File, error) {
		return &drive.File{
			Id:          fileID,
			Name:        "Test.docx",
			MimeType:    "application/vnd.google-apps.document",
			WebViewLink: "https://docs.google.com/document/d/" + fileID + "/edit",
			Permissions: []*drive.Permission{
				{Id: "perm1", Type: "user", Role: "owner", EmailAddress: "owner@example.com"},
				{Id: "perm2", Type: "anyone", Role: "reader"},
			},
		}, nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123"})
	result, err := TestableDriveGetShareableLink(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "file123") {
		t.Errorf("result should contain file_id, got: %s", text)
	}
	if !strings.Contains(text, "https://docs.google.com/document/d/file123/edit") {
		t.Errorf("result should contain URL, got: %s", text)
	}
	if !strings.Contains(text, "owner@example.com") {
		t.Errorf("result should contain permissions, got: %s", text)
	}
	if !strings.Contains(text, `"permission_count":2`) {
		t.Errorf("result should contain permission_count of 2, got: %s", text)
	}
}

// TestDriveListComments tests TestableDriveListComments.
func TestDriveListComments(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.ListCommentsFunc = func(_ context.Context, fileID string, _ string, _ int64, _ string, _ bool) (*drive.CommentList, error) {
		return &drive.CommentList{
			Comments: []*drive.Comment{
				{
					Id:          "comment1",
					Content:     "This is a comment",
					CreatedTime: "2024-01-01T00:00:00Z",
					Author:      &drive.User{DisplayName: "Alice", EmailAddress: "alice@example.com"},
				},
				{
					Id:          "comment2",
					Content:     "Another comment",
					Resolved:    true,
					CreatedTime: "2024-01-02T00:00:00Z",
					Author:      &drive.User{DisplayName: "Bob", EmailAddress: "bob@example.com"},
				},
			},
		}, nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123"})
	result, err := TestableDriveListComments(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "comment1") {
		t.Errorf("result should contain comment1, got: %s", text)
	}
	if !strings.Contains(text, `"count":2`) {
		t.Errorf("result should contain count of 2, got: %s", text)
	}
}

// TestDriveCreateComment tests TestableDriveCreateComment.
func TestDriveCreateComment(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.CreateCommentFunc = func(_ context.Context, fileID string, comment *drive.Comment, _ string) (*drive.Comment, error) {
		comment.Id = "newcomment1"
		comment.CreatedTime = "2024-01-01T00:00:00Z"
		comment.Author = &drive.User{DisplayName: "Test User", EmailAddress: "test@example.com"}
		return comment, nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123", "content": "Great work!"})
	result, err := TestableDriveCreateComment(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "newcomment1") {
		t.Errorf("result should contain new comment ID, got: %s", text)
	}
	if !strings.Contains(text, "Great work!") {
		t.Errorf("result should contain content, got: %s", text)
	}
}

// TestDriveDeleteComment tests TestableDriveDeleteComment.
func TestDriveDeleteComment(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	var deletedFileID, deletedCommentID string
	fixtures.MockService.DeleteCommentFunc = func(_ context.Context, fileID string, commentID string) error {
		deletedFileID = fileID
		deletedCommentID = commentID
		return nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123", "comment_id": "comment1"})
	result, err := TestableDriveDeleteComment(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, `"success":true`) {
		t.Errorf("result should contain success, got: %s", text)
	}
	if deletedFileID != "file123" {
		t.Errorf("got file_id %q, want %q", deletedFileID, "file123")
	}
	if deletedCommentID != "comment1" {
		t.Errorf("got comment_id %q, want %q", deletedCommentID, "comment1")
	}
}

// TestDriveCreateReply tests TestableDriveCreateReply.
func TestDriveCreateReply(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.CreateReplyFunc = func(_ context.Context, fileID string, commentID string, reply *drive.Reply, _ string) (*drive.Reply, error) {
		reply.Id = "reply1"
		reply.CreatedTime = "2024-01-01T00:00:00Z"
		reply.Author = &drive.User{DisplayName: "Test User", EmailAddress: "test@example.com"}
		return reply, nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123", "comment_id": "comment1", "content": "I agree"})
	result, err := TestableDriveCreateReply(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "reply1") {
		t.Errorf("result should contain reply ID, got: %s", text)
	}
}

// TestDriveListRevisions tests TestableDriveListRevisions.
func TestDriveListRevisions(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.ListRevisionsFunc = func(_ context.Context, fileID string, _ string, _ int64, _ string) (*drive.RevisionList, error) {
		return &drive.RevisionList{
			Revisions: []*drive.Revision{
				{
					Id:           "rev1",
					ModifiedTime: "2024-01-01T00:00:00Z",
					Size:         1024,
					LastModifyingUser: &drive.User{
						DisplayName:  "Alice",
						EmailAddress: "alice@example.com",
					},
				},
				{
					Id:           "rev2",
					ModifiedTime: "2024-01-02T00:00:00Z",
					Size:         2048,
					LastModifyingUser: &drive.User{
						DisplayName:  "Bob",
						EmailAddress: "bob@example.com",
					},
				},
			},
		}, nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123"})
	result, err := TestableDriveListRevisions(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "rev1") {
		t.Errorf("result should contain rev1, got: %s", text)
	}
	if !strings.Contains(text, `"count":2`) {
		t.Errorf("result should contain count of 2, got: %s", text)
	}
}

// TestDriveGetRevision tests TestableDriveGetRevision.
func TestDriveGetRevision(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.GetRevisionFunc = func(_ context.Context, fileID string, revisionID string, _ string) (*drive.Revision, error) {
		return &drive.Revision{
			Id:           revisionID,
			ModifiedTime: "2024-01-01T00:00:00Z",
			Size:         1024,
			MimeType:     "application/pdf",
			LastModifyingUser: &drive.User{
				DisplayName:  "Alice",
				EmailAddress: "alice@example.com",
			},
		}, nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123", "revision_id": "rev1"})
	result, err := TestableDriveGetRevision(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "rev1") {
		t.Errorf("result should contain revision ID, got: %s", text)
	}
	if !strings.Contains(text, "alice@example.com") {
		t.Errorf("result should contain author, got: %s", text)
	}
}

// TestDriveDownloadRevision tests TestableDriveDownloadRevision.
func TestDriveDownloadRevision(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.GetFileFunc = func(_ context.Context, fileID string, _ string) (*drive.File, error) {
		return &drive.File{
			Id:       fileID,
			Name:     "test.txt",
			MimeType: "text/plain",
			Size:     100,
		}, nil
	}
	fixtures.MockService.DownloadRevisionFunc = func(_ context.Context, fileID string, revisionID string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("revision content here")), nil
	}

	request := common.CreateMCPRequest(map[string]any{"file_id": "file123", "revision_id": "rev1"})
	result, err := TestableDriveDownloadRevision(context.Background(), request, fixtures.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "revision content here") {
		t.Errorf("result should contain revision content, got: %s", text)
	}
	if !strings.Contains(text, "utf-8") {
		t.Errorf("result should indicate utf-8 encoding for text, got: %s", text)
	}
}

// TestCreateFileWithBytesReader verifies that CreateFile works correctly with bytes.NewReader.
// This tests the fix for review comment #2750034117.
func TestCreateFileWithBytesReader(t *testing.T) {
	fixtures := NewDriveTestFixtures()

	// Test that bytes.NewReader is properly handled
	binaryData := []byte{0x00, 0x01, 0x02, 0xFF, 0xFE, 0xFD}
	file := &drive.File{
		Name:     "binary.bin",
		MimeType: "application/octet-stream",
	}

	// Use bytes.NewReader like the fixed code does
	result, err := fixtures.MockService.CreateFile(context.Background(), file, bytes.NewReader(binaryData))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify the file was created
	if result.Id == "" {
		t.Error("expected file to have an ID")
	}

	// The mock reads the content and sets Size
	if result.Size != int64(len(binaryData)) {
		t.Errorf("got size %d, want %d", result.Size, len(binaryData))
	}
}

// TestDriveCreateFolderReturnsCanonicalID checks that drive_create_folder emits
// the shared Drive id and keeps folder_id as a deprecated alias of that same id.
func TestDriveCreateFolderReturnsCanonicalID(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	var created *drive.File
	fixtures.MockService.CreateFileFunc = func(_ context.Context, file *drive.File, _ io.Reader) (*drive.File, error) {
		file.Id = "created-folder"
		file.CreatedTime = "2024-02-01T12:00:00Z"
		file.WebViewLink = "https://drive.google.com/drive/folders/created-folder"
		created = file
		return file, nil
	}

	result, err := TestableDriveCreateFolder(context.Background(), common.CreateMCPRequest(map[string]any{
		"name": "Notes",
	}), fixtures.Deps)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("create folder error: %s", result.Content[0].(*mcp.TextContent).Text)
	}

	payload := parseResult(t, result)
	if payload["id"] != created.Id || payload["folder_id"] != created.Id {
		t.Fatalf("id = %v, folder_id = %v, want both %q", payload["id"], payload["folder_id"], created.Id)
	}
}

// deprecatedOutputAliases are camelCase (or otherwise non-canonical) keys kept for one release.
// folder_id is already snake_case; drive_create_folder asserts it as the alias of id directly.
var deprecatedOutputAliases = map[string]string{
	"md5Checksum": "md5_checksum",
}

// TestDriveOutputKeySchema pins the output keys of drive_list, drive_search,
// drive_get, and drive_create_folder. The file fixtures are fully populated so
// every conditional metadata key is present. Non-deprecated keys must be
// snake_case, and canonical id / md5_checksum must sit beside their aliases.
func TestDriveOutputKeySchema(t *testing.T) {
	fixtures := NewDriveTestFixtures()
	fixtures.MockService.ListFilesFunc = func(context.Context, *ListFilesOptions) (*drive.FileList, error) {
		return &drive.FileList{Files: []*drive.File{outputSchemaFile()}, NextPageToken: "next-page"}, nil
	}
	fixtures.MockService.GetFileFunc = func(_ context.Context, fileID string, _ string) (*drive.File, error) {
		switch fileID {
		case "file-schema":
			return outputSchemaFile(), nil
		case "parent-folder":
			return &drive.File{Id: "parent-folder", Name: "Projects"}, nil
		default:
			return nil, fmt.Errorf("unexpected file %s", fileID)
		}
	}

	listKeys := []string{"count", "files", "folder_id", "next_page_token", "truncated"}
	searchKeys := []string{"count", "files", "next_page_token", "truncated"}
	fileKeys := []string{
		"created_time", "id", "md5Checksum", "md5_checksum", "mime_type",
		"modified_time", "name", "path", "size", "url",
	}
	getKeys := []string{
		"created_time", "description", "download_url", "id", "md5Checksum", "md5_checksum",
		"mime_type", "modified_time", "name", "owners", "parents", "path", "size",
		"starred", "trashed", "url",
	}
	folderKeys := []string{"created_time", "folder_id", "id", "name", "url"}

	t.Run("drive_list", func(t *testing.T) {
		payload := callDriveTool(t, TestableDriveList, fixtures, map[string]any{"folder_id": "parent-folder"})
		assertExactKeys(t, payload, listKeys)
		assertSnakeCaseOutputKeys(t, payload)
		file := firstFile(t, payload)
		assertExactKeys(t, file, fileKeys)
		assertCanonicalFileKeys(t, file)
	})

	t.Run("drive_search", func(t *testing.T) {
		payload := callDriveTool(t, TestableDriveSearch, fixtures, map[string]any{"query": "schema"})
		assertExactKeys(t, payload, searchKeys)
		assertSnakeCaseOutputKeys(t, payload)
		file := firstFile(t, payload)
		assertExactKeys(t, file, fileKeys)
		assertCanonicalFileKeys(t, file)
	})

	t.Run("drive_get", func(t *testing.T) {
		payload := callDriveTool(t, TestableDriveGet, fixtures, map[string]any{"file_id": "file-schema"})
		assertExactKeys(t, payload, getKeys)
		assertSnakeCaseOutputKeys(t, payload)
		assertCanonicalFileKeys(t, payload)
		owners, ok := payload["owners"].([]any)
		if !ok || len(owners) != 1 {
			t.Fatalf("owners = %#v", payload["owners"])
		}
		owner, ok := owners[0].(map[string]any)
		if !ok {
			t.Fatalf("owner type = %T", owners[0])
		}
		assertExactKeys(t, owner, []string{"display_name", "email"})
	})

	t.Run("drive_create_folder", func(t *testing.T) {
		payload := callDriveTool(t, TestableDriveCreateFolder, fixtures, map[string]any{"name": "Notes"})
		assertExactKeys(t, payload, folderKeys)
		assertSnakeCaseOutputKeys(t, payload)
		if payload["id"] != "newfile001" || payload["folder_id"] != payload["id"] {
			t.Fatalf("id = %v, folder_id = %v, want both newfile001", payload["id"], payload["folder_id"])
		}
	})
}

func outputSchemaFile() *drive.File {
	return &drive.File{
		Id:             "file-schema",
		Name:           "schema.bin",
		MimeType:       "application/octet-stream",
		Size:           42,
		Md5Checksum:    "abc123deadbeef",
		CreatedTime:    "2024-02-01T12:00:00Z",
		ModifiedTime:   "2024-02-02T12:00:00Z",
		WebViewLink:    "https://drive.google.com/file/d/file-schema/view",
		WebContentLink: "https://drive.google.com/uc?id=file-schema",
		Description:    "schema fixture",
		Starred:        true,
		Trashed:        true,
		Parents:        []string{"parent-folder"},
		Owners: []*drive.User{{
			EmailAddress: "owner@example.com",
			DisplayName:  "Owner",
		}},
	}
}

func callDriveTool(t *testing.T, fn func(context.Context, *mcp.CallToolRequest, *DriveHandlerDeps) (*mcp.CallToolResult, error), fixtures *DriveTestFixtures, args map[string]any) map[string]any {
	t.Helper()
	result, err := fn(context.Background(), common.CreateMCPRequest(args), fixtures.Deps)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("tool error: %s", result.Content[0].(*mcp.TextContent).Text)
	}
	return parseResult(t, result)
}

func firstFile(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	files, ok := payload["files"].([]any)
	if !ok || len(files) != 1 {
		t.Fatalf("files = %#v", payload["files"])
	}
	file, ok := files[0].(map[string]any)
	if !ok {
		t.Fatalf("file type = %T", files[0])
	}
	return file
}

func assertCanonicalFileKeys(t *testing.T, file map[string]any) {
	t.Helper()
	if file["id"] != "file-schema" {
		t.Errorf("id = %v, want file-schema", file["id"])
	}
	if _, ok := file["md5_checksum"]; !ok {
		t.Error("missing canonical md5_checksum")
	}
	if file["md5Checksum"] != file["md5_checksum"] {
		t.Errorf("md5Checksum = %v, want %v", file["md5Checksum"], file["md5_checksum"])
	}
}

func assertExactKeys(t *testing.T, payload map[string]any, want []string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(payload))
	wantKeys := slices.Clone(want)
	slices.Sort(wantKeys)
	if !slices.Equal(got, wantKeys) {
		t.Errorf("keys = %q, want %q", got, wantKeys)
	}
}

func assertSnakeCaseOutputKeys(t *testing.T, v any) {
	t.Helper()
	switch val := v.(type) {
	case map[string]any:
		for key, child := range val {
			if canonical, ok := deprecatedOutputAliases[key]; ok {
				if _, present := val[canonical]; !present {
					t.Errorf("deprecated key %q present without canonical %q", key, canonical)
				}
			} else if !isSnakeCaseKey(key) {
				t.Errorf("non-deprecated key %q is not snake_case", key)
			}
			assertSnakeCaseOutputKeys(t, child)
		}
	case []any:
		for _, child := range val {
			assertSnakeCaseOutputKeys(t, child)
		}
	}
}

func isSnakeCaseKey(key string) bool {
	if key == "" || strings.Contains(key, "__") {
		return false
	}
	for i, r := range key {
		switch {
		case r == '_' && i > 0:
		case unicode.IsDigit(r) && i > 0:
		case unicode.IsLower(r) && unicode.IsLetter(r):
		default:
			return false
		}
	}
	return true
}
