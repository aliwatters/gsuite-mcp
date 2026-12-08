package appsscript

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	scriptapi "google.golang.org/api/script/v1"

	"github.com/aliwatters/gsuite-mcp/docs/recipes"
)

const (
	recipeGmailNewsletterRetention = "gmail-newsletter-retention"
	gmailNewsletterRetentionTitle  = "Gmail Newsletter Retention"
	fileNameCode                   = "Code"
	fileNameManifest               = "appsscript"
	fileTypeServerJS               = "SERVER_JS"
	fileTypeHTML                   = "HTML"
	fileTypeJSON                   = "JSON"
	runtimeV8                      = "V8"
	exceptionLoggingStackdriver    = "STACKDRIVER"
	defaultTimeZone                = "UTC"
	triggerInspectPageSize         = 50
)

var emailLike = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9](?:[a-z0-9\-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9\-]*[a-z0-9])?)+`)

type serviceSpec struct {
	UserSymbol string
	ServiceID  string
	Version    string
}

type inputFile struct {
	Name   string
	Type   string
	Source string
}

type recipeRequest struct {
	Recipe              string
	Title               string
	TitleSet            bool
	TimeZone            string
	ScriptID            string
	ConfirmUpdateActive bool
	DryRun              bool
	Source              string
	SourceSet           bool
	Files               []inputFile
	FilesSet            bool
	Services            []serviceSpec
	ServicesSet         bool
}

type assembledRecipe struct {
	Name     string
	Title    string
	TimeZone string
	Files    []*scriptapi.File
	Summary  toolManifest
}

type manifestDoc struct {
	TimeZone         string        `json:"timeZone"`
	RuntimeVersion   string        `json:"runtimeVersion"`
	ExceptionLogging string        `json:"exceptionLogging"`
	Dependencies     *manifestDeps `json:"dependencies,omitempty"`
}

type manifestDeps struct {
	EnabledAdvancedServices []manifestService `json:"enabledAdvancedServices"`
}

type manifestService struct {
	UserSymbol string `json:"userSymbol"`
	ServiceID  string `json:"serviceId"`
	Version    string `json:"version"`
}

func assembleRecipe(req recipeRequest) (assembledRecipe, error) {
	custom := req.SourceSet || req.FilesSet || req.ServicesSet
	switch {
	case req.Recipe != "" && custom:
		return assembledRecipe{}, fmt.Errorf("pass either recipe or custom source, files, and advanced_services, not both")
	case req.Recipe == "" && !req.SourceSet && !req.FilesSet:
		return assembledRecipe{}, fmt.Errorf("recipe or custom source or files is required")
	case req.SourceSet && req.FilesSet:
		return assembledRecipe{}, fmt.Errorf("pass source or files, not both")
	}

	timeZone, err := validateTimeZone(req.TimeZone)
	if err != nil {
		return assembledRecipe{}, err
	}

	var (
		name     string
		fallback string
		filesIn  []inputFile
		services []serviceSpec
	)
	switch req.Recipe {
	case "":
		filesIn = req.Files
		if req.SourceSet {
			filesIn = []inputFile{{Name: fileNameCode, Type: fileTypeServerJS, Source: req.Source}}
		}
		services = req.Services
	case recipeGmailNewsletterRetention:
		if recipes.GmailNewsletterRetentionSource == "" {
			return assembledRecipe{}, fmt.Errorf("built-in recipe %s source is empty", recipeGmailNewsletterRetention)
		}
		name = recipeGmailNewsletterRetention
		fallback = gmailNewsletterRetentionTitle
		filesIn = []inputFile{{
			Name:   fileNameCode,
			Type:   fileTypeServerJS,
			Source: recipes.GmailNewsletterRetentionSource,
		}}
		services = []serviceSpec{{UserSymbol: "Gmail", ServiceID: "gmail", Version: "v1"}}
	default:
		return assembledRecipe{}, fmt.Errorf("unknown recipe %q; supported recipes: %s", req.Recipe, recipeGmailNewsletterRetention)
	}

	title, err := validateTitle(req.Title, req.TitleSet, fallback)
	if err != nil {
		return assembledRecipe{}, err
	}
	for i := range services {
		if err := validateService(services[i]); err != nil {
			return assembledRecipe{}, err
		}
	}
	built, summary, err := buildFiles(filesIn, services, timeZone)
	if err != nil {
		return assembledRecipe{}, err
	}
	return assembledRecipe{Name: name, Title: title, TimeZone: timeZone, Files: built, Summary: summary}, nil
}

func validateTitle(title string, titleSet bool, fallback string) (string, error) {
	if titleSet {
		title = strings.TrimSpace(title)
		if title == "" {
			return "", fmt.Errorf("title must not be empty")
		}
		if emailLike.MatchString(title) {
			return "", fmt.Errorf("title must not contain an email address")
		}
		return title, nil
	}
	if fallback == "" {
		return "", fmt.Errorf("title is required when recipe is omitted")
	}
	return fallback, nil
}

func validateTimeZone(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		name = defaultTimeZone
	}
	if strings.EqualFold(name, "Local") || strings.ContainsAny(name, " \t") {
		return "", fmt.Errorf("time_zone %q must be an IANA name such as UTC or America/Los_Angeles", raw)
	}
	loc, err := time.LoadLocation(name)
	if err != nil || loc == nil {
		return "", fmt.Errorf("time_zone %q is not a valid IANA time zone", name)
	}
	zone := loc.String()
	if zone == "" || strings.EqualFold(zone, "Local") {
		return "", fmt.Errorf("time_zone %q must be an IANA name such as UTC or America/Los_Angeles", name)
	}
	return zone, nil
}

func validateService(spec serviceSpec) error {
	if !userSymbolPattern.MatchString(spec.UserSymbol) {
		return fmt.Errorf("advanced service user_symbol %q must be an identifier such as Gmail", spec.UserSymbol)
	}
	if !serviceIDPattern.MatchString(spec.ServiceID) {
		return fmt.Errorf("advanced service service_id %q is invalid", spec.ServiceID)
	}
	if !serviceVersionPattern.MatchString(spec.Version) {
		return fmt.Errorf("advanced service version %q must be an identifier such as v1 or directory_v1", spec.Version)
	}
	return nil
}

func buildFiles(code []inputFile, services []serviceSpec, timeZone string) ([]*scriptapi.File, toolManifest, error) {
	if len(code) == 0 {
		return nil, toolManifest{}, fmt.Errorf("recipe source is empty")
	}
	manifest, err := renderManifest(timeZone, services)
	if err != nil {
		return nil, toolManifest{}, err
	}
	files := make([]*scriptapi.File, 0, len(code)+1)
	seen := make(map[string]struct{}, len(code))
	for _, file := range code {
		name, fileType, err := normalizeUploadedFile(file)
		if err != nil {
			return nil, toolManifest{}, err
		}
		if _, ok := seen[name]; ok {
			return nil, toolManifest{}, fmt.Errorf("duplicate file %s", name)
		}
		seen[name] = struct{}{}
		if strings.TrimSpace(file.Source) == "" {
			return nil, toolManifest{}, fmt.Errorf("file %s source is empty", name)
		}
		files = append(files, &scriptapi.File{Name: name, Type: fileType, Source: file.Source})
	}
	files = append(files, &scriptapi.File{Name: fileNameManifest, Type: fileTypeJSON, Source: manifest})
	summary := toolManifest{
		TimeZone:         timeZone,
		RuntimeVersion:   runtimeV8,
		AdvancedServices: make([]toolService, 0, len(services)),
	}
	for _, spec := range services {
		summary.AdvancedServices = append(summary.AdvancedServices, toolService{
			UserSymbol: spec.UserSymbol,
			ServiceID:  spec.ServiceID,
			Version:    spec.Version,
		})
	}
	return files, summary, nil
}

func normalizeUploadedFile(file inputFile) (string, string, error) {
	name := strings.TrimSpace(file.Name)
	fileType := strings.TrimSpace(file.Type)
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".gs"):
		name = strings.TrimSpace(name[:len(name)-3])
		if fileType == "" {
			fileType = fileTypeServerJS
		}
	case strings.HasSuffix(lower, ".html"):
		name = strings.TrimSpace(name[:len(name)-5])
		if fileType == "" {
			fileType = fileTypeHTML
		}
	}
	if name == "" {
		return "", "", fmt.Errorf("file name is required")
	}
	if fileType == "" {
		fileType = fileTypeServerJS
	}
	if name == fileNameManifest || strings.EqualFold(name, "appsscript.json") || fileType == fileTypeJSON {
		return "", "", fmt.Errorf("do not include the appsscript manifest; it is generated")
	}
	if fileType != fileTypeServerJS && fileType != fileTypeHTML {
		return "", "", fmt.Errorf("file %s type must be SERVER_JS or HTML", name)
	}
	return name, fileType, nil
}

func renderManifest(timeZone string, services []serviceSpec) (string, error) {
	doc := manifestDoc{
		TimeZone:         timeZone,
		RuntimeVersion:   runtimeV8,
		ExceptionLogging: exceptionLoggingStackdriver,
	}
	if len(services) > 0 {
		doc.Dependencies = &manifestDeps{EnabledAdvancedServices: make([]manifestService, 0, len(services))}
		for _, spec := range services {
			doc.Dependencies.EnabledAdvancedServices = append(doc.Dependencies.EnabledAdvancedServices, manifestService{
				UserSymbol: spec.UserSymbol,
				ServiceID:  spec.ServiceID,
				Version:    spec.Version,
			})
		}
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("encoding appsscript manifest: %w", err)
	}
	return string(body), nil
}

func gmailExecutionNote() string {
	return "This uploads a private standalone project and stops before any mail change. scripts.run is not used: an API executable deployment plus a shared standard Cloud project per account adds more setup than it saves. Open the editor, run previewNewsletterRetention for a zero-mutation per-rule count, get owner approval, then run installDailyTrigger() once. Google's time-driven trigger runs the job. gsuite-mcp does not host the schedule."
}

func customExecutionNote() string {
	return "This uploads a private standalone project and stops. scripts.run is not used: an API executable deployment plus a shared standard Cloud project per account adds more setup than it saves. Preview the project in the editor and install any trigger there after the owner approves. gsuite-mcp does not host the schedule."
}

func executionNote(recipe string) string {
	if recipe == recipeGmailNewsletterRetention {
		return gmailExecutionNote()
	}
	return customExecutionNote()
}

func gmailNextSteps() []string {
	return []string{
		"Open the editor URL and confirm the Apps Script account matches the verified account in this response.",
		"In Project Settings, set Script Properties privately (APPROVED_SENDERS, APPROVED_LISTS, and any overrides). Do not put those values in the repository, an issue, or a chat log.",
		"Run previewNewsletterRetention in the editor. It is zero-mutation and reports per-rule counts. mutation_count must be 0.",
		"Stop for the mailbox owner to approve that preview before any live run.",
		"After approval, set Script Property DRY_RUN to false and run runNewsletterRetention once manually. Confirm Trash readback for the returned ids.",
		"Run installDailyTrigger once. It refuses while dry-run is still in effect and it dedupes to one daily trigger.",
		"Confirm one daily trigger, then confirm the first scheduled TIME_DRIVEN execution with appsscript_list_executions or the Apps Script Executions page.",
		"To pause, run removeTriggers() in the editor, or remove the trigger in the Triggers UI, then confirm the trigger count is 0.",
	}
}

func customNextSteps() []string {
	return []string{
		"Open the editor URL and confirm the Apps Script account matches the verified account in this response.",
		"Review the uploaded source in the editor before running it.",
		"Run the recipe's zero-mutation preview and obtain owner approval before any live run or trigger.",
		"Install schedules from the editor. This tool does not call scripts.run.",
		"Confirm the first scheduled run with appsscript_list_executions or the Apps Script Executions page.",
		"To pause, remove the trigger in the editor or the Triggers UI.",
	}
}

func nextSteps(recipe string) []string {
	if recipe == recipeGmailNewsletterRetention {
		return gmailNextSteps()
	}
	return customNextSteps()
}

const confirmationInstructions = "Review the changed files and pause active or time-driven triggers in the Apps Script editor before overwriting this project. Retry appsscript_provision_recipe with the same script_id and confirm_update_active true only after that review."
