package appsscript

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"google.golang.org/api/option"
	scriptapi "google.golang.org/api/script/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

func TestRealServiceCreateIsStandaloneAndVerifiesAccount(t *testing.T) {
	var createBody string
	var stored []byte
	var listQuery url.Values
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/oauth2/v2/userinfo":
			_, _ = io.WriteString(w, `{"email":"test@example.com"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects":
			posts++
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read create body: %v", err)
			}
			createBody = string(body)
			_, _ = io.WriteString(w, `{"scriptId":"script-id-123","title":"Gmail Newsletter Retention"}`)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/projects/script-id-123/content":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read update body: %v", err)
			}
			stored = body
			_, _ = w.Write(body)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/script-id-123/content":
			if stored == nil {
				t.Error("content read before upload")
			}
			_, _ = w.Write(stored)
		case r.URL.Path == "/v1/processes:listScriptProcesses":
			listQuery = r.URL.Query()
			_, _ = io.WriteString(w, `{"processes":[{"functionName":"runNewsletterRetention","processType":"TIME_DRIVEN","processStatus":"COMPLETED","startTime":"2026-01-02T03:00:00Z","duration":"1s"}],"nextPageToken":"page-2"}`)
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.RequestURI(), http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := srv.Client()
	dest, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	client.Transport = rewriteUserinfo{base: client.Transport, dest: dest}
	api, err := scriptapi.NewService(t.Context(), option.WithHTTPClient(client), option.WithEndpoint(srv.URL+"/"))
	if err != nil {
		t.Fatalf("script service: %v", err)
	}
	svc := NewRealAppsScriptService(api, client)
	fixtures := common.NewTestFixtures[AppsScriptService](svc)
	result, err := TestableAppsScriptProvisionRecipe(t.Context(), common.CreateMCPRequest(map[string]any{
		"account": common.TestEmail,
		"recipe":  recipeGmailNewsletterRetention,
	}), fixtures.Deps)
	if err != nil {
		t.Fatal(err)
	}
	got := mustProvision(t, result)
	if got.Action != "created" || !got.VerifiedReadback || got.ScriptID != "script-id-123" || got.Account != common.TestEmail {
		t.Fatalf("response = %+v", got)
	}
	if strings.Contains(createBody, "parentId") || !strings.Contains(createBody, `"title":"Gmail Newsletter Retention"`) {
		t.Fatalf("create body = %s", createBody)
	}
	if posts != 1 {
		t.Fatalf("create posts = %d", posts)
	}

	mismatch, err := TestableAppsScriptProvisionRecipe(t.Context(), common.CreateMCPRequest(map[string]any{
		"account": "other@example.com",
		"recipe":  recipeGmailNewsletterRetention,
	}), fixtures.Deps)
	if err != nil {
		t.Fatal(err)
	}
	msg := requireError(t, mismatch)
	if !strings.Contains(msg, "other@example.com") || posts != 1 {
		t.Fatalf("mismatch %q posts %d", msg, posts)
	}

	listed, err := svc.ListScriptProcesses(t.Context(), "script-id-123", ProcessListOptions{PageSize: 20, ProcessTypes: []string{"TIME_DRIVEN"}})
	if err != nil {
		t.Fatal(err)
	}
	if listQuery.Get("scriptId") != "script-id-123" || listQuery.Get("pageSize") != "20" || listQuery.Get("scriptProcessFilter.types") != "TIME_DRIVEN" {
		t.Fatalf("query = %s", listQuery.Encode())
	}
	if len(listed.Processes) != 1 || listed.Processes[0].FunctionName != "runNewsletterRetention" || listed.NextPageToken != "page-2" {
		t.Fatalf("processes = %+v token %s", listed.Processes, listed.NextPageToken)
	}
}

type rewriteUserinfo struct {
	base http.RoundTripper
	dest *url.URL
}

func (t rewriteUserinfo) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "www.googleapis.com" && req.URL.Path == "/oauth2/v2/userinfo" {
		clone := req.Clone(req.Context())
		clone.URL.Scheme = t.dest.Scheme
		clone.URL.Host = t.dest.Host
		clone.Host = t.dest.Host
		return t.base.RoundTrip(clone)
	}
	return t.base.RoundTrip(req)
}
