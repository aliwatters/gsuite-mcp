package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"mime"
	"net/mail"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// MethodCall is an alias to common.MethodCall for backward compatibility in tests.
type MethodCall = common.MethodCall

// MockGmailService is a mock implementation of GmailService for testing.
type MockGmailService struct {
	// Data stores
	Messages  map[string]*gmail.Message
	Threads   map[string]*gmail.Thread
	Labels    map[string]*gmail.Label
	Drafts    map[string]*gmail.Draft
	Filters   map[string]*gmail.Filter
	Profile   *gmail.Profile
	Vacation  *gmail.VacationSettings
	SendAs    map[string]*gmail.SendAs
	Delegates map[string]*gmail.Delegate

	// AttachmentBodies overrides GetAttachment per attachment id. Keys need not
	// correspond to any part in Messages.
	AttachmentBodies map[string]*gmail.MessagePartBody

	// Error to return (if set, operations return this error)
	Error error

	// ListSendAsError fails only ListSendAs. Other methods keep using Error.
	ListSendAsError error

	// ListLabelsError fails only ListLabels. Other methods keep using Error.
	ListLabelsError error

	// ModifyMessageError fails only ModifyMessage. Other methods keep using Error.
	ModifyMessageError error

	// GetMessageErrors fails GetMessage for specific message IDs.
	GetMessageErrors map[string]error

	// BeforeGetThread, when set, runs at the start of GetThread after the
	// call is recorded. Tests use it to observe in-flight concurrency. It may
	// run on several goroutines at once.
	BeforeGetThread func(threadID string)

	// GetDraftErrors fails GetDraft for specific draft IDs.
	GetDraftErrors map[string]error

	// StoredFromOverride replaces the From header stored on sent messages and
	// created drafts. Empty leaves the header parsed from the raw message, or
	// the profile address when the raw message omits From.
	StoredFromOverride string

	// MethodCalls records all method invocations for verification
	MethodCalls []MethodCall

	// callsMu guards MethodCalls so handlers that call read-only methods
	// concurrently (gmail_export) stay race-free.
	callsMu sync.Mutex

	// Counters for generating IDs
	nextMessageID int
	nextDraftID   int
	nextFilterID  int
	nextLabelID   int
}

// NewMockGmailService creates a new MockGmailService with initialized maps.
func NewMockGmailService() *MockGmailService {
	return &MockGmailService{
		Messages:  make(map[string]*gmail.Message),
		Threads:   make(map[string]*gmail.Thread),
		Labels:    make(map[string]*gmail.Label),
		Drafts:    make(map[string]*gmail.Draft),
		Filters:   make(map[string]*gmail.Filter),
		SendAs:    make(map[string]*gmail.SendAs),
		Delegates: make(map[string]*gmail.Delegate),
		Profile: &gmail.Profile{
			EmailAddress:  common.TestEmail,
			MessagesTotal: 100,
			ThreadsTotal:  50,
			HistoryId:     12345,
		},
		Vacation: &gmail.VacationSettings{
			EnableAutoReply: false,
		},
	}
}

func (m *MockGmailService) recordCall(method string, args ...any) {
	m.callsMu.Lock()
	defer m.callsMu.Unlock()
	m.MethodCalls = append(m.MethodCalls, MethodCall{Method: method, Args: args})
}

// Reset clears all data and method calls for a fresh test.
func (m *MockGmailService) Reset() {
	m.Messages = make(map[string]*gmail.Message)
	m.Threads = make(map[string]*gmail.Thread)
	m.Labels = make(map[string]*gmail.Label)
	m.Drafts = make(map[string]*gmail.Draft)
	m.Filters = make(map[string]*gmail.Filter)
	m.SendAs = make(map[string]*gmail.SendAs)
	m.Delegates = make(map[string]*gmail.Delegate)
	m.MethodCalls = nil
	m.Error = nil
	m.ListSendAsError = nil
	m.ListLabelsError = nil
	m.ModifyMessageError = nil
	m.GetMessageErrors = nil
	m.GetDraftErrors = nil
	m.BeforeGetThread = nil
	m.StoredFromOverride = ""
}

// modifyLabels applies add/remove label operations to a label set.
// It first removes any labels in the remove list, then adds any in the add list
// (deduplicating against existing labels).
func modifyLabels(current, add, remove []string) []string {
	result := make([]string, 0, len(current))
	for _, label := range current {
		keep := true
		for _, r := range remove {
			if label == r {
				keep = false
				break
			}
		}
		if keep {
			result = append(result, label)
		}
	}
	for _, a := range add {
		found := false
		for _, label := range result {
			if label == a {
				found = true
				break
			}
		}
		if !found {
			result = append(result, a)
		}
	}
	return result
}

// === Messages ===

func (m *MockGmailService) ListMessages(ctx context.Context, query string, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error) {
	m.recordCall("ListMessages", query, maxResults, pageToken)
	if m.Error != nil {
		return nil, m.Error
	}
	// gmail_list_sent_audit queries in:sent. Interpret that operator, from:,
	// after:, and before: so tests can observe filtering and pagination.
	// Other queries keep the historical unfiltered slice so gmail_search tests
	// stay stable.
	if queryHasTerm(query, "in:sent") {
		return m.listSentMessages(query, maxResults, pageToken)
	}

	// Return all messages (simplified - doesn't filter by query)
	var messages []*gmail.Message
	for _, msg := range m.Messages {
		messages = append(messages, &gmail.Message{
			Id:       msg.Id,
			ThreadId: msg.ThreadId,
		})
		if int64(len(messages)) >= maxResults {
			break
		}
	}

	return &gmail.ListMessagesResponse{
		Messages:           messages,
		ResultSizeEstimate: int64(len(m.Messages)),
	}, nil
}

// listSentMessages is the test double for an in:sent search. It keeps messages
// labelled SENT, applies from/after/before with the same UTC day bounds as a
// gmail_list_sent_audit message_id lookup, sorts by id, and pages with a numeric token.
func (m *MockGmailService) listSentMessages(query string, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error) {
	from, after, before := parseMockSentQuery(query)
	ids := make([]string, 0, len(m.Messages))
	for id, msg := range m.Messages {
		if msg == nil || !isVisibleSentMessage(msg.LabelIds) {
			continue
		}
		ok, err := sentAuditMessageMatches(msg, from, after, before)
		if err != nil || !ok {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)

	start := 0
	if pageToken != "" {
		n, err := strconv.Atoi(pageToken)
		if err != nil || n < 0 || n > len(ids) {
			return nil, fmt.Errorf("invalid page token: %q", pageToken)
		}
		start = n
	}
	if maxResults <= 0 {
		maxResults = int64(len(ids) - start)
	}
	end := min(start+int(maxResults), len(ids))

	resp := &gmail.ListMessagesResponse{ResultSizeEstimate: int64(len(ids))}
	for _, id := range ids[start:end] {
		msg := m.Messages[id]
		threadID := ""
		if msg != nil {
			threadID = msg.ThreadId
		}
		resp.Messages = append(resp.Messages, &gmail.Message{Id: id, ThreadId: threadID})
	}
	if end < len(ids) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return resp, nil
}

func queryHasTerm(query, term string) bool {
	for field := range strings.FieldsSeq(query) {
		if strings.EqualFold(field, term) {
			return true
		}
	}
	return false
}

func parseMockSentQuery(query string) (from string, after, before time.Time) {
	for term := range strings.FieldsSeq(query) {
		switch {
		case strings.HasPrefix(term, "from:"):
			from = strings.Trim(strings.TrimPrefix(term, "from:"), `"`)
		case strings.HasPrefix(term, "after:"):
			if parsed, err := time.ParseInLocation("2006/01/02", strings.TrimPrefix(term, "after:"), time.UTC); err == nil {
				after = parsed
			}
		case strings.HasPrefix(term, "before:"):
			if parsed, err := time.ParseInLocation("2006/01/02", strings.TrimPrefix(term, "before:"), time.UTC); err == nil {
				before = parsed
			}
		}
	}
	return from, after, before
}

// ListMessagesForExport returns stored messages sorted by ID, paginated by a
// numeric offset token. Messages labelled SPAM or TRASH are omitted unless
// includeSpamTrash is set. The query is not interpreted.
func (m *MockGmailService) ListMessagesForExport(ctx context.Context, query string, includeSpamTrash bool, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error) {
	m.recordCall("ListMessagesForExport", query, includeSpamTrash, maxResults, pageToken)
	if m.Error != nil {
		return nil, m.Error
	}

	ids := make([]string, 0, len(m.Messages))
	for id, msg := range m.Messages {
		if !includeSpamTrash && (labelListHas(msg.LabelIds, "SPAM") || labelListHas(msg.LabelIds, "TRASH")) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)

	start := 0
	if pageToken != "" {
		n, err := strconv.Atoi(pageToken)
		if err != nil || n < 0 || n > len(ids) {
			return nil, fmt.Errorf("invalid page token: %q", pageToken)
		}
		start = n
	}
	if maxResults <= 0 {
		maxResults = int64(len(ids))
	}
	end := min(start+int(maxResults), len(ids))

	resp := &gmail.ListMessagesResponse{ResultSizeEstimate: int64(len(ids))}
	for _, id := range ids[start:end] {
		resp.Messages = append(resp.Messages, &gmail.Message{Id: id, ThreadId: m.Messages[id].ThreadId})
	}
	if end < len(ids) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return resp, nil
}

func (m *MockGmailService) GetMessage(ctx context.Context, messageID, format string) (*gmail.Message, error) {
	m.recordCall("GetMessage", messageID, format)
	if err := m.GetMessageErrors[messageID]; err != nil {
		return nil, err
	}
	if m.Error != nil {
		return nil, m.Error
	}

	msg, ok := m.Messages[messageID]
	if !ok {
		return nil, fmt.Errorf("message not found: %s", messageID)
	}
	return msg, nil
}

func (m *MockGmailService) SendMessage(ctx context.Context, message *gmail.Message) (*gmail.Message, error) {
	m.recordCall("SendMessage", message)
	if m.Error != nil {
		return nil, m.Error
	}

	m.nextMessageID++
	message.Id = fmt.Sprintf("msg-%d", m.nextMessageID)
	if message.ThreadId == "" {
		message.ThreadId = fmt.Sprintf("thread-%d", m.nextMessageID)
	}
	message.LabelIds = []string{"SENT"}
	if message.InternalDate == 0 {
		message.InternalDate = time.Now().UnixMilli()
	}
	m.recordOutboundMetadata(message)
	m.Messages[message.Id] = message
	return message, nil
}

func (m *MockGmailService) ModifyMessage(ctx context.Context, messageID string, req *gmail.ModifyMessageRequest) (*gmail.Message, error) {
	m.recordCall("ModifyMessage", messageID, req)
	if m.ModifyMessageError != nil {
		return nil, m.ModifyMessageError
	}
	if m.Error != nil {
		return nil, m.Error
	}

	msg, ok := m.Messages[messageID]
	if !ok {
		return nil, fmt.Errorf("message not found: %s", messageID)
	}

	msg.LabelIds = modifyLabels(msg.LabelIds, req.AddLabelIds, req.RemoveLabelIds)
	return msg, nil
}

func (m *MockGmailService) TrashMessage(ctx context.Context, messageID string) (*gmail.Message, error) {
	m.recordCall("TrashMessage", messageID)
	if m.Error != nil {
		return nil, m.Error
	}

	msg, ok := m.Messages[messageID]
	if !ok {
		return nil, fmt.Errorf("message not found: %s", messageID)
	}

	// Add TRASH label, remove INBOX
	msg.LabelIds = append(msg.LabelIds, "TRASH")
	newLabels := []string{}
	for _, l := range msg.LabelIds {
		if l != "INBOX" {
			newLabels = append(newLabels, l)
		}
	}
	msg.LabelIds = newLabels
	return msg, nil
}

func (m *MockGmailService) UntrashMessage(ctx context.Context, messageID string) (*gmail.Message, error) {
	m.recordCall("UntrashMessage", messageID)
	if m.Error != nil {
		return nil, m.Error
	}

	msg, ok := m.Messages[messageID]
	if !ok {
		return nil, fmt.Errorf("message not found: %s", messageID)
	}

	// Remove TRASH label and add INBOX back
	newLabels := []string{}
	hasInbox := false
	for _, l := range msg.LabelIds {
		if l != "TRASH" {
			newLabels = append(newLabels, l)
			if l == "INBOX" {
				hasInbox = true
			}
		}
	}
	if !hasInbox {
		newLabels = append(newLabels, "INBOX")
	}
	msg.LabelIds = newLabels
	return msg, nil
}

func (m *MockGmailService) BatchModifyMessages(ctx context.Context, req *gmail.BatchModifyMessagesRequest) error {
	m.recordCall("BatchModifyMessages", req)
	if m.Error != nil {
		return m.Error
	}

	for _, id := range req.Ids {
		if msg, ok := m.Messages[id]; ok {
			msg.LabelIds = modifyLabels(msg.LabelIds, req.AddLabelIds, req.RemoveLabelIds)
		}
	}
	return nil
}

// === Threads ===

func (m *MockGmailService) GetThread(ctx context.Context, threadID, format string) (*gmail.Thread, error) {
	m.recordCall("GetThread", threadID, format)
	if m.BeforeGetThread != nil {
		m.BeforeGetThread(threadID)
	}
	if m.Error != nil {
		return nil, m.Error
	}

	thread, ok := m.Threads[threadID]
	if !ok {
		return nil, fmt.Errorf("thread not found: %s", threadID)
	}
	return thread, nil
}

func (m *MockGmailService) ModifyThread(ctx context.Context, threadID string, req *gmail.ModifyThreadRequest) (*gmail.Thread, error) {
	m.recordCall("ModifyThread", threadID, req)
	if m.Error != nil {
		return nil, m.Error
	}

	thread, ok := m.Threads[threadID]
	if !ok {
		return nil, fmt.Errorf("thread not found: %s", threadID)
	}

	for _, msg := range thread.Messages {
		msg.LabelIds = modifyLabels(msg.LabelIds, req.AddLabelIds, req.RemoveLabelIds)
	}

	return thread, nil
}

func (m *MockGmailService) TrashThread(ctx context.Context, threadID string) (*gmail.Thread, error) {
	m.recordCall("TrashThread", threadID)
	if m.Error != nil {
		return nil, m.Error
	}

	thread, ok := m.Threads[threadID]
	if !ok {
		return nil, fmt.Errorf("thread not found: %s", threadID)
	}

	for _, msg := range thread.Messages {
		msg.LabelIds = append(msg.LabelIds, "TRASH")
	}
	return thread, nil
}

func (m *MockGmailService) UntrashThread(ctx context.Context, threadID string) (*gmail.Thread, error) {
	m.recordCall("UntrashThread", threadID)
	if m.Error != nil {
		return nil, m.Error
	}

	thread, ok := m.Threads[threadID]
	if !ok {
		return nil, fmt.Errorf("thread not found: %s", threadID)
	}

	for _, msg := range thread.Messages {
		newLabels := []string{}
		for _, l := range msg.LabelIds {
			if l != "TRASH" {
				newLabels = append(newLabels, l)
			}
		}
		msg.LabelIds = newLabels
	}
	return thread, nil
}

// === Labels ===

func (m *MockGmailService) ListLabels(ctx context.Context) (*gmail.ListLabelsResponse, error) {
	m.recordCall("ListLabels")
	if m.ListLabelsError != nil {
		return nil, m.ListLabelsError
	}
	if m.Error != nil {
		return nil, m.Error
	}

	var labels []*gmail.Label
	for _, label := range m.Labels {
		labels = append(labels, label)
	}
	return &gmail.ListLabelsResponse{Labels: labels}, nil
}

func (m *MockGmailService) GetLabel(ctx context.Context, labelID string) (*gmail.Label, error) {
	m.recordCall("GetLabel", labelID)
	if m.Error != nil {
		return nil, m.Error
	}

	label, ok := m.Labels[labelID]
	if !ok {
		return nil, fmt.Errorf("label not found: %s", labelID)
	}
	return label, nil
}

func (m *MockGmailService) CreateLabel(ctx context.Context, label *gmail.Label) (*gmail.Label, error) {
	m.recordCall("CreateLabel", label)
	if m.Error != nil {
		return nil, m.Error
	}

	m.nextLabelID++
	label.Id = fmt.Sprintf("Label_%d", m.nextLabelID)
	label.Type = "user"
	m.Labels[label.Id] = label
	return label, nil
}

func (m *MockGmailService) UpdateLabel(ctx context.Context, labelID string, label *gmail.Label) (*gmail.Label, error) {
	m.recordCall("UpdateLabel", labelID, label)
	if m.Error != nil {
		return nil, m.Error
	}

	if _, ok := m.Labels[labelID]; !ok {
		return nil, fmt.Errorf("label not found: %s", labelID)
	}

	label.Id = labelID
	m.Labels[labelID] = label
	return label, nil
}

func (m *MockGmailService) DeleteLabel(ctx context.Context, labelID string) error {
	m.recordCall("DeleteLabel", labelID)
	if m.Error != nil {
		return m.Error
	}

	if _, ok := m.Labels[labelID]; !ok {
		return fmt.Errorf("label not found: %s", labelID)
	}

	delete(m.Labels, labelID)
	return nil
}

// === Drafts ===

func (m *MockGmailService) ListDrafts(ctx context.Context, maxResults int64, pageToken string) (*gmail.ListDraftsResponse, error) {
	m.recordCall("ListDrafts", maxResults, pageToken)
	if m.Error != nil {
		return nil, m.Error
	}

	var drafts []*gmail.Draft
	for _, draft := range m.Drafts {
		drafts = append(drafts, draft)
		if int64(len(drafts)) >= maxResults {
			break
		}
	}
	return &gmail.ListDraftsResponse{Drafts: drafts}, nil
}

func (m *MockGmailService) GetDraft(ctx context.Context, draftID, format string) (*gmail.Draft, error) {
	m.recordCall("GetDraft", draftID, format)
	if err := m.GetDraftErrors[draftID]; err != nil {
		return nil, err
	}
	if m.Error != nil {
		return nil, m.Error
	}

	draft, ok := m.Drafts[draftID]
	if !ok {
		return nil, fmt.Errorf("draft not found: %s", draftID)
	}
	return draft, nil
}

func (m *MockGmailService) CreateDraft(ctx context.Context, draft *gmail.Draft) (*gmail.Draft, error) {
	m.recordCall("CreateDraft", draft)
	if m.Error != nil {
		return nil, m.Error
	}

	m.nextDraftID++
	draft.Id = fmt.Sprintf("draft-%d", m.nextDraftID)
	if draft.Message != nil {
		m.nextMessageID++
		draft.Message.Id = fmt.Sprintf("msg-%d", m.nextMessageID)
		if draft.Message.ThreadId == "" {
			draft.Message.ThreadId = fmt.Sprintf("thread-%d", m.nextMessageID)
		}
		m.recordOutboundMetadata(draft.Message)
	}
	m.Drafts[draft.Id] = draft
	return draft, nil
}

func (m *MockGmailService) UpdateDraft(ctx context.Context, draftID string, draft *gmail.Draft) (*gmail.Draft, error) {
	m.recordCall("UpdateDraft", draftID, draft)
	if m.Error != nil {
		return nil, m.Error
	}

	if _, ok := m.Drafts[draftID]; !ok {
		return nil, fmt.Errorf("draft not found: %s", draftID)
	}

	draft.Id = draftID
	if draft.Message != nil {
		if draft.Message.Id == "" {
			m.nextMessageID++
			draft.Message.Id = fmt.Sprintf("msg-%d", m.nextMessageID)
		}
		m.recordOutboundMetadata(draft.Message)
	}
	m.Drafts[draftID] = draft
	return draft, nil
}

func (m *MockGmailService) DeleteDraft(ctx context.Context, draftID string) error {
	m.recordCall("DeleteDraft", draftID)
	if m.Error != nil {
		return m.Error
	}

	if _, ok := m.Drafts[draftID]; !ok {
		return fmt.Errorf("draft not found: %s", draftID)
	}

	delete(m.Drafts, draftID)
	return nil
}

func (m *MockGmailService) SendDraft(ctx context.Context, draft *gmail.Draft) (*gmail.Message, error) {
	m.recordCall("SendDraft", draft)
	if m.Error != nil {
		return nil, m.Error
	}

	existing, ok := m.Drafts[draft.Id]
	if !ok {
		return nil, fmt.Errorf("draft not found: %s", draft.Id)
	}

	// Convert draft to sent message
	msg := existing.Message
	if msg == nil {
		msg = &gmail.Message{}
	}
	m.nextMessageID++
	msg.Id = fmt.Sprintf("msg-%d", m.nextMessageID)
	msg.LabelIds = []string{"SENT"}
	if msg.InternalDate == 0 {
		msg.InternalDate = time.Now().UnixMilli()
	}
	m.recordOutboundMetadata(msg)

	delete(m.Drafts, draft.Id)
	m.Messages[msg.Id] = msg

	return msg, nil
}

// === Attachments ===

func (m *MockGmailService) GetAttachment(ctx context.Context, messageID, attachmentID string) (*gmail.MessagePartBody, error) {
	m.recordCall("GetAttachment", messageID, attachmentID)
	if m.Error != nil {
		return nil, m.Error
	}

	// Gmail serves a token minted by any earlier messages.get, including one the
	// message's current listing no longer advertises. AttachmentBodies lets a
	// test model that: register a body under an id that appears nowhere in the
	// payload and it is still served.
	if body, ok := m.AttachmentBodies[attachmentID]; ok {
		served := *body
		served.AttachmentId = attachmentID
		return &served, nil
	}

	// Return mock attachment data
	return &gmail.MessagePartBody{
		AttachmentId: attachmentID,
		Size:         1024,
		Data:         "SGVsbG8gV29ybGQh", // base64 encoded "Hello World!"
	}, nil
}

// AddAttachmentBody registers a body served for an exact attachment id,
// regardless of whether any message part advertises that id.
func (m *MockGmailService) AddAttachmentBody(attachmentID string, body *gmail.MessagePartBody) {
	if m.AttachmentBodies == nil {
		m.AttachmentBodies = make(map[string]*gmail.MessagePartBody)
	}
	m.AttachmentBodies[attachmentID] = body
}

// === Filters ===

func (m *MockGmailService) ListFilters(ctx context.Context) (*gmail.ListFiltersResponse, error) {
	m.recordCall("ListFilters")
	if m.Error != nil {
		return nil, m.Error
	}

	var filters []*gmail.Filter
	for _, filter := range m.Filters {
		filters = append(filters, filter)
	}
	return &gmail.ListFiltersResponse{Filter: filters}, nil
}

func (m *MockGmailService) CreateFilter(ctx context.Context, filter *gmail.Filter) (*gmail.Filter, error) {
	m.recordCall("CreateFilter", filter)
	if m.Error != nil {
		return nil, m.Error
	}

	m.nextFilterID++
	filter.Id = fmt.Sprintf("filter-%d", m.nextFilterID)
	m.Filters[filter.Id] = filter
	return filter, nil
}

func (m *MockGmailService) DeleteFilter(ctx context.Context, filterID string) error {
	m.recordCall("DeleteFilter", filterID)
	if m.Error != nil {
		return m.Error
	}

	if _, ok := m.Filters[filterID]; !ok {
		return fmt.Errorf("filter not found: %s", filterID)
	}

	delete(m.Filters, filterID)
	return nil
}

// === Profile & Settings ===

func (m *MockGmailService) GetProfile(ctx context.Context) (*gmail.Profile, error) {
	m.recordCall("GetProfile")
	if m.Error != nil {
		return nil, m.Error
	}
	return m.Profile, nil
}

func (m *MockGmailService) GetVacationSettings(ctx context.Context) (*gmail.VacationSettings, error) {
	m.recordCall("GetVacationSettings")
	if m.Error != nil {
		return nil, m.Error
	}
	return m.Vacation, nil
}

func (m *MockGmailService) UpdateVacationSettings(ctx context.Context, settings *gmail.VacationSettings) (*gmail.VacationSettings, error) {
	m.recordCall("UpdateVacationSettings", settings)
	if m.Error != nil {
		return nil, m.Error
	}
	m.Vacation = settings
	return settings, nil
}

// === Test Helpers ===

// AddMessage adds a message to the mock store.
func (m *MockGmailService) AddMessage(msg *gmail.Message) {
	m.Messages[msg.Id] = msg
}

// AddThread adds a thread to the mock store.
func (m *MockGmailService) AddThread(thread *gmail.Thread) {
	m.Threads[thread.Id] = thread
}

// AddLabel adds a label to the mock store.
func (m *MockGmailService) AddLabel(label *gmail.Label) {
	m.Labels[label.Id] = label
}

// AddDraft adds a draft to the mock store.
func (m *MockGmailService) AddDraft(draft *gmail.Draft) {
	m.Drafts[draft.Id] = draft
}

// AddFilter adds a filter to the mock store.
func (m *MockGmailService) AddFilter(filter *gmail.Filter) {
	m.Filters[filter.Id] = filter
}

// GetLastCall returns the last method call recorded.
func (m *MockGmailService) GetLastCall() *MethodCall {
	if len(m.MethodCalls) == 0 {
		return nil
	}
	return &m.MethodCalls[len(m.MethodCalls)-1]
}

// WasMethodCalled checks if a method was called.
func (m *MockGmailService) WasMethodCalled(method string) bool {
	for _, call := range m.MethodCalls {
		if call.Method == method {
			return true
		}
	}
	return false
}

// SetError sets the error that will be returned by all subsequent operations.
func (m *MockGmailService) SetError(errMsg string) {
	m.Error = fmt.Errorf("%s", errMsg)
}

// VacationSettings is an alias for Vacation field for convenience in tests.
func (m *MockGmailService) SetVacationSettings(settings *gmail.VacationSettings) {
	m.Vacation = settings
}

// === Send-As ===

func (m *MockGmailService) ListSendAs(ctx context.Context) ([]*gmail.SendAs, error) {
	m.recordCall("ListSendAs")
	if m.ListSendAsError != nil {
		return nil, m.ListSendAsError
	}
	if m.Error != nil {
		return nil, m.Error
	}

	var sendAs []*gmail.SendAs
	for _, sa := range m.SendAs {
		sendAs = append(sendAs, sa)
	}
	return sendAs, nil
}

func (m *MockGmailService) GetSendAs(ctx context.Context, sendAsEmail string) (*gmail.SendAs, error) {
	m.recordCall("GetSendAs", sendAsEmail)
	if m.Error != nil {
		return nil, m.Error
	}

	sa, ok := m.SendAs[sendAsEmail]
	if !ok {
		return nil, fmt.Errorf("send-as not found: %s", sendAsEmail)
	}
	return sa, nil
}

func (m *MockGmailService) CreateSendAs(ctx context.Context, sendAs *gmail.SendAs) (*gmail.SendAs, error) {
	m.recordCall("CreateSendAs", sendAs)
	if m.Error != nil {
		return nil, m.Error
	}

	m.SendAs[sendAs.SendAsEmail] = sendAs
	return sendAs, nil
}

func (m *MockGmailService) UpdateSendAs(ctx context.Context, sendAsEmail string, sendAs *gmail.SendAs) (*gmail.SendAs, error) {
	m.recordCall("UpdateSendAs", sendAsEmail, sendAs)
	if m.Error != nil {
		return nil, m.Error
	}

	if _, ok := m.SendAs[sendAsEmail]; !ok {
		return nil, fmt.Errorf("send-as not found: %s", sendAsEmail)
	}

	sendAs.SendAsEmail = sendAsEmail
	m.SendAs[sendAsEmail] = sendAs
	return sendAs, nil
}

func (m *MockGmailService) DeleteSendAs(ctx context.Context, sendAsEmail string) error {
	m.recordCall("DeleteSendAs", sendAsEmail)
	if m.Error != nil {
		return m.Error
	}

	if _, ok := m.SendAs[sendAsEmail]; !ok {
		return fmt.Errorf("send-as not found: %s", sendAsEmail)
	}

	delete(m.SendAs, sendAsEmail)
	return nil
}

func (m *MockGmailService) VerifySendAs(ctx context.Context, sendAsEmail string) error {
	m.recordCall("VerifySendAs", sendAsEmail)
	if m.Error != nil {
		return m.Error
	}

	if _, ok := m.SendAs[sendAsEmail]; !ok {
		return fmt.Errorf("send-as not found: %s", sendAsEmail)
	}

	return nil
}

// === Delegates ===

func (m *MockGmailService) ListDelegates(ctx context.Context) ([]*gmail.Delegate, error) {
	m.recordCall("ListDelegates")
	if m.Error != nil {
		return nil, m.Error
	}

	var delegates []*gmail.Delegate
	for _, d := range m.Delegates {
		delegates = append(delegates, d)
	}
	return delegates, nil
}

func (m *MockGmailService) CreateDelegate(ctx context.Context, delegate *gmail.Delegate) (*gmail.Delegate, error) {
	m.recordCall("CreateDelegate", delegate)
	if m.Error != nil {
		return nil, m.Error
	}

	delegate.VerificationStatus = "accepted"
	m.Delegates[delegate.DelegateEmail] = delegate
	return delegate, nil
}

func (m *MockGmailService) DeleteDelegate(ctx context.Context, delegateEmail string) error {
	m.recordCall("DeleteDelegate", delegateEmail)
	if m.Error != nil {
		return m.Error
	}

	if _, ok := m.Delegates[delegateEmail]; !ok {
		return fmt.Errorf("delegate not found: %s", delegateEmail)
	}

	delete(m.Delegates, delegateEmail)
	return nil
}

// AddSendAs adds a send-as alias to the mock store.
func (m *MockGmailService) AddSendAs(sendAs *gmail.SendAs) {
	m.SendAs[sendAs.SendAsEmail] = sendAs
}

// AddDelegate adds a delegate to the mock store.
func (m *MockGmailService) AddDelegate(delegate *gmail.Delegate) {
	m.Delegates[delegate.DelegateEmail] = delegate
}

// recordOutboundMetadata copies RFC822 headers onto the stored message so a
// later metadata read can return From. When the raw message omits From, the
// profile address stands in for the sender Gmail would assign.
func (m *MockGmailService) recordOutboundMetadata(msg *gmail.Message) {
	if msg == nil {
		return
	}
	if headers, err := headersFromRaw(msg.Raw); err == nil {
		if msg.Payload == nil {
			msg.Payload = &gmail.MessagePart{MimeType: "text/plain"}
		}
		msg.Payload.Headers = headers
		if mediaType := mockMediaType(headers); mediaType != "" {
			msg.Payload.MimeType = mediaType
		}
	}
	if m.StoredFromOverride != "" {
		setMockHeader(msg, "From", m.StoredFromOverride)
		return
	}
	if mockHeader(msg, "From") == "" && m.Profile != nil && m.Profile.EmailAddress != "" {
		setMockHeader(msg, "From", m.Profile.EmailAddress)
	}
}

// mockMediaType returns the media type from a Content-Type header, as Gmail
// reports it in MessagePart.MimeType.
func mockMediaType(headers []*gmail.MessagePartHeader) string {
	for _, h := range headers {
		if h == nil || !strings.EqualFold(h.Name, "Content-Type") {
			continue
		}
		if mediaType, _, err := mime.ParseMediaType(h.Value); err == nil {
			return mediaType
		}
		return strings.ToLower(strings.TrimSpace(strings.SplitN(h.Value, ";", 2)[0]))
	}
	return ""
}

func headersFromRaw(raw string) ([]*gmail.MessagePartHeader, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty raw message")
	}
	decoded, err := base64.URLEncoding.DecodeString(raw)
	if err != nil {
		decoded, err = base64.RawURLEncoding.DecodeString(raw)
		if err != nil {
			return nil, err
		}
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(decoded))
	if err != nil {
		return nil, err
	}
	keys := slices.Sorted(maps.Keys(parsed.Header))
	headers := make([]*gmail.MessagePartHeader, 0, len(keys))
	for _, key := range keys {
		for _, value := range parsed.Header[key] {
			headers = append(headers, &gmail.MessagePartHeader{Name: key, Value: value})
		}
	}
	return headers, nil
}

func setMockHeader(msg *gmail.Message, name, value string) {
	if msg.Payload == nil {
		msg.Payload = &gmail.MessagePart{}
	}
	for _, h := range msg.Payload.Headers {
		if h != nil && strings.EqualFold(h.Name, name) {
			h.Value = value
			return
		}
	}
	msg.Payload.Headers = append(msg.Payload.Headers, &gmail.MessagePartHeader{Name: name, Value: value})
}

func mockHeader(msg *gmail.Message, name string) string {
	if msg == nil || msg.Payload == nil {
		return ""
	}
	for _, h := range msg.Payload.Headers {
		if h != nil && strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}
