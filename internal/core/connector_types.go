// The normalized values a connector gives (ported from the formats of `assistant/connecteurs/base.py`). They are part of
// the port: the collection and the rules read these values and never a payload of a provider. Every instant is UTC ISO
// (`2026-10-16T09:59:04Z`), every text is plain, and a reference is opaque: only its connector can read it. An empty
// string is a fact the source does not give.

package core

import "encoding/json"

// The classes a source gives a mail: the tab of Gmail, the focused inbox of Microsoft 365.
const (
	SourceClassPrimary = "primary"
	SourceClassOther   = "other"
)

// SourceBodyMaxRunes is the length a connector keeps of the body of a message (`CORPS_MAX`).
const SourceBodyMaxRunes = 20000

// The changes of a collected event since the last pass, as stored.
const (
	EventNew       = "nouveau"
	EventModified  = "modifie"
	EventUnchanged = "inchange"
)

// SourceAccount is the owner as the account knows them.
type SourceAccount struct {
	Name         string
	Mail         string
	Addresses    []string // every address of the account, Mail included
	AccountID    string
	Phones       []string // E.164
	MessagingIDs []string // "sms:+…", "wa:…"
}

// SourcePerson is a person as the source names them. An empty AccountID is unknown: a messaging id is never put there.
type SourcePerson struct {
	Name          string
	Mail          string
	MailUncertain bool // the source does not guarantee that the address is theirs
	AccountID     string
	Phone         string
	MessagingID   string
}

// SourceChannel is a conversation, a mail thread or a calendar. Type is one of StyleChannelTypes.
type SourceChannel struct {
	Ref     string
	Type    string
	Title   string
	Tool    string // optional canonical tool override; empty falls back to ToolFor(system, Type)
	Unread  *bool  // optional source unread flag; nil when the source does not report it
	Members []SourcePerson
}

// SourceRecipient is a recipient of a mail. Role is "to" or "cc".
type SourceRecipient struct {
	Name string
	Mail string
	Role string
}

// SourceFile is an attachment, or an image pasted in a body, without its content.
type SourceFile struct {
	ID   string
	Name string
	Type string
	Size int64
}

// SourceMessage is one mail or one chat message.
type SourceMessage struct {
	ChannelRef        string
	Ref               string
	ConversationRef   string
	InternetMessageID string
	ReplyToRef        string
	Author            SourcePerson
	AuthorAppID       string // the application that wrote, when no account did
	FromOwner         bool   // decided by the identity of the account, never by a display name
	ReceivedAt        string
	Subject           string
	Body              string
	HasAttachments    bool
	Attachments       []SourceFile
	Images            []SourceFile      // pasted images, each one marked "[image N]" in Body
	Recipients        []SourceRecipient // mails only
	SourceClass       string            // SourceClassPrimary, SourceClassOther, "" when the source has none
	MentionsOwner     *bool             // nil when the source does not tell: never a guess
	ICalUID           string            // the meeting an invitation mail is about
	EventRef          string
	MeetingType       string           // "request", "cancel", "" for an ordinary mail
	MeetingResponse   string           // "accepted", "declined", "tentative", "unknown", "" for an ordinary mail
	Read              *bool            // optional source read flag; nil when the source does not report it
	EditedAt          string           // when the source reports an edit instant, empty when unknown
	Reactions         []SourceReaction // nil when reactions were not read; empty non-nil slice when cleared
	MailFacts         *SourceMailFacts // the typed header fields, nil outside mail
}

// EventSnapshot captures the previous timing and response state of a known event (for moved-series detection).
type EventSnapshot struct {
	Start       string
	End         string
	Cancelled   bool
	OwnerAnswer string
}

// SourceAttendee is a participant of an event. Role is `requis`, `facultatif` or `ressource`.
type SourceAttendee struct {
	Name   string
	Mail   string
	Answer string
	Role   string
}

// SourceEvent is one calendar event. A whole-day event keeps its bounds, converted to UTC.
type SourceEvent struct {
	Ref               string
	ICalUID           string
	SeriesRef         string // the series of an occurrence
	Type              string
	Subject           string
	Start             string
	End               string
	AllDay            bool
	OrganizerName     string
	OrganizerMail     string
	OwnerOrganizes    bool
	OwnerAnswer       string // none, organizer, tentativelyAccepted, accepted, declined, notResponded
	ShownAs           string
	Online            bool
	Cancelled         bool
	ModifiedAt        string
	Signature         string
	CalendarSignature string
	AgendaID          string
	AgendaName        string
	Attendees         []SourceAttendee
	Change            string         // EventNew, EventModified, EventUnchanged
	Reread            bool           // true when re-read by id after vanishing from a full calendar window
	Previous          *EventSnapshot // previous timing/response of a moved series before re-ingest
}

// SourceReaction is one reaction, always an emoji.
type SourceReaction struct {
	Reaction  string
	AccountID string
	Name      string
	At        string
	FromOwner bool
}

// SourceReactions is every reaction of one message, read again: an empty Reactions slice says they
// were taken away. When a chat is re-read and yields zero messages, the adapter must still emit an
// entry with ChannelRef set and an empty MessageRef so the chat's reaction reread cursor advances.
type SourceReactions struct {
	ChannelRef string
	MessageRef string
	Reactions  []SourceReaction
}

// SourceReadState says whether the owner read a conversation (or a specific message) on their own device.
type SourceReadState struct {
	ChannelRef     string
	Unread         bool
	LastMessageRef string
	MessageRef     string // when set with Read != nil, updates message-level read state instead of channel-level
	Read           *bool
}

// CursorFloorKey is the entry of the "chats" cursor section that is no conversation: where the margin of late messages
// stops, for a connector with one cursor for its whole inbox.
const CursorFloorKey = "@plancher"

// ConnectorCursors is where the next pass starts, by section. The store keeps the JSON of a section as it is and no
// rule reads it, but it keeps only the sections the pass owns (CursorSectionsForPass): a key outside that list is
// dropped silently. A chat connector keeps its cursor under "chats", keyed by conversation reference, which is also
// what the rollback of a conversation that failed to be stored restores.
type ConnectorCursors map[string]json.RawMessage

// ConnectorRights is the state of the connection, told without a call and without a secret.
type ConnectorRights struct {
	Valid     bool
	ExpiresAt string
	Scopes    []string
	Problem   string // why it is not valid, "" when it is
}

// TimeSpan is [Start, End[, UTC ISO.
type TimeSpan struct {
	Start string
	End   string
}

// CollectScope is the part of the sources one pass reads.
type CollectScope string

// The scopes of a pass.
const (
	CollectAll          CollectScope = ""              // every source
	CollectNotes        CollectScope = "notes"         // the notes chats alone
	CollectChats        CollectScope = "teams"         // the chats, the team channels and the notes
	CollectWithoutTeams CollectScope = "without_teams" // the mails and the calendar
)

// CollectRequest is one reading pass. Now is the instant of the pass: an adapter reads no clock to decide a window. A
// zero limit is the default of the connector.
type CollectRequest struct {
	Cursors                ConnectorCursors
	Now                    string
	Scope                  CollectScope
	MailLimit              int
	CalendarDays           int
	Calendars              string   // the calendars to read, for a connector that declares CalendarFilter
	HotChats               []string // the chats to read again even when nothing seems to have moved
	NoteChats              []string
	ReactionChats          []string // the chats whose last reactions are read again
	WholeChats             bool
	TeamChannelDays        int
	TeamChannelIntervalMin int
	ForceTeamChannels      bool
}

// Collection is what one pass gives. A section that fails does not fail the pass: it is named in FailedSections, told
// in Warnings, and its cursor does not move. A window the pass could not read while its cursor moved past it is a Gap,
// recorded in the ledger, never only a warning.
type Collection struct {
	Channels             []SourceChannel
	Messages             []SourceMessage // sorted by ReceivedAt, those of the owner included
	Events               []SourceEvent
	RemovedEvents        []int64  // stored event row ids confirmed removed after reread
	RereadEvents         []string // event refs re-read by id during this pass
	Reactions            []SourceReactions
	IgnoredReactionChats []string // chat refs whose reactions were skipped and whose reread cursor still advances
	ReadStates           []SourceReadState
	Cursors              ConnectorCursors
	CalendarRead         *TimeSpan // the window whose whole calendar was read, nil when it was cut
	FirstPass            bool      // nothing was ever read: nothing of it wakes the agent
	InitialSections      []string
	FailedSections       []string
	Warnings             []string
	Gaps                 []CollectionGap
}

// ChatQuery is the last messages of a conversation, those after After when it is set. A zero Limit is the default.
type ChatQuery struct {
	Ref   string
	After string
	Limit int
}

// AttachmentQuery is one file of a message. ChannelRef, ChannelType and ParentRef say where the message is: an adapter
// picks its own way to the file from them.
type AttachmentQuery struct {
	MessageRef  string
	FileID      string
	ChannelRef  string
	ChannelType string
	ParentRef   string // the message a team channel reply answers
	MaxBytes    int64  // zero is the default of the connector
}

// AttachmentContent is a file in memory. The adapter writes nothing on disk: the caller checks the name, then stores it.
type AttachmentContent struct {
	Name    string
	Type    string
	Content []byte
	Mail    *SourceMessage // the mail an attached message holds, nil for an ordinary file
}
