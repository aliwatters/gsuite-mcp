package appsscript

import (
	"context"

	scriptapi "google.golang.org/api/script/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// MockAppsScriptService is an AppsScriptService for unit tests.
type MockAppsScriptService struct {
	VerifiedEmail    string
	VerifiedEmailErr error

	Project      *scriptapi.Project
	Content      *scriptapi.Content
	Readback     *scriptapi.Content
	Processes    *scriptapi.ListScriptProcessesResponse
	NilProject   bool
	NilContent   bool
	NilReadback  bool
	NilProcesses bool

	CreateErr     error
	GetProjectErr error
	GetContentErr error
	ReadbackErr   error
	UpdateErr     error
	ListErr       error

	Trace           []string
	CreateCalls     []string
	GetProjectCalls []string
	GetContentCalls []string
	UpdateCalls     []mockUpdate
	ListCalls       []mockList
	updateCount     int
	lastUpdate      *scriptapi.Content
}

type mockUpdate struct {
	ScriptID string
	Content  *scriptapi.Content
}

type mockList struct {
	ScriptID string
	Opts     ProcessListOptions
}

// NewMockAppsScriptService returns a mock whose verified email is the shared test account.
func NewMockAppsScriptService() *MockAppsScriptService {
	return &MockAppsScriptService{VerifiedEmail: common.TestEmail}
}

func (m *MockAppsScriptService) trace(name string) {
	m.Trace = append(m.Trace, name)
}

// VerifiedAccount returns the configured email without calling Google.
func (m *MockAppsScriptService) VerifiedAccount(ctx context.Context) (string, error) {
	m.trace("verify")
	if m.VerifiedEmailErr != nil {
		return "", m.VerifiedEmailErr
	}
	if m.VerifiedEmail != "" {
		return m.VerifiedEmail, nil
	}
	return common.TestEmail, nil
}

// CreateProject records the title and returns a standalone project id.
func (m *MockAppsScriptService) CreateProject(ctx context.Context, title string) (*scriptapi.Project, error) {
	m.trace("create")
	m.CreateCalls = append(m.CreateCalls, title)
	if m.CreateErr != nil {
		return nil, m.CreateErr
	}
	return &scriptapi.Project{ScriptId: "script-id-123", Title: title}, nil
}

// GetProject records the id and returns the preset project.
func (m *MockAppsScriptService) GetProject(ctx context.Context, scriptID string) (*scriptapi.Project, error) {
	m.trace("get_project")
	m.GetProjectCalls = append(m.GetProjectCalls, scriptID)
	if m.GetProjectErr != nil {
		return nil, m.GetProjectErr
	}
	if m.NilProject {
		return nil, nil
	}
	if m.Project != nil {
		project := *m.Project
		if project.ScriptId == "" {
			project.ScriptId = scriptID
		}
		return &project, nil
	}
	return &scriptapi.Project{ScriptId: scriptID, Title: "Existing project"}, nil
}

// GetContent returns the existing content, or the uploaded content after UpdateContent.
func (m *MockAppsScriptService) GetContent(ctx context.Context, scriptID string) (*scriptapi.Content, error) {
	m.trace("get_content")
	m.GetContentCalls = append(m.GetContentCalls, scriptID)
	if m.updateCount > 0 {
		if m.ReadbackErr != nil {
			return nil, m.ReadbackErr
		}
		if m.NilReadback {
			return nil, nil
		}
		if m.Readback != nil {
			return cloneContent(m.Readback), nil
		}
		if m.lastUpdate != nil {
			return cloneContent(m.lastUpdate), nil
		}
	}
	if m.GetContentErr != nil {
		return nil, m.GetContentErr
	}
	if m.NilContent {
		return nil, nil
	}
	if m.Content != nil {
		return cloneContent(m.Content), nil
	}
	return &scriptapi.Content{ScriptId: scriptID}, nil
}

// UpdateContent records the write and stores it for the following readback.
func (m *MockAppsScriptService) UpdateContent(ctx context.Context, scriptID string, content *scriptapi.Content) (*scriptapi.Content, error) {
	m.trace("update")
	m.UpdateCalls = append(m.UpdateCalls, mockUpdate{ScriptID: scriptID, Content: cloneContent(content)})
	if m.UpdateErr != nil {
		return nil, m.UpdateErr
	}
	m.updateCount++
	m.lastUpdate = cloneContent(content)
	if m.lastUpdate != nil {
		m.lastUpdate.ScriptId = scriptID
	}
	return cloneContent(m.lastUpdate), nil
}

// ListScriptProcesses records the filter and returns the preset page.
func (m *MockAppsScriptService) ListScriptProcesses(ctx context.Context, scriptID string, opts ProcessListOptions) (*scriptapi.ListScriptProcessesResponse, error) {
	m.trace("list_processes")
	m.ListCalls = append(m.ListCalls, mockList{ScriptID: scriptID, Opts: opts})
	if m.ListErr != nil {
		return nil, m.ListErr
	}
	if m.NilProcesses {
		return nil, nil
	}
	if m.Processes != nil {
		return m.Processes, nil
	}
	return &scriptapi.ListScriptProcessesResponse{}, nil
}

func cloneContent(in *scriptapi.Content) *scriptapi.Content {
	if in == nil {
		return nil
	}
	out := *in
	out.Files = cloneFiles(in.Files)
	return &out
}

func cloneFiles(files []*scriptapi.File) []*scriptapi.File {
	if files == nil {
		return nil
	}
	out := make([]*scriptapi.File, len(files))
	for i, file := range files {
		if file == nil {
			continue
		}
		cp := *file
		out[i] = &cp
	}
	return out
}
