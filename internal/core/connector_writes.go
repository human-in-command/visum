// What a write port is given and what it gives back (ported from the write functions of the adapters under
// `assistant/connecteurs/`). These values are executed as they are: every choice in them, recipients and text first, was
// made and sealed before the port is called.

package core

// OutgoingFile is a file with its content. A content id makes it an image of the body.
type OutgoingFile struct {
	Name      string
	Type      string
	ContentID string
	Content   []byte
}

// ChatMessageWrite is one message in a conversation that exists.
type ChatMessageWrite struct {
	ChatRef string
	Body    string
	HTML    bool // Body is ready HTML; plain text otherwise
	Images  []OutgoingFile
}

// OwnerMailWrite is a plain text mail to the owner alone.
type OwnerMailWrite struct {
	Subject string
	Text    string
}

// NewChatWrite is the first message of a conversation: one recipient for a chat of two, several for a group. ChatRef is
// the conversation a previous attempt left without a message, "" to open one.
type NewChatWrite struct {
	TargetRef  string // the reference the pre-flight was opened for, as the conversation has none yet
	Recipients []ChatTarget
	Topic      string
	ChatRef    string
	Body       string
	HTML       bool
	Images     []OutgoingFile
}

// ReactionWrite sets a reaction on a message, or takes it away.
type ReactionWrite struct {
	ChatRef    string
	MessageRef string
	Reaction   string
	Remove     bool
}

// MailWrite is one outgoing mail. Operation is one of MailOperations, OriginalRef the mail it answers or forwards.
// Recipients are the exact ones: nothing is taken from the original. OriginalFiles are the files a forward must carry.
type MailWrite struct {
	Operation     string
	OriginalRef   string
	Recipients    MailRecipients
	Subject       string
	HTMLBody      string
	Files         []OutgoingFile
	OriginalFiles []SourceFile
	DraftOnly     bool     // leave the checked draft, send nothing
	Forbidden     []string // the owner's blocklist, checked again by the port
}

// WriteReceipt is the proof of a write. MessageRef is "" when the provider gives none.
type WriteReceipt struct {
	Status       int // the HTTP status, 0 for another protocol
	MessageRef   string
	HostedImages *int // the images read again in the posted message, nil when they were not
}

// NewChatReceipt is the proof of a first message, and the conversation it opened.
type NewChatReceipt struct {
	WriteReceipt
	ChatRef string
	Created bool
	Members []SourcePerson
}

// MailReceipt is the proof of a mail, and the draft as it was read again before it left.
type MailReceipt struct {
	WriteReceipt
	DraftRef          string
	Verified          MailContent
	RefusedRecipients []string
}

// CalendarReceipt is the proof of a calendar write. Event is the one created, when the provider gives it back.
type CalendarReceipt struct {
	WriteReceipt
	EventRef    string
	MeetingLink string
	Event       *SourceEvent
}
