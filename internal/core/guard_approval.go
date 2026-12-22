// The owner's word as evidence (ported from the approval part of `assistant/noyau/regles.py`): how an approval
// reference is read, and whether the message it names really comes from the owner, in the right place. Pure: the
// message was read by the caller, on the control channel or in the owner's notes chat. Nothing here grants an
// approval: the answer is a check status, and only ApprovalStatusVerified counts as one.

package core

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// approvalQuoteChars bounds the quote of an approval that is kept with it.
const approvalQuoteChars = 300

// BridgeMessage is a message as the bridge of the control channel gives it back. The channel is in Channel or, when
// that is nil, in ThreadID; the text is the first of Text, Content and Body that is not empty. Author is the handle
// of who wrote it, "" when unknown.
type BridgeMessage struct {
	Channel   *string
	ThreadID  *string
	Author    string
	Text      string
	Content   string
	Body      string
	CreatedAt string
	ReplyTo   int64 // the message of the thread this one answers, 0 when the bridge names none
}

// Words is the text of the message: `text`, else `content`, else `body`.
func (m *BridgeMessage) Words() string {
	if m.Text != "" {
		return m.Text
	}
	if m.Content != "" {
		return m.Content
	}
	return m.Body
}

// ApprovalCheck is what the reading of an approval established: its check status (one of ApprovalCheckStatuses), who
// wrote it, when, the beginning of the text, and why it does not count when it does not.
type ApprovalCheck struct {
	Status string
	Author string
	SaidAt string
	Quote  string
	Reason string
}

// VerifyBridgeApproval checks a message of the control channel (`verifier_parole`): it exists, in the expected
// channel, written by the expected author. A message of another channel is not found; a bridge that answers for one
// channel only may leave the channel out, as in Python. An expected author that is not configured verifies nobody.
func VerifyBridgeApproval(msg *BridgeMessage, expectedChannel, expectedAuthor string) ApprovalCheck {
	if msg == nil {
		return ApprovalCheck{Status: ApprovalStatusNotFound}
	}
	channel := msg.Channel
	if channel == nil {
		channel = msg.ThreadID
	}
	if channel != nil && strings.TrimFunc(*channel, searchSpace) != strings.TrimFunc(expectedChannel, searchSpace) {
		return ApprovalCheck{Status: ApprovalStatusNotFound}
	}
	text := msg.Words()
	status := ApprovalStatusWrongAuthor
	if wanted := foldKey(expectedAuthor); wanted != "" && foldKey(msg.Author) == wanted {
		status = ApprovalStatusVerified
	}
	return ApprovalCheck{Status: status, Author: msg.Author, SaidAt: msg.CreatedAt,
		Quote: searchRunesPrefix(text, approvalQuoteChars)}
}

// ApprovalReference is where an approval was given: a message of a thread of the control channel, or a message of the
// owner's notes chat (its external id, or its row id).
type ApprovalReference struct {
	Notes   bool
	NotesID string
	Thread  int64
	Message int64
}

// The spellings of a reference. The words of the pattern are French and English: both are typed.
var (
	approvalThreadPattern = ignoreCase(`(?:fil|thread|channel)[` + guardSpaceSet + `]*#?[` + guardSpaceSet + `]*(\d+)[` + guardSpaceSet +
		`]*[,;:]?[` + guardSpaceSet + `]*(?:msgs?|message)[` + guardSpaceSet + `]*#?[` + guardSpaceSet + `]*(\d+)`)
	approvalShortPattern = regexp.MustCompile(`^[` + guardSpaceSet + `]*(\d+)[` + guardSpaceSet + `]*/[` + guardSpaceSet + `]*(\d+)[` + guardSpaceSet + `]*$`)
	approvalNotesPattern = ignoreCase(`notes[` + guardSpaceSet + `]*#?[` + guardSpaceSet + `]*(\d+)`)
)

// ParseApprovalReference reads a reference (`analyser_reference_parole`): a thread and a message anywhere in the text,
// the short form of the two numbers alone, or a message of the notes chat. False when the text names none: a free
// text is no reference. Neither is a text with a digit of another script: Python reads it as part of the number, and a
// number cut short would name another message.
func ParseApprovalReference(text string) (ApprovalReference, bool) {
	if strings.IndexFunc(text, func(r rune) bool { return r >= utf8.RuneSelf && unicode.IsDigit(r) }) >= 0 {
		return ApprovalReference{}, false
	}
	var numbers []string
	named := findAccepted(approvalThreadPattern, text, func(g []int) bool { return !wordRuneBefore(text, g[0]) })
	if len(named) > 0 {
		g := named[0]
		numbers = []string{text[g[2]:g[3]], text[g[4]:g[5]]}
	} else if short := approvalShortPattern.FindStringSubmatch(text); short != nil {
		numbers = short[1:]
	}
	if numbers != nil {
		thread, threadErr := strconv.ParseInt(numbers[0], 10, 64)
		message, messageErr := strconv.ParseInt(numbers[1], 10, 64)
		if threadErr != nil || messageErr != nil {
			return ApprovalReference{}, false
		}
		return ApprovalReference{Thread: thread, Message: message}, true
	}
	notes := findAccepted(approvalNotesPattern, text, func(g []int) bool {
		return !wordRuneBefore(text, g[0]) && !wordRuneAfter(text, g[1])
	})
	if len(notes) == 0 {
		return ApprovalReference{}, false
	}
	return ApprovalReference{Notes: true, NotesID: text[notes[0][2]:notes[0][3]]}, true
}

// The two voices of the notes chat, as stored senders.
const (
	notesAuthorOwner     = "titulaire" //nolint:misspell // stored sender shared with Python
	notesAuthorAssistant = "assistant"
)

// plainLetterI writes the capital i with a dot and the small one without as a plain i.
var plainLetterI = strings.NewReplacer("\u0130", "i", "\u0131", "i")

// startsWithAssistantMark reports whether a text starts with the default signature mark, its blanks and its case
// aside. Every letter i counts as one, as in Python: a mark that is nearly right is still no word of the owner.
func startsWithAssistantMark(text string) bool {
	icon, word, _ := strings.Cut(DefaultMarkText, " ")
	rest, found := strings.CutPrefix(strings.TrimLeftFunc(text, searchSpace), icon)
	if !found {
		return false
	}
	rest = plainLetterI.Replace(strings.TrimLeftFunc(rest, searchSpace))
	return strings.HasPrefix(foldCase(searchRunesPrefix(rest, utf8.RuneCountInString(word))), foldCase(word))
}

// NotesAuthor says who speaks in the owner's notes chat (`auteur_message_notes`), where the provider signs everything
// with the owner's name: the assistant when the text starts with the default mark, or when the application sent it
// itself, the owner otherwise.
func NotesAuthor(text string, sentByApplication bool) string {
	if sentByApplication || startsWithAssistantMark(text) {
		return notesAuthorAssistant
	}
	return notesAuthorOwner
}

// NotesMessage is a stored message as the notes check reads it.
type NotesMessage struct {
	ChannelType       string
	FromOwner         bool
	Text              string
	ReceivedAt        string
	SentByApplication bool
}

// VerifyNotesApproval checks an approval given in the owner's notes chat (`verifier_parole_notes`): the message
// exists, in a channel of the notes type, from the owner, without the mark of the assistant, and the application did
// not send it.
func VerifyNotesApproval(msg *NotesMessage, tr *Translator) ApprovalCheck {
	if msg == nil {
		return ApprovalCheck{Status: ApprovalStatusNotFound, Reason: tr.T("msg.regles.notes_no_such_message")}
	}
	check := ApprovalCheck{Status: ApprovalStatusWrongAuthor, SaidAt: msg.ReceivedAt,
		Quote: searchRunesPrefix(msg.Text, approvalQuoteChars)}
	switch {
	case msg.ChannelType != ChannelNotes:
		check.Reason = tr.T("msg.regles.notes_not_in_notes_chat")
	case !msg.FromOwner:
		check.Reason = tr.T("msg.regles.notes_not_from_owner")
	case NotesAuthor(msg.Text, msg.SentByApplication) != notesAuthorOwner:
		check.Reason = tr.T("msg.regles.notes_marked_or_sent_by_app")
	default:
		check.Status = ApprovalStatusVerified
	}
	return check
}
