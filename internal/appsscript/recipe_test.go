package appsscript

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/aliwatters/gsuite-mcp/docs/recipes"
)

func TestGmailRecipeSourceMatchesCanonicalFile(t *testing.T) {
	disk, err := os.ReadFile("../../docs/recipes/gmail-newsletter-retention.gs")
	if err != nil {
		t.Fatalf("read canonical recipe: %v", err)
	}
	if recipes.GmailNewsletterRetentionSource != string(disk) {
		t.Fatalf("embedded source len %d differs from docs file len %d", len(recipes.GmailNewsletterRetentionSource), len(disk))
	}
	plan := gmailPlan(t)
	var code string
	for _, file := range plan.Files {
		if file.Name == fileNameCode && file.Type == fileTypeServerJS {
			code = file.Source
		}
	}
	if code != string(disk) {
		t.Fatalf("provisioned Code source len %d differs from canonical len %d", len(code), len(disk))
	}
}

func TestGmailRecipeManifest(t *testing.T) {
	plan := gmailPlan(t)
	if plan.Title != gmailNewsletterRetentionTitle {
		t.Fatalf("title = %q", plan.Title)
	}
	if plan.TimeZone != "UTC" {
		t.Fatalf("time zone = %q", plan.TimeZone)
	}
	var manifest string
	for _, file := range plan.Files {
		if file.Name == fileNameManifest {
			if file.Type != fileTypeJSON {
				t.Fatalf("manifest type = %q", file.Type)
			}
			manifest = file.Source
		}
	}
	var doc manifestDoc
	if err := json.Unmarshal([]byte(manifest), &doc); err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if doc.TimeZone != "UTC" || doc.RuntimeVersion != "V8" || doc.ExceptionLogging != "STACKDRIVER" {
		t.Fatalf("manifest = %+v", doc)
	}
	if doc.Dependencies == nil || len(doc.Dependencies.EnabledAdvancedServices) != 1 {
		t.Fatalf("advanced services = %+v", doc.Dependencies)
	}
	svc := doc.Dependencies.EnabledAdvancedServices[0]
	if svc.UserSymbol != "Gmail" || svc.ServiceID != "gmail" || svc.Version != "v1" {
		t.Fatalf("gmail service = %+v", svc)
	}
	if plan.Summary.RuntimeVersion != "V8" || plan.Summary.TimeZone != "UTC" || len(plan.Summary.AdvancedServices) != 1 {
		t.Fatalf("summary = %+v", plan.Summary)
	}
}

func TestAssembleRecipeRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		req  recipeRequest
		want string
	}{
		{name: "unknown", req: recipeRequest{Recipe: "other"}, want: "unknown recipe"},
		{name: "both", req: recipeRequest{Recipe: recipeGmailNewsletterRetention, SourceSet: true, Source: "function x(){}"}, want: "not both"},
		{name: "empty", req: recipeRequest{}, want: "required"},
		{name: "email title", req: recipeRequest{Recipe: recipeGmailNewsletterRetention, Title: "Owner user@example.com", TitleSet: true}, want: "email address"},
		{name: "empty title", req: recipeRequest{Recipe: recipeGmailNewsletterRetention, Title: "  ", TitleSet: true}, want: "must not be empty"},
		{name: "local zone", req: recipeRequest{Recipe: recipeGmailNewsletterRetention, TimeZone: "Local"}, want: "IANA"},
		{name: "spaced zone", req: recipeRequest{Recipe: recipeGmailNewsletterRetention, TimeZone: "America/New York"}, want: "IANA"},
		{name: "bad zone", req: recipeRequest{Recipe: recipeGmailNewsletterRetention, TimeZone: "Not/AZone"}, want: "not a valid IANA"},
		{name: "custom needs title", req: recipeRequest{SourceSet: true, Source: "function x(){}"}, want: "title is required"},
		{name: "source and files", req: recipeRequest{Title: "Custom", TitleSet: true, SourceSet: true, Source: "function x(){}", FilesSet: true, Files: []inputFile{{Name: "Code", Source: "function y(){}"}}}, want: "not both"},
		{name: "manifest file", req: recipeRequest{Title: "Custom", TitleSet: true, FilesSet: true, Files: []inputFile{{Name: "appsscript", Type: "JSON", Source: "{}"}}}, want: "generated"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := assembleRecipe(tc.req)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestAssembleRecipeAcceptsIANATimeZoneAndCustomServices(t *testing.T) {
	plan, err := assembleRecipe(recipeRequest{
		Title:       "Custom Recipe",
		TitleSet:    true,
		TimeZone:    "America/Los_Angeles",
		Source:      "function hello() {}\n",
		SourceSet:   true,
		Services:    []serviceSpec{{UserSymbol: "Gmail", ServiceID: "gmail", Version: "v1"}},
		ServicesSet: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.TimeZone != "America/Los_Angeles" {
		t.Fatalf("time zone = %q", plan.TimeZone)
	}
	if plan.Name != "" || plan.Title != "Custom Recipe" {
		t.Fatalf("plan = %+v", plan)
	}
	var code, manifest string
	for _, file := range plan.Files {
		switch file.Name {
		case fileNameCode:
			code = file.Source
		case fileNameManifest:
			manifest = file.Source
		}
	}
	if code != "function hello() {}\n" {
		t.Fatalf("source = %q", code)
	}
	if !strings.Contains(manifest, `"timeZone":"America/Los_Angeles"`) || !strings.Contains(manifest, `"userSymbol":"Gmail"`) {
		t.Fatalf("manifest = %s", manifest)
	}
}

func TestAssembleRecipeAcceptsAdminDirectoryVersion(t *testing.T) {
	plan, err := assembleRecipe(recipeRequest{
		Title:       "Directory recipe",
		TitleSet:    true,
		Source:      "function hello() {}\n",
		SourceSet:   true,
		Services:    []serviceSpec{{UserSymbol: "AdminDirectory", ServiceID: "admin", Version: "directory_v1"}},
		ServicesSet: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(planFile(plan, fileNameManifest).Source, `"version":"directory_v1"`) {
		t.Fatal("manifest omitted the Admin Directory version")
	}
}

func gmailPlan(t *testing.T) assembledRecipe {
	t.Helper()
	plan, err := assembleRecipe(recipeRequest{Recipe: recipeGmailNewsletterRetention})
	if err != nil {
		t.Fatalf("assemble gmail recipe: %v", err)
	}
	return plan
}
