// The ports of the external systems (ADR 0002). An adapter executes: it answers facts, never decides whether a write is allowed,
// and reports every failure as a ConnectorError.

package core

import "context"

// A declaration of ability, not a permission: the core guardrails decide what is allowed.
type ConnectorCapabilities struct {
	Source              string `json:"source"`
	Label               string `json:"label"`
	CanRead             bool   `json:"can_read"`
	CanWrite            bool   `json:"can_write"`
	CanSend             bool   `json:"can_send"`
	SupportsPreflight   bool   `json:"supports_preflight"`
	SupportsAttachments bool   `json:"supports_attachments"`

	Chats            bool   `json:"chats"`
	MentionsOwner    bool   `json:"mentions_owner"`
	SocialNetwork    bool   `json:"social_network"` // a first contact there waits for the checkpoint
	Drafts           bool   `json:"drafts"`
	BlindCopy        bool   `json:"blind_copy"`
	InlineMailImages bool   `json:"inline_mail_images"`
	ChatImages       bool   `json:"chat_images"`
	CalendarFilter   bool   `json:"calendar_filter"`
	CommentNeedsSend bool   `json:"comment_needs_send"` // an answer that is not sent cannot carry a comment
	RoutesByChannel  bool   `json:"routes_by_channel"`
	PlainTextOnly    bool   `json:"plain_text_only"`
	MaxTextRunes     int    `json:"max_text_runes"` // zero: no limit of its own
	RefPrefix        string `json:"ref_prefix"`

	Marks []MarkKind `json:"marks,omitempty"`
}

// ConnectorRead is the read port every connector implements. No method changes anything at the source.
type ConnectorRead interface {
	Capabilities() ConnectorCapabilities
	Rights(ctx context.Context) (ConnectorRights, error)
	Owner(ctx context.Context) (SourceAccount, error)
	Collect(ctx context.Context, request CollectRequest) (Collection, error)
	ReadChat(ctx context.Context, query ChatQuery) ([]SourceMessage, error)
	ReadMail(ctx context.Context, messageRef string) (SourceMessage, error)
	ChatMembers(ctx context.Context, chatRef string) ([]SourcePerson, error)
	ListAttachments(ctx context.Context, messageRef string) ([]SourceFile, error)
	ReadAttachment(ctx context.Context, query AttachmentQuery) (AttachmentContent, error)
}

type ConnectorStatistics interface {
	ResetStatistics()
	Statistics() OrderedObject
}

// Every write takes its own authorization and calls Permit first: no request leaves without it.
// A write is never replayed; a failure that may have left is CodeWriteUncertain.
type ConnectorWrite interface {
	SendChat(ctx context.Context, authorization WriteAuthorization, message ChatMessageWrite) (WriteReceipt, error)
	SendOwnerMail(ctx context.Context, authorization WriteAuthorization, mail OwnerMailWrite) (WriteReceipt, error)
}

type ConnectorChatOpener interface {
	// Posts only when the members read again are exactly those expected.
	OpenChat(ctx context.Context, authorization WriteAuthorization, chat NewChatWrite) (NewChatReceipt, error)
}

// False when the target names nothing the connector writes to.
type ConnectorPlannedCalls interface {
	PlannedCalls(target ChatTarget) (Value, bool)
}

type ConnectorReactions interface {
	React(ctx context.Context, authorization WriteAuthorization, reaction ReactionWrite) (WriteReceipt, error)
}

type MarkWrite struct {
	MessageRef string
	Kind       MarkKind
	Clear      bool
}

// Already: the mail was already as asked; nothing was written, and that mark is not Visum's.
type MarkReceipt struct {
	WriteReceipt
	Already bool
}

type ConnectorMarks interface {
	SetMark(ctx context.Context, authorization WriteAuthorization, mark MarkWrite) (MarkReceipt, error)
}

// Apart from ConnectorReactions: a trial database checks a reaction and sets none.
type ConnectorReactionNames interface {
	NormalizeReaction(text string) (string, error)
}

type ConnectorMailWrite interface {
	// Sends only when the draft read again is exactly the declared mail; a difference is a certain failure: nothing was sent.
	WriteMail(ctx context.Context, authorization WriteAuthorization, mail MailWrite) (MailReceipt, error)
}

type ConnectorCalendarWrite interface {
	WriteCalendar(ctx context.Context, authorization WriteAuthorization, write CalendarWrite) (CalendarReceipt, error)
}

type ConnectorSendMode interface {
	DraftOnly(ctx context.Context) (bool, error)
}

// No secret or device code is ever emitted.
type ConnectorSignIn interface {
	SignIn(ctx context.Context, show func(line string)) (ConnectorRights, error)
}

type ConnectorConversations interface {
	ReadConversation(ctx context.Context, query ChatQuery) ([]SourceMessage, error)
}

type ConnectorMailSearch interface {
	SearchMail(ctx context.Context, query string, limit int) ([]SourceMessage, error)
}

type ConnectorMailFinder interface {
	// None or several is an answer: the caller never guesses.
	FindMail(ctx context.Context, internetMessageID string) ([]string, error)
}

type ConnectorSourceClass interface {
	ReadSourceClass(ctx context.Context, messageRef string) (string, error)
}

type ConnectorCalendarRead interface {
	ReadCalendar(ctx context.Context, window TimeSpan, calendars string) (events []SourceEvent, truncated bool, err error)
	// Several for a series; none when unknown.
	ReadEvent(ctx context.Context, ref, calendars string) ([]SourceEvent, error)
}

// Its last message's UTC ISO date; "" when the source does not tell.
type HistoryChat struct {
	Channel SourceChannel
	Preview string
}

// Oldest: raw date of the page's last element, "" when it held nothing; a resume starts under it.
type HistoryChatPage struct {
	Messages []SourceMessage
	Next     string // the nextLink of the page, "" when the chat is exhausted
	Oldest   string
}

// Done: the page crossed the window start; there is nothing older to read.
type HistoryMailPage struct {
	Messages   []SourceMessage
	Channels   []SourceChannel
	Next       string
	Oldest     string
	Done       bool
	Unreadable []string // never dropped in silence
	// A gap per unreadable mail the connector can date; To and From "" when it cannot.
	// A connector that gives none fails the fill.
	SetAside []CollectionGap
}

type ConnectorHistoryChats interface {
	ListHistoryChats(ctx context.Context) (chats []HistoryChat, truncated bool, err error)
	PageHistoryChat(ctx context.Context, chatRef, suite, before string) (HistoryChatPage, error)
}

type ConnectorHistoryMails interface {
	PageHistoryMails(ctx context.Context, folder, suite, before, startISO string) (HistoryMailPage, error)
}

// Fills a gap of the ledger (#773); chat channels use ConnectorHistoryChats.
type ConnectorHistoryWindow interface {
	PageHistoryWindow(ctx context.Context, folder, fromISO, toISO, suite string) (HistoryMailPage, error)
}

// Without it, the backfill keeps everything it reads.
type ConnectorHistoryBound interface {
	// "" when that date is unknown.
	HistoryCollectionBound(cursors ConnectorCursors, kind, ref string) (seeded bool, bound string)
}

// Each half is nil when the connector does not implement it.
type HistoryAbilities struct {
	Chats  ConnectorHistoryChats  // nil: no chat backfill
	Mails  ConnectorHistoryMails  // nil: no mail backfill
	Window ConnectorHistoryWindow // nil: no gap fill of a mail folder (#824)
	Bound  ConnectorHistoryBound  // nil: nothing is left to the collection
}

func (h HistoryAbilities) Any() bool { return h.Chats != nil || h.Mails != nil }

type MailRequestsRequest struct {
	Operation  string
	Recipients MailRecipients
	Subject    string
	HTMLBody   string
	Files      []MailFile
	Types      []string // the MIME type of each of Files, in the same order
	Draft      bool     // the draft stays in the mailbox: no send is planned
}

type ConnectorMailRequests interface {
	MailRequests(req MailRequestsRequest) []OrderedObject
}
