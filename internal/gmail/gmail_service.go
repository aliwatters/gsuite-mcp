package gmail

import (
	"context"
	"fmt"

	"google.golang.org/api/gmail/v1"

	"github.com/aliwatters/gsuite-mcp/internal/common"
)

// === Gmail sub-interfaces (domain-scoped, ≤5 methods each) ===

// GmailMessageReader provides read access to Gmail messages.
type GmailMessageReader interface {
	ListMessages(ctx context.Context, query string, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error)
	// ListMessagesForExport lists one page of message IDs for gmail_export,
	// with explicit control over whether SPAM and TRASH are included.
	ListMessagesForExport(ctx context.Context, query string, includeSpamTrash bool, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error)
	GetMessage(ctx context.Context, messageID, format string) (*gmail.Message, error)
	GetAttachment(ctx context.Context, messageID, attachmentID string) (*gmail.MessagePartBody, error)
}

// GmailMessageWriter provides write/mutation operations on Gmail messages.
type GmailMessageWriter interface {
	SendMessage(ctx context.Context, message *gmail.Message) (*gmail.Message, error)
	ModifyMessage(ctx context.Context, messageID string, req *gmail.ModifyMessageRequest) (*gmail.Message, error)
	TrashMessage(ctx context.Context, messageID string) (*gmail.Message, error)
	UntrashMessage(ctx context.Context, messageID string) (*gmail.Message, error)
	BatchModifyMessages(ctx context.Context, req *gmail.BatchModifyMessagesRequest) error
}

// GmailThreadService manages Gmail conversation threads.
type GmailThreadService interface {
	GetThread(ctx context.Context, threadID, format string) (*gmail.Thread, error)
	ModifyThread(ctx context.Context, threadID string, req *gmail.ModifyThreadRequest) (*gmail.Thread, error)
	TrashThread(ctx context.Context, threadID string) (*gmail.Thread, error)
	UntrashThread(ctx context.Context, threadID string) (*gmail.Thread, error)
}

// GmailLabelService manages Gmail labels.
type GmailLabelService interface {
	ListLabels(ctx context.Context) (*gmail.ListLabelsResponse, error)
	GetLabel(ctx context.Context, labelID string) (*gmail.Label, error)
	CreateLabel(ctx context.Context, label *gmail.Label) (*gmail.Label, error)
	UpdateLabel(ctx context.Context, labelID string, label *gmail.Label) (*gmail.Label, error)
	DeleteLabel(ctx context.Context, labelID string) error
}

// GmailDraftService manages Gmail draft messages.
type GmailDraftService interface {
	ListDrafts(ctx context.Context, maxResults int64, pageToken string) (*gmail.ListDraftsResponse, error)
	GetDraft(ctx context.Context, draftID, format string) (*gmail.Draft, error)
	CreateDraft(ctx context.Context, draft *gmail.Draft) (*gmail.Draft, error)
	UpdateDraft(ctx context.Context, draftID string, draft *gmail.Draft) (*gmail.Draft, error)
	DeleteDraft(ctx context.Context, draftID string) error
	SendDraft(ctx context.Context, draft *gmail.Draft) (*gmail.Message, error)
}

// GmailFilterService manages Gmail filters.
type GmailFilterService interface {
	ListFilters(ctx context.Context) (*gmail.ListFiltersResponse, error)
	CreateFilter(ctx context.Context, filter *gmail.Filter) (*gmail.Filter, error)
	DeleteFilter(ctx context.Context, filterID string) error
}

// GmailSettingsService manages Gmail account settings.
type GmailSettingsService interface {
	GetProfile(ctx context.Context) (*gmail.Profile, error)
	GetVacationSettings(ctx context.Context) (*gmail.VacationSettings, error)
	UpdateVacationSettings(ctx context.Context, settings *gmail.VacationSettings) (*gmail.VacationSettings, error)
}

// GmailSendAsService manages Gmail send-as aliases.
type GmailSendAsService interface {
	ListSendAs(ctx context.Context) ([]*gmail.SendAs, error)
	GetSendAs(ctx context.Context, sendAsEmail string) (*gmail.SendAs, error)
	CreateSendAs(ctx context.Context, sendAs *gmail.SendAs) (*gmail.SendAs, error)
	UpdateSendAs(ctx context.Context, sendAsEmail string, sendAs *gmail.SendAs) (*gmail.SendAs, error)
	DeleteSendAs(ctx context.Context, sendAsEmail string) error
	VerifySendAs(ctx context.Context, sendAsEmail string) error
}

// GmailDelegateService manages Gmail account delegates.
type GmailDelegateService interface {
	ListDelegates(ctx context.Context) ([]*gmail.Delegate, error)
	CreateDelegate(ctx context.Context, delegate *gmail.Delegate) (*gmail.Delegate, error)
	DeleteDelegate(ctx context.Context, delegateEmail string) error
}

// GmailService defines the complete interface for Gmail operations.
// It is composed from focused sub-interfaces, each covering a single domain.
// This abstraction enables dependency injection and testing.
type GmailService interface {
	GmailMessageReader
	GmailMessageWriter
	GmailThreadService
	GmailLabelService
	GmailDraftService
	GmailFilterService
	GmailSettingsService
	GmailSendAsService
	GmailDelegateService
}

// RealGmailService wraps the actual Gmail API service.
type RealGmailService struct {
	service *gmail.Service
}

// NewRealGmailService creates a new RealGmailService.
func NewRealGmailService(service *gmail.Service) *RealGmailService {
	return &RealGmailService{service: service}
}

// === Messages ===

func (s *RealGmailService) ListMessages(ctx context.Context, query string, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error) {
	call := s.service.Users.Messages.List(common.GmailUserMe).Q(query).MaxResults(maxResults)
	if pageToken != "" {
		call = call.PageToken(pageToken)
	}
	return call.Context(ctx).Do()
}

func (s *RealGmailService) ListMessagesForExport(ctx context.Context, query string, includeSpamTrash bool, maxResults int64, pageToken string) (*gmail.ListMessagesResponse, error) {
	call := s.service.Users.Messages.List(common.GmailUserMe).Q(query).MaxResults(maxResults).IncludeSpamTrash(includeSpamTrash)
	if pageToken != "" {
		call = call.PageToken(pageToken)
	}
	return call.Context(ctx).Do()
}

func (s *RealGmailService) GetMessage(ctx context.Context, messageID, format string) (*gmail.Message, error) {
	return s.service.Users.Messages.Get(common.GmailUserMe, messageID).Format(format).Context(ctx).Do()
}

func (s *RealGmailService) SendMessage(ctx context.Context, message *gmail.Message) (*gmail.Message, error) {
	return s.service.Users.Messages.Send(common.GmailUserMe, message).Context(ctx).Do()
}

func (s *RealGmailService) ModifyMessage(ctx context.Context, messageID string, req *gmail.ModifyMessageRequest) (*gmail.Message, error) {
	return s.service.Users.Messages.Modify(common.GmailUserMe, messageID, req).Context(ctx).Do()
}

func (s *RealGmailService) TrashMessage(ctx context.Context, messageID string) (*gmail.Message, error) {
	return s.service.Users.Messages.Trash(common.GmailUserMe, messageID).Context(ctx).Do()
}

func (s *RealGmailService) UntrashMessage(ctx context.Context, messageID string) (*gmail.Message, error) {
	return s.service.Users.Messages.Untrash(common.GmailUserMe, messageID).Context(ctx).Do()
}

func (s *RealGmailService) BatchModifyMessages(ctx context.Context, req *gmail.BatchModifyMessagesRequest) error {
	return s.service.Users.Messages.BatchModify(common.GmailUserMe, req).Context(ctx).Do()
}

// === Threads ===

func (s *RealGmailService) GetThread(ctx context.Context, threadID, format string) (*gmail.Thread, error) {
	return s.service.Users.Threads.Get(common.GmailUserMe, threadID).Format(format).Context(ctx).Do()
}

func (s *RealGmailService) ModifyThread(ctx context.Context, threadID string, req *gmail.ModifyThreadRequest) (*gmail.Thread, error) {
	return s.service.Users.Threads.Modify(common.GmailUserMe, threadID, req).Context(ctx).Do()
}

func (s *RealGmailService) TrashThread(ctx context.Context, threadID string) (*gmail.Thread, error) {
	return s.service.Users.Threads.Trash(common.GmailUserMe, threadID).Context(ctx).Do()
}

func (s *RealGmailService) UntrashThread(ctx context.Context, threadID string) (*gmail.Thread, error) {
	return s.service.Users.Threads.Untrash(common.GmailUserMe, threadID).Context(ctx).Do()
}

// === Labels ===

func (s *RealGmailService) ListLabels(ctx context.Context) (*gmail.ListLabelsResponse, error) {
	return s.service.Users.Labels.List(common.GmailUserMe).Context(ctx).Do()
}

func (s *RealGmailService) GetLabel(ctx context.Context, labelID string) (*gmail.Label, error) {
	return s.service.Users.Labels.Get(common.GmailUserMe, labelID).Context(ctx).Do()
}

func (s *RealGmailService) CreateLabel(ctx context.Context, label *gmail.Label) (*gmail.Label, error) {
	return s.service.Users.Labels.Create(common.GmailUserMe, label).Context(ctx).Do()
}

func (s *RealGmailService) UpdateLabel(ctx context.Context, labelID string, label *gmail.Label) (*gmail.Label, error) {
	return s.service.Users.Labels.Update(common.GmailUserMe, labelID, label).Context(ctx).Do()
}

func (s *RealGmailService) DeleteLabel(ctx context.Context, labelID string) error {
	return s.service.Users.Labels.Delete(common.GmailUserMe, labelID).Context(ctx).Do()
}

// === Drafts ===

func (s *RealGmailService) ListDrafts(ctx context.Context, maxResults int64, pageToken string) (*gmail.ListDraftsResponse, error) {
	call := s.service.Users.Drafts.List(common.GmailUserMe).MaxResults(maxResults)
	if pageToken != "" {
		call = call.PageToken(pageToken)
	}
	return call.Context(ctx).Do()
}

func (s *RealGmailService) GetDraft(ctx context.Context, draftID, format string) (*gmail.Draft, error) {
	return s.service.Users.Drafts.Get(common.GmailUserMe, draftID).Format(format).Context(ctx).Do()
}

func (s *RealGmailService) CreateDraft(ctx context.Context, draft *gmail.Draft) (*gmail.Draft, error) {
	return s.service.Users.Drafts.Create(common.GmailUserMe, draft).Context(ctx).Do()
}

func (s *RealGmailService) UpdateDraft(ctx context.Context, draftID string, draft *gmail.Draft) (*gmail.Draft, error) {
	return s.service.Users.Drafts.Update(common.GmailUserMe, draftID, draft).Context(ctx).Do()
}

func (s *RealGmailService) DeleteDraft(ctx context.Context, draftID string) error {
	return s.service.Users.Drafts.Delete(common.GmailUserMe, draftID).Context(ctx).Do()
}

func (s *RealGmailService) SendDraft(ctx context.Context, draft *gmail.Draft) (*gmail.Message, error) {
	return s.service.Users.Drafts.Send(common.GmailUserMe, draft).Context(ctx).Do()
}

// === Attachments ===

func (s *RealGmailService) GetAttachment(ctx context.Context, messageID, attachmentID string) (*gmail.MessagePartBody, error) {
	return s.service.Users.Messages.Attachments.Get(common.GmailUserMe, messageID, attachmentID).Context(ctx).Do()
}

// === Filters ===

func (s *RealGmailService) ListFilters(ctx context.Context) (*gmail.ListFiltersResponse, error) {
	return s.service.Users.Settings.Filters.List(common.GmailUserMe).Context(ctx).Do()
}

func (s *RealGmailService) CreateFilter(ctx context.Context, filter *gmail.Filter) (*gmail.Filter, error) {
	return s.service.Users.Settings.Filters.Create(common.GmailUserMe, filter).Context(ctx).Do()
}

func (s *RealGmailService) DeleteFilter(ctx context.Context, filterID string) error {
	return s.service.Users.Settings.Filters.Delete(common.GmailUserMe, filterID).Context(ctx).Do()
}

// === Profile & Settings ===

func (s *RealGmailService) GetProfile(ctx context.Context) (*gmail.Profile, error) {
	return s.service.Users.GetProfile(common.GmailUserMe).Context(ctx).Do()
}

func (s *RealGmailService) GetVacationSettings(ctx context.Context) (*gmail.VacationSettings, error) {
	return s.service.Users.Settings.GetVacation(common.GmailUserMe).Context(ctx).Do()
}

func (s *RealGmailService) UpdateVacationSettings(ctx context.Context, settings *gmail.VacationSettings) (*gmail.VacationSettings, error) {
	return s.service.Users.Settings.UpdateVacation(common.GmailUserMe, settings).Context(ctx).Do()
}

// === Send-As ===

func (s *RealGmailService) ListSendAs(ctx context.Context) ([]*gmail.SendAs, error) {
	resp, err := s.service.Users.Settings.SendAs.List(common.GmailUserMe).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("listing send-as addresses: %w", err)
	}
	return resp.SendAs, nil
}

func (s *RealGmailService) GetSendAs(ctx context.Context, sendAsEmail string) (*gmail.SendAs, error) {
	return s.service.Users.Settings.SendAs.Get(common.GmailUserMe, sendAsEmail).Context(ctx).Do()
}

func (s *RealGmailService) CreateSendAs(ctx context.Context, sendAs *gmail.SendAs) (*gmail.SendAs, error) {
	return s.service.Users.Settings.SendAs.Create(common.GmailUserMe, sendAs).Context(ctx).Do()
}

func (s *RealGmailService) UpdateSendAs(ctx context.Context, sendAsEmail string, sendAs *gmail.SendAs) (*gmail.SendAs, error) {
	return s.service.Users.Settings.SendAs.Patch(common.GmailUserMe, sendAsEmail, sendAs).Context(ctx).Do()
}

func (s *RealGmailService) DeleteSendAs(ctx context.Context, sendAsEmail string) error {
	return s.service.Users.Settings.SendAs.Delete(common.GmailUserMe, sendAsEmail).Context(ctx).Do()
}

func (s *RealGmailService) VerifySendAs(ctx context.Context, sendAsEmail string) error {
	return s.service.Users.Settings.SendAs.Verify(common.GmailUserMe, sendAsEmail).Context(ctx).Do()
}

// === Delegates ===

func (s *RealGmailService) ListDelegates(ctx context.Context) ([]*gmail.Delegate, error) {
	resp, err := s.service.Users.Settings.Delegates.List(common.GmailUserMe).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("listing delegates: %w", err)
	}
	return resp.Delegates, nil
}

func (s *RealGmailService) CreateDelegate(ctx context.Context, delegate *gmail.Delegate) (*gmail.Delegate, error) {
	return s.service.Users.Settings.Delegates.Create(common.GmailUserMe, delegate).Context(ctx).Do()
}

func (s *RealGmailService) DeleteDelegate(ctx context.Context, delegateEmail string) error {
	return s.service.Users.Settings.Delegates.Delete(common.GmailUserMe, delegateEmail).Context(ctx).Do()
}
