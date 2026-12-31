// Values are executed as they are: every choice in them was made and sealed before the port is called.

package core

type OutgoingFile struct {
	Name      string
	Type      string
	ContentID string
	Content   []byte
}

type ChatMessageWrite struct {
	ChatRef string
	Body    string
	HTML    bool
	Images  []OutgoingFile
}

type OwnerMailWrite struct {
	Subject string
	Text    string
}

// ChatRef: a conversation a previous attempt left without a message; "" to open one.
type NewChatWrite struct {
	TargetRef  string // as the conversation has none yet
	Recipients []ChatTarget
	Topic      string
	ChatRef    string
	Body       string
	HTML       bool
	Images     []OutgoingFile
}

type ReactionWrite struct {
	ChatRef    string
	MessageRef string
	Reaction   string
	Remove     bool
}

// Recipients are the exact ones: nothing is taken from the original.
type MailWrite struct {
	Operation     string
	OriginalRef   string
	Recipients    MailRecipients
	Subject       string
	HTMLBody      string
	Files         []OutgoingFile
	OriginalFiles []SourceFile
	DraftOnly     bool
	Forbidden     []string // the owner's blocklist, checked again by the port
}

// MessageRef is "" when the provider gives none.
type WriteReceipt struct {
	Status       int // the HTTP status, 0 for another protocol
	MessageRef   string
	HostedImages *int // the images read again in the posted message, nil when they were not
}

type NewChatReceipt struct {
	WriteReceipt
	ChatRef string
	Created bool
	Members []SourcePerson
}

type MailReceipt struct {
	WriteReceipt
	DraftRef          string
	InternetMessageID string
	Verified          MailContent
	RefusedRecipients []string
	Warnings          []string
}

type CalendarReceipt struct {
	WriteReceipt
	EventRef    string
	MeetingLink string
	Event       *SourceEvent
}
