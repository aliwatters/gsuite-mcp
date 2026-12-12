package gmail

import (
	"bytes"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/gmail/v1"
)

func seedFilterLabels(m *MockGmailService) {
	m.Labels["Label_42"] = &gmail.Label{Id: "Label_42", Name: "Sales Pitch", Type: "user"}
	m.Labels["Label_9"] = &gmail.Label{Id: "Label_9", Name: "Receipts", Type: "user"}
	m.Labels["Label_2"] = &gmail.Label{Id: "Label_2", Name: "Dup", Type: "user"}
	m.Labels["Label_3"] = &gmail.Label{Id: "Label_3", Name: "Dup", Type: "user"}
	m.Labels["INBOX"] = &gmail.Label{Id: "INBOX", Name: "INBOX", Type: "system"}
}

func TestGmailCreateFilter_ResolvesLabelNamesAndPassesIDs(t *testing.T) {
	fx := NewGmailTestFixtures()
	seedFilterLabels(fx.MockService)

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	res, err := TestableGmailCreateFilter(context.Background(), makeRequest(map[string]any{
		"from":             "newsletter@example.org",
		"add_label_ids":    []any{"Sales Pitch", "Label_42", "STARRED"},
		"remove_label_ids": []any{"Receipts", "INBOX"},
	}), fx.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected success, got: %s", toolResultText(res))
	}

	if gotCalls := countMethodCalls(fx.MockService, "ListLabels"); gotCalls != 1 {
		t.Errorf("ListLabels calls = %d, want 1", gotCalls)
	}
	if !fx.MockService.WasMethodCalled("CreateFilter") {
		t.Fatal("expected CreateFilter to be called")
	}

	resp := extractResponse(t, res)
	createdID, _ := resp["id"].(string)
	created := fx.MockService.Filters[createdID]
	if created == nil || created.Action == nil {
		t.Fatalf("expected created filter %q in mock store", createdID)
	}
	if !slices.Equal(created.Action.AddLabelIds, []string{"Label_42", "STARRED"}) {
		t.Errorf("AddLabelIds = %v, want [Label_42 STARRED]", created.Action.AddLabelIds)
	}
	if !slices.Equal(created.Action.RemoveLabelIds, []string{"Label_9", "INBOX"}) {
		t.Errorf("RemoveLabelIds = %v, want [Label_9 INBOX]", created.Action.RemoveLabelIds)
	}

	logged := logBuf.String()
	if !strings.Contains(logged, `"Sales Pitch"`) || !strings.Contains(logged, `"Label_42"`) {
		t.Errorf("expected resolution log for Sales Pitch -> Label_42, got: %s", logged)
	}
	if !strings.Contains(logged, `"Receipts"`) || !strings.Contains(logged, `"Label_9"`) {
		t.Errorf("expected resolution log for Receipts -> Label_9, got: %s", logged)
	}
}

func TestGmailCreateFilter_RefusesUnknownAndAmbiguousBeforeCreate(t *testing.T) {
	cases := []struct {
		name    string
		seed    bool
		args    map[string]any
		listErr error
		wantErr string
	}{
		{
			name: "unknown add_label_ids name",
			seed: true,
			args: map[string]any{
				"from":          "newsletter@example.org",
				"add_label_ids": []any{"NonExistentLabel"},
			},
			wantErr: `unknown label "NonExistentLabel"`,
		},
		{
			name: "unknown remove_label_ids name after valid add_label_ids",
			seed: true,
			args: map[string]any{
				"from":             "newsletter@example.org",
				"add_label_ids":    []any{"Sales Pitch"},
				"remove_label_ids": []any{"MissingRemoveLabel"},
			},
			wantErr: `unknown label "MissingRemoveLabel"`,
		},
		{
			name: "unknown label name with empty labels store",
			seed: false,
			args: map[string]any{
				"from":          "newsletter@example.org",
				"add_label_ids": []any{"NonExistentLabel"},
			},
			wantErr: `unknown label "NonExistentLabel"`,
		},
		{
			name: "ambiguous label name",
			seed: true,
			args: map[string]any{
				"from":          "newsletter@example.org",
				"add_label_ids": []any{"Dup"},
			},
			wantErr: `"Dup" is ambiguous`,
		},
		{
			name: "list labels failure",
			seed: true,
			args: map[string]any{
				"from":          "newsletter@example.org",
				"add_label_ids": []any{"Sales Pitch"},
			},
			listErr: errors.New("labels unavailable"),
			wantErr: "labels unavailable",
		},
		{
			name: "non-array add_label_ids",
			seed: true,
			args: map[string]any{
				"from":          "newsletter@example.org",
				"add_label_ids": "Sales Pitch",
			},
			wantErr: "add_label_ids must be an array",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := NewGmailTestFixtures()
			if tc.seed {
				seedFilterLabels(fx.MockService)
			}
			fx.MockService.ListLabelsError = tc.listErr

			var logBuf bytes.Buffer
			origOut := log.Writer()
			log.SetOutput(&logBuf)
			t.Cleanup(func() { log.SetOutput(origOut) })

			res, err := TestableGmailCreateFilter(context.Background(), makeRequest(tc.args), fx.Deps)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !res.IsError {
				t.Fatalf("expected error result, got success: %s", toolResultText(res))
			}
			if !strings.Contains(toolResultText(res), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", toolResultText(res), tc.wantErr)
			}
			if fx.MockService.WasMethodCalled("CreateFilter") {
				t.Error("CreateFilter must not be called when label validation/resolution fails")
			}
			if len(fx.MockService.Filters) != 0 {
				t.Errorf("expected 0 created filters, got %d", len(fx.MockService.Filters))
			}
			if logBuf.Len() == 0 {
				t.Errorf("expected rejection to be logged")
			}
		})
	}
}

func TestGmailCreateFilter_ForwardOnlySkipsListLabels(t *testing.T) {
	fx := NewGmailTestFixtures()
	res, err := TestableGmailCreateFilter(context.Background(), makeRequest(map[string]any{
		"from":    "alice@example.com",
		"forward": "bob@example.com",
	}), fx.Deps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected success, got: %s", toolResultText(res))
	}
	if fx.MockService.WasMethodCalled("ListLabels") {
		t.Error("ListLabels should not be called when no labels are requested")
	}
	if !fx.MockService.WasMethodCalled("CreateFilter") {
		t.Error("expected CreateFilter to be called")
	}
}
