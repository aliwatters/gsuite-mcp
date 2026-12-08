package appsscript

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"google.golang.org/api/option"
	scriptapi "google.golang.org/api/script/v1"
)

const googleUserInfoURL = "https://www.googleapis.com/oauth2/v2/userinfo"

// ProcessListOptions filters a processes.listScriptProcesses call.
type ProcessListOptions struct {
	PageSize     int64
	PageToken    string
	ProcessTypes []string
	Statuses     []string
}

// AppsScriptService is the Apps Script API surface used by tool handlers.
type AppsScriptService interface {
	VerifiedAccount(ctx context.Context) (string, error)
	CreateProject(ctx context.Context, title string) (*scriptapi.Project, error)
	GetProject(ctx context.Context, scriptID string) (*scriptapi.Project, error)
	GetContent(ctx context.Context, scriptID string) (*scriptapi.Content, error)
	UpdateContent(ctx context.Context, scriptID string, content *scriptapi.Content) (*scriptapi.Content, error)
	ListScriptProcesses(ctx context.Context, scriptID string, opts ProcessListOptions) (*scriptapi.ListScriptProcessesResponse, error)
}

// RealAppsScriptService calls the Apps Script API.
type RealAppsScriptService struct {
	service *scriptapi.Service
	client  *http.Client
}

// NewRealAppsScriptService wraps an Apps Script API client and the HTTP client
// used to verify the token's account identity.
func NewRealAppsScriptService(service *scriptapi.Service, client *http.Client) *RealAppsScriptService {
	return &RealAppsScriptService{service: service, client: client}
}

// VerifiedAccount reads the email of the authenticated token from Google userinfo.
func (s *RealAppsScriptService) VerifiedAccount(ctx context.Context) (string, error) {
	if s == nil || s.client == nil {
		return "", fmt.Errorf("verifying Apps Script account: http client is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleUserInfoURL, nil)
	if err != nil {
		return "", fmt.Errorf("verifying Apps Script account: %w", err)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("verifying Apps Script account: %w", err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode != http.StatusOK {
		if readErr != nil {
			return "", fmt.Errorf("verifying Apps Script account: userinfo status %s (reading body: %w)", resp.Status, readErr)
		}
		return "", fmt.Errorf("verifying Apps Script account: userinfo status %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	if readErr != nil {
		return "", fmt.Errorf("verifying Apps Script account: reading userinfo: %w", readErr)
	}
	var userinfo struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(body, &userinfo); err != nil {
		return "", fmt.Errorf("verifying Apps Script account: parsing userinfo: %w", err)
	}
	email := strings.TrimSpace(userinfo.Email)
	if email == "" {
		return "", fmt.Errorf("verifying Apps Script account: userinfo response did not include an email")
	}
	return email, nil
}

// CreateProject creates a new private standalone project. ParentId is left unset
// so the API does not bind the script to a container file.
func (s *RealAppsScriptService) CreateProject(ctx context.Context, title string) (*scriptapi.Project, error) {
	if s == nil || s.service == nil {
		return nil, fmt.Errorf("creating Apps Script project: service is not configured")
	}
	return s.service.Projects.Create(&scriptapi.CreateProjectRequest{Title: title}).Context(ctx).Do()
}

// GetProject reads project metadata.
func (s *RealAppsScriptService) GetProject(ctx context.Context, scriptID string) (*scriptapi.Project, error) {
	if s == nil || s.service == nil {
		return nil, fmt.Errorf("getting Apps Script project: service is not configured")
	}
	return s.service.Projects.Get(scriptID).Context(ctx).Do()
}

// GetContent reads the project's files, including the manifest.
func (s *RealAppsScriptService) GetContent(ctx context.Context, scriptID string) (*scriptapi.Content, error) {
	if s == nil || s.service == nil {
		return nil, fmt.Errorf("getting Apps Script content: service is not configured")
	}
	return s.service.Projects.GetContent(scriptID).Context(ctx).Do()
}

// UpdateContent replaces the project's HEAD files.
func (s *RealAppsScriptService) UpdateContent(ctx context.Context, scriptID string, content *scriptapi.Content) (*scriptapi.Content, error) {
	if s == nil || s.service == nil {
		return nil, fmt.Errorf("updating Apps Script content: service is not configured")
	}
	return s.service.Projects.UpdateContent(scriptID, content).Context(ctx).Do()
}

// ListScriptProcesses lists executions for one project.
func (s *RealAppsScriptService) ListScriptProcesses(ctx context.Context, scriptID string, opts ProcessListOptions) (*scriptapi.ListScriptProcessesResponse, error) {
	if s == nil || s.service == nil {
		return nil, fmt.Errorf("listing Apps Script processes: service is not configured")
	}
	call := s.service.Processes.ListScriptProcesses().Context(ctx).ScriptId(scriptID)
	if opts.PageSize > 0 {
		call = call.PageSize(opts.PageSize)
	}
	if opts.PageToken != "" {
		call = call.PageToken(opts.PageToken)
	}
	if len(opts.ProcessTypes) > 0 {
		call = call.ScriptProcessFilterTypes(opts.ProcessTypes...)
	}
	if len(opts.Statuses) > 0 {
		call = call.ScriptProcessFilterStatuses(opts.Statuses...)
	}
	return call.Do()
}

// NewAppsScriptService builds an Apps Script client from an authenticated HTTP client.
func NewAppsScriptService(ctx context.Context, client *http.Client) (AppsScriptService, error) {
	srv, err := scriptapi.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, fmt.Errorf("creating apps script service: %w", err)
	}
	return NewRealAppsScriptService(srv, client), nil
}
