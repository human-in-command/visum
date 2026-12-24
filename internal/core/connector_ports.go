// The ports of the external systems (ADR 0002), ported from the contract of `assistant/connecteurs/base.py`. The core
// declares them and the adapters of `internal/connectors` implement them. ConnectorRead is what every connector does;
// ConnectorWrite is the two writes of the contract; each interface after them is one ability, that a connector has or
// has not: a caller asks for it, and an absent one is refused by name.
//
// An adapter executes. It answers facts, it never decides whether a write is allowed, and it reports every failure as a
// ConnectorError.

package core

import "context"

// ConnectorCapabilities declares what a connector adapter can do. It is a declaration of ability, not a
// permission: whether an action is allowed is decided by the core guardrails from the mandate and the facts.
type ConnectorCapabilities struct {
	Source              string `json:"source"` // the connector name, as stored: "m365", "gmail", "imap", "demo"…
	Label               string `json:"label"`  // the external system, as messages name it: "Graph"
	CanRead             bool   `json:"can_read"`
	CanWrite            bool   `json:"can_write"` // it implements ConnectorWrite
	CanSend             bool   `json:"can_send"`
	SupportsPreflight   bool   `json:"supports_preflight"`
	SupportsAttachments bool   `json:"supports_attachments"` // attachments on a written message

	Chats            bool   `json:"chats"`              // it has chats to read
	MentionsOwner    bool   `json:"mentions_owner"`     // its messages say whether they name the owner
	SocialNetwork    bool   `json:"social_network"`     // a first contact there waits for the checkpoint
	Drafts           bool   `json:"drafts"`             // it can leave a mail as a draft
	BlindCopy        bool   `json:"blind_copy"`         // it sets and reads again a declared blind copy
	InlineMailImages bool   `json:"inline_mail_images"` // images in the body of a mail
	ChatImages       bool   `json:"chat_images"`        // images in the body of a chat message
	CalendarFilter   bool   `json:"calendar_filter"`    // it reads the calendars it is told to
	CommentNeedsSend bool   `json:"comment_needs_send"` // an answer that is not sent cannot carry a comment
	RoutesByChannel  bool   `json:"routes_by_channel"`  // the channel says which account sends
	PlainTextOnly    bool   `json:"plain_text_only"`
	MaxTextRunes     int    `json:"max_text_runes"` // zero: no limit of its own
	RefPrefix        string `json:"ref_prefix"`     // "sms", "wa", "gm": how its references start

	Marks []MarkKind `json:"marks,omitempty"` // the marks it can set on a mail (ConnectorMarks)
}

// ConnectorRead is the read port every connector implements. No method changes anything at the source.
type ConnectorRead interface {
	Capabilities() ConnectorCapabilities
	// Rights tells the state of the connection from what is stored.
	Rights(ctx context.Context) (ConnectorRights, error)
	Owner(ctx context.Context) (SourceAccount, error)
	// Collect runs one pass. It fails only when every section failed, or when the connection is dead.
	Collect(ctx context.Context, request CollectRequest) (Collection, error)
	ReadChat(ctx context.Context, query ChatQuery) ([]SourceMessage, error)
	ReadMail(ctx context.Context, messageRef string) (SourceMessage, error)
	ChatMembers(ctx context.Context, chatRef string) ([]SourcePerson, error)
	ListAttachments(ctx context.Context, messageRef string) ([]SourceFile, error)
	ReadAttachment(ctx context.Context, query AttachmentQuery) (AttachmentContent, error)
}

// ConnectorStatistics is an optional ability: a connector that counts what it did during a pass (calls, requests) and
// what the provider answered (`statistiques` / `reinitialiser_statistiques`). A collection pass resets it before the
// pass and reads it after. The object holds the keys Python gives it; `http_429` and `retry_after_max_s` are the ones
// the pass reads to back off.
type ConnectorStatistics interface {
	ResetStatistics()
	Statistics() OrderedObject
}

// ConnectorWrite is the write port. Every method of this port and of the write abilities below takes the authorization
// of that one write, and calls its Permit before anything else: no request leaves without it. A write is never
// replayed. A failure after the request may have left is a ConnectorError of code CodeWriteUncertain.
type ConnectorWrite interface {
	// SendChat posts in an existing conversation. Action `message`, target: the conversation.
	SendChat(ctx context.Context, authorization WriteAuthorization, message ChatMessageWrite) (WriteReceipt, error)
	// SendOwnerMail writes to the owner alone. Action `mail`, target: WriteOwnerMailRef.
	SendOwnerMail(ctx context.Context, authorization WriteAuthorization, mail OwnerMailWrite) (WriteReceipt, error)
}

// ConnectorChatOpener writes the first message of a conversation. Action `message`, target: NewChatWrite.TargetRef.
type ConnectorChatOpener interface {
	// OpenChat opens the conversation, reads its members again, and posts only when they are exactly those expected.
	OpenChat(ctx context.Context, authorization WriteAuthorization, chat NewChatWrite) (NewChatReceipt, error)
}

// ConnectorPlannedCalls shows, without a call, what a first message to a conversation not created yet would ask the
// provider (`appels_prevus` of the connector). False when the target names nothing the connector writes to.
type ConnectorPlannedCalls interface {
	PlannedCalls(target ChatTarget) (Value, bool)
}

// ConnectorReactions sets a reaction. Action `reaction`, target: the conversation.
type ConnectorReactions interface {
	React(ctx context.Context, authorization WriteAuthorization, reaction ReactionWrite) (WriteReceipt, error)
}

// MarkWrite is one mark to set on a mail, or to remove when Clear is true.
type MarkWrite struct {
	MessageRef string
	Kind       MarkKind
	Clear      bool
}

// MarkReceipt is the proof of a mark. Already says the mail was already as asked when it was read just before: nothing
// was written, and a mark found there is not Visum's.
type MarkReceipt struct {
	WriteReceipt
	Already bool
}

// ConnectorMarks sets and removes a mark on a mail. Action `mark`, target: the mail. The adapter reads the current mark
// first and writes only when it differs.
type ConnectorMarks interface {
	SetMark(ctx context.Context, authorization WriteAuthorization, mark MarkWrite) (MarkReceipt, error)
}

// ConnectorReactionNames turns what was asked into the reaction the provider accepts, without a call. It is apart from
// ConnectorReactions: a trial database checks a reaction and sets none.
type ConnectorReactionNames interface {
	NormalizeReaction(text string) (string, error)
}

// ConnectorMailWrite writes a mail. Action `mail`, target: WriteMailRef of the operation.
type ConnectorMailWrite interface {
	// WriteMail creates a draft, reads it again, and sends it only when it is exactly the declared mail. A difference
	// is a certain failure, with its Gaps: nothing was sent.
	WriteMail(ctx context.Context, authorization WriteAuthorization, mail MailWrite) (MailReceipt, error)
}

// ConnectorCalendarWrite writes in the calendar. Action `agenda`, target: WriteCalendarRef of the event.
type ConnectorCalendarWrite interface {
	WriteCalendar(ctx context.Context, authorization WriteAuthorization, write CalendarWrite) (CalendarReceipt, error)
}

// ConnectorSendMode tells how the owner set the connection: a fact. The core decides what it closes.
type ConnectorSendMode interface {
	// DraftOnly reports whether a mail may only be left as a draft.
	DraftOnly(ctx context.Context) (bool, error)
}

// ConnectorSignIn opens an interactive sign-in flow for the owner, writing instructions for the
// owner to show and returning the stored connection rights once complete. No secret or device code
// is ever emitted.
type ConnectorSignIn interface {
	SignIn(ctx context.Context, show func(line string)) (ConnectorRights, error)
}

// ConnectorConversations reads a whole mail thread.
type ConnectorConversations interface {
	ReadConversation(ctx context.Context, query ChatQuery) ([]SourceMessage, error)
}

// ConnectorMailSearch searches at the source.
type ConnectorMailSearch interface {
	SearchMail(ctx context.Context, query string, limit int) ([]SourceMessage, error)
}

// ConnectorMailFinder finds a mail that moved.
type ConnectorMailFinder interface {
	// FindMail gives every current reference of an internet message id, drafts left out. None or several is an answer:
	// the caller never guesses.
	FindMail(ctx context.Context, internetMessageID string) ([]string, error)
}

// ConnectorSourceClass reads again the class the source gives a mail.
type ConnectorSourceClass interface {
	ReadSourceClass(ctx context.Context, messageRef string) (string, error)
}

// ConnectorCalendarRead reads the calendar on demand.
type ConnectorCalendarRead interface {
	// ReadCalendar gives the events of a window, and whether the source cut the list.
	ReadCalendar(ctx context.Context, window TimeSpan, calendars string) (events []SourceEvent, truncated bool, err error)
	// ReadEvent gives an event by its reference or its iCalendar UID: several for a series, none when it is unknown.
	ReadEvent(ctx context.Context, ref, calendars string) ([]SourceEvent, error)
}

// HistoryChat is one chat of an account, for the historical backfill: the channel with its members, and the
// UTC ISO date of its last message, "" when the source does not tell.
type HistoryChat struct {
	Channel SourceChannel
	Preview string
}

// HistoryChatPage is one page of the messages of a chat, newest first. Oldest is the raw date of the last
// element of the page ("" when it held nothing): a resume starts under it.
type HistoryChatPage struct {
	Messages []SourceMessage
	Next     string // the nextLink of the page, "" when the chat is exhausted
	Oldest   string
}

// HistoryMailPage is one page of mails of one folder, newest first, with the channel of each mail kept.
// Done says the page crossed the window start: there is nothing older to read.
type HistoryMailPage struct {
	Messages   []SourceMessage // with their recipients
	Channels   []SourceChannel
	Next       string
	Oldest     string
	Done       bool
	Unreadable []string // refs of the mails of the page that could not be read: never dropped in silence
	// SetAside is a gap for each unreadable mail the connector can date on its own (To and From "" when it cannot):
	// with them, a gap fill goes on past the mail (SetAsideGaps). A connector that gives none fails the fill.
	SetAside []CollectionGap
}

// ConnectorHistoryChats is the chat half of the historical backfill (`lister_chats_historique` and
// `page_messages_chat`): every chat with its members, then the pages of their messages, read-only at the source.
// A connector that does not implement it has no chat backfill (`a_chats`): the caller leaves the chats out, or
// refuses the whole call when it has no mail half either.
type ConnectorHistoryChats interface {
	// ListHistoryChats lists every chat of the account, and whether the source cut the list.
	ListHistoryChats(ctx context.Context) (chats []HistoryChat, truncated bool, err error)
	// PageHistoryChat reads one page of the messages of a chat, newest first. suite is the nextLink the
	// previous page answered, before the raw date of the oldest item already read (a resume).
	PageHistoryChat(ctx context.Context, chatRef, suite, before string) (HistoryChatPage, error)
}

// ConnectorHistoryMails is the mail half of the historical backfill (`page_mails`): the pages of the mails,
// read-only at the source. A connector that does not implement it has no mail backfill (`a_mails`).
type ConnectorHistoryMails interface {
	// PageHistoryMails reads one page of one mail folder ("recus" or "envoyes"), newest first, down to the
	// window start. suite and before are those of ConnectorHistoryChats.
	PageHistoryMails(ctx context.Context, folder, suite, before, startISO string) (HistoryMailPage, error)
}

// ConnectorHistoryWindow reads one mail folder between two instants, to fill a gap of the ledger (#773). Chat
// channels are read with ConnectorHistoryChats.
type ConnectorHistoryWindow interface {
	// PageHistoryWindow reads one page of the mails of folder (the channel of the gap) received within
	// [fromISO, toISO], read-only. suite is the Next of the previous page, "" for the first one; Done says nothing
	// of the window is left to read.
	PageHistoryWindow(ctx context.Context, folder, fromISO, toISO, suite string) (HistoryMailPage, error)
}

// ConnectorHistoryBound is what the current collection already covered of one source,
// read from its cursors alone. A connector without it leaves nothing to the collection: the backfill keeps
// everything it reads.
type ConnectorHistoryBound interface {
	// HistoryCollectionBound answers whether the collection ever read the source, and the UTC ISO date from
	// which the source is still the collection's, "" when that is unknown.
	HistoryCollectionBound(cursors ConnectorCursors, kind, ref string) (seeded bool, bound string)
}

// HistoryAbilities is what one connector reads of its past: each half is nil when the connector does not
// implement it, exactly as the reference asks `callable(getattr(connecteur, ...))`.
type HistoryAbilities struct {
	Chats  ConnectorHistoryChats  // nil: no chat backfill
	Mails  ConnectorHistoryMails  // nil: no mail backfill
	Window ConnectorHistoryWindow // nil: no gap fill of a mail folder (#824)
	Bound  ConnectorHistoryBound  // nil: nothing is left to the collection
}

// Any says whether the connector reads any history at all.
func (h HistoryAbilities) Any() bool { return h.Chats != nil || h.Mails != nil }

// MailRequestsRequest describes a planned mail write for dry-run inspection (`requetes_mail`).
type MailRequestsRequest struct {
	Operation  string
	Recipients MailRecipients
	Subject    string
	HTMLBody   string
	Files      []MailFile
	Types      []string // the MIME type of each of Files, in the same order
	Draft      bool     // the draft stays in the mailbox: no send is planned
}

// ConnectorMailRequests is an optional ability: a connector that describes the provider calls
// a mail write would issue without executing them (`requetes_mail`).
type ConnectorMailRequests interface {
	MailRequests(req MailRequestsRequest) []OrderedObject
}
