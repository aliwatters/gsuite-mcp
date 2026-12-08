package appsscript

// toolFile is one uploaded or stored script file in a tool response.
type toolFile struct {
	Name   string  `json:"name"`
	Type   string  `json:"type"`
	SHA256 string  `json:"sha256"`
	Bytes  int     `json:"bytes"`
	Source *string `json:"source,omitempty"`
}

// toolChange is a file whose content would change or did change.
type toolChange struct {
	Name         string `json:"name"`
	Type         string `json:"type,omitempty"`
	SHA256Before string `json:"sha256_before,omitempty"`
	SHA256After  string `json:"sha256_after,omitempty"`
}

// toolService is one Advanced service in a manifest summary.
type toolService struct {
	UserSymbol string `json:"user_symbol"`
	ServiceID  string `json:"service_id"`
	Version    string `json:"version"`
}

// toolManifest is the manifest subset returned to the caller.
type toolManifest struct {
	TimeZone         string        `json:"time_zone"`
	RuntimeVersion   string        `json:"runtime_version"`
	AdvancedServices []toolService `json:"advanced_services"`
}

type provisionResponse struct {
	Action                   string       `json:"action"`
	Account                  string       `json:"account"`
	Recipe                   string       `json:"recipe,omitempty"`
	ScriptID                 string       `json:"script_id,omitempty"`
	Title                    string       `json:"title"`
	RequestedTitle           string       `json:"requested_title,omitempty"`
	ParentID                 string       `json:"parent_id,omitempty"`
	EditorURL                string       `json:"editor_url,omitempty"`
	VerifiedReadback         bool         `json:"verified_readback"`
	ConfirmationRequired     bool         `json:"confirmation_required"`
	ConfirmationInstructions string       `json:"confirmation_instructions,omitempty"`
	ExistingCode             bool         `json:"existing_code,omitempty"`
	Files                    []toolFile   `json:"files"`
	ManifestSummary          toolManifest `json:"manifest_summary"`
	ChangedFiles             []toolChange `json:"changed_files,omitempty"`
	TriggerStatus            string       `json:"trigger_status,omitempty"`
	ProcessListError         string       `json:"process_list_error,omitempty"`
	PlannedAction            string       `json:"planned_action,omitempty"`
	ExecutionPathNote        string       `json:"execution_path_note"`
	NextSteps                []string     `json:"next_steps"`
}

type projectResponse struct {
	Account         string        `json:"account"`
	ScriptID        string        `json:"script_id"`
	Title           string        `json:"title"`
	ParentID        string        `json:"parent_id,omitempty"`
	CreateTime      string        `json:"create_time,omitempty"`
	UpdateTime      string        `json:"update_time,omitempty"`
	EditorURL       string        `json:"editor_url"`
	Files           []toolFile    `json:"files"`
	ManifestSummary *toolManifest `json:"manifest_summary,omitempty"`
	ManifestError   string        `json:"manifest_error,omitempty"`
}

type executionRecord struct {
	FunctionName  string `json:"function_name"`
	ProcessType   string `json:"process_type"`
	ProcessStatus string `json:"process_status"`
	StartTime     string `json:"start_time"`
	Duration      string `json:"duration"`
}

type executionsResponse struct {
	Account       string            `json:"account"`
	ScriptID      string            `json:"script_id"`
	Executions    []executionRecord `json:"executions"`
	NextPageToken string            `json:"next_page_token,omitempty"`
}
