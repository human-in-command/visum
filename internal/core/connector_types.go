// Every instant is UTC ISO, every text plain, and a reference opaque: only its connector can read it.
// An empty string is a fact the source does not give.

package core

import "encoding/json"

const (
	SourceClassPrimary = "primary"
	SourceClassOther   = "other"
)

const SourceBodyMaxRunes = 20000

const (
	EventNew       = "nouveau"
	EventModified  = "modifie"
	EventUnchanged = "inchange"
)

type SourceAccount struct {
	Name         string
	Mail         string
	Addresses    []string
	AccountID    string
	Phones       []string // E.164
	MessagingIDs []string // "sms:+…", "wa:…"
}

// An empty AccountID is unknown: a messaging id is never put there.
type SourcePerson struct {
	Name          string
	Mail          string
	MailUncertain bool // the source does not guarantee that the address is theirs
	AccountID     string
	Phone         string
	MessagingID   string
}

type SourceChannel struct {
	Ref     string
	Type    string
	Title   string
	Tool    string // "" falls back to ToolFor(system, Type)
	Unread  *bool  // optional source unread flag; nil when the source does not report it
	Members []SourcePerson
}

type SourceRecipient struct {
	Name string
	Mail string
	Role string
}

type SourceFile struct {
	ID   string
	Name string
	Type string
	Size int64
}

type SourceMessage struct {
	ChannelRef        string
	Ref               string
	ConversationRef   string
	InternetMessageID string
	ReplyToRef        string
	Author            SourcePerson
	AuthorAppID       string
	FromOwner         bool // decided by the identity of the account, never by a display name
	ReceivedAt        string
	Subject           string
	Body              string
	HasAttachments    bool
	Attachments       []SourceFile
	Images            []SourceFile
	Recipients        []SourceRecipient
	SourceClass       string // "" when the source has none
	MentionsOwner     *bool  // nil when the source does not tell: never a guess
	ICalUID           string
	EventRef          string
	MeetingType       string           // "request", "cancel", "" for an ordinary mail
	MeetingResponse   string           // "accepted", "declined", "tentative", "unknown", "" for an ordinary mail
	Read              *bool            // optional source read flag; nil when the source does not report it
	EditedAt          string           // when the source reports an edit instant, empty when unknown
	Reactions         []SourceReaction // nil when reactions were not read; empty non-nil slice when cleared
	MailFacts         *SourceMailFacts // the typed header fields, nil outside mail
}

type EventSnapshot struct {
	Start       string
	End         string
	Cancelled   bool
	OwnerAnswer string
}

type SourceAttendee struct {
	Name   string
	Mail   string
	Answer string
	Role   string
}

type SourceEvent struct {
	Ref               string
	ICalUID           string
	SeriesRef         string
	Type              string
	Subject           string
	Start             string
	End               string
	AllDay            bool
	OrganizerName     string
	OrganizerMail     string
	OwnerOrganizes    bool
	OwnerAnswer       string
	ShownAs           string
	Online            bool
	Cancelled         bool
	ModifiedAt        string
	Signature         string
	CalendarSignature string
	AgendaID          string
	AgendaName        string
	Attendees         []SourceAttendee
	Change            string
	Reread            bool
	Previous          *EventSnapshot
}

type SourceReaction struct {
	Reaction  string
	AccountID string
	Name      string
	At        string
	FromOwner bool
}

// An empty Reactions slice means they were taken away. With zero messages on a re-read, emit an entry with ChannelRef
// and an empty MessageRef, so the reaction cursor advances.
type SourceReactions struct {
	ChannelRef string
	MessageRef string
	Reactions  []SourceReaction
}

type SourceReadState struct {
	ChannelRef     string
	Unread         bool
	LastMessageRef string
	MessageRef     string
	Read           *bool
}

// Not a conversation: the "chats" cursor entry where the late-message margin stops.
const CursorFloorKey = "@plancher"

// A key outside CursorSectionsForPass is dropped silently. A chat connector keys its "chats" cursor by conversation reference:
// the rollback of a conversation that failed to be stored restores it.
type ConnectorCursors map[string]json.RawMessage

// Told without a call and without a secret.
type ConnectorRights struct {
	Valid     bool
	ExpiresAt string
	Scopes    []string
	Problem   string // why it is not valid, "" when it is
}

type TimeSpan struct {
	Start string
	End   string
}

type CollectScope string

const (
	CollectAll          CollectScope = ""
	CollectNotes        CollectScope = "notes"
	CollectChats        CollectScope = "teams"
	CollectWithoutTeams CollectScope = "without_teams"
)

// Now is the instant of the pass: an adapter reads no clock to decide a window.
// A zero limit is the connector's default.
type CollectRequest struct {
	Cursors                ConnectorCursors
	Now                    string
	Scope                  CollectScope
	MailLimit              int
	CalendarDays           int
	Calendars              string
	HotChats               []string
	NoteChats              []string
	ReactionChats          []string
	WholeChats             bool
	TeamChannelDays        int
	TeamChannelIntervalMin int
	ForceTeamChannels      bool
}

// A window the pass could not read, while its cursor moved past it, is a Gap in the ledger: never only a warning.
type Collection struct {
	Channels             []SourceChannel
	Messages             []SourceMessage
	Events               []SourceEvent
	RemovedEvents        []int64
	RereadEvents         []string
	Reactions            []SourceReactions
	IgnoredReactionChats []string
	ReadStates           []SourceReadState
	Cursors              ConnectorCursors
	CalendarRead         *TimeSpan // the window whose whole calendar was read, nil when it was cut
	FirstPass            bool      // nothing was ever read: nothing of it wakes the agent
	InitialSections      []string
	FailedSections       []string
	Warnings             []string
	Gaps                 []CollectionGap
}

// A zero Limit is the default.
type ChatQuery struct {
	Ref   string
	After string
	Until string
	Limit int
}

type AttachmentQuery struct {
	MessageRef  string
	FileID      string
	ChannelRef  string
	ChannelType string
	ParentRef   string
	MaxBytes    int64 // zero is the default of the connector
}

// The adapter writes nothing on disk: the caller checks the name, then stores it.
type AttachmentContent struct {
	Name    string
	Type    string
	Content []byte
	Mail    *SourceMessage // the mail an attached message holds, nil for an ordinary file
}
