// Nothing here grants an approval: the answer is a check status, and only ApprovalStatusVerified counts.

package core

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// In characters: the quote of an approval kept with it.
const approvalQuoteChars = 300

// Author is "" when unknown; the channel is in Channel or, when nil, in ThreadID.
type BridgeMessage struct {
	Channel   *string
	ThreadID  *string
	Author    string
	Text      string
	Content   string
	Body      string
	CreatedAt string
	ReplyTo   int64 // 0 when the bridge names none
}

func (m *BridgeMessage) Words() string {
	if m.Text != "" {
		return m.Text
	}
	if m.Content != "" {
		return m.Content
	}
	return m.Body
}

type ApprovalCheck struct {
	Status string
	Author string
	SaidAt string
	Quote  string
	Reason string
}

// A message of another channel is not found; a bridge answering for one channel may leave the channel out (as in Python).
// An expected author that is not configured verifies nobody.
func VerifyBridgeApproval(msg *BridgeMessage, expectedChannel, expectedAuthor string) ApprovalCheck {
	return VerifyBridgeApprovalStrict(msg, expectedChannel, expectedAuthor, false)
}

func VerifyBridgeApprovalStrict(msg *BridgeMessage, expectedChannel, expectedAuthor string,
	requireChannel bool) ApprovalCheck {
	if msg == nil {
		return ApprovalCheck{Status: ApprovalStatusNotFound}
	}
	channel := msg.Channel
	if channel == nil {
		channel = msg.ThreadID
	}
	if channel == nil && requireChannel {
		return ApprovalCheck{Status: ApprovalStatusNotFound}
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

type ApprovalReference struct {
	Notes   bool
	NotesID string
	Thread  int64
	Message int64
}

var (
	approvalThreadPattern = ignoreCase(`(?:fil|thread|channel)[` + guardSpaceSet + `]*#?[` + guardSpaceSet + `]*(\d+)[` + guardSpaceSet +
		`]*[,;:]?[` + guardSpaceSet + `]*(?:msgs?|message)[` + guardSpaceSet + `]*#?[` + guardSpaceSet + `]*(\d+)`)
	approvalShortPattern = regexp.MustCompile(`^[` + guardSpaceSet + `]*(\d+)[` + guardSpaceSet + `]*/[` + guardSpaceSet + `]*(\d+)[` + guardSpaceSet + `]*$`)
	approvalNotesPattern = ignoreCase(`notes[` + guardSpaceSet + `]*#?[` + guardSpaceSet + `]*(\d+)`)
)

// A digit of another script is no reference: cut short, its number would name another message.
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

const (
	notesAuthorOwner     = "titulaire" //nolint:misspell // stored sender shared with Python
	notesAuthorAssistant = "assistant"
)

var plainLetterI = strings.NewReplacer("\u0130", "i", "\u0131", "i")

// Every letter i counts as one, as in Python: a nearly right mark is still no word of the owner.
func startsWithAssistantMark(text string) bool {
	icon, word, _ := strings.Cut(DefaultMarkText, " ")
	rest, found := strings.CutPrefix(strings.TrimLeftFunc(text, searchSpace), icon)
	if !found {
		return false
	}
	rest = plainLetterI.Replace(strings.TrimLeftFunc(rest, searchSpace))
	return strings.HasPrefix(foldCase(searchRunesPrefix(rest, utf8.RuneCountInString(word))), foldCase(word))
}

// The provider signs every notes message with the owner's name: only the mark or the application's own send makes it the assistant.
func NotesAuthor(text string, sentByApplication bool) string {
	if sentByApplication || startsWithAssistantMark(text) {
		return notesAuthorAssistant
	}
	return notesAuthorOwner
}

type NotesMessage struct {
	ChannelType       string
	FromOwner         bool
	Text              string
	ReceivedAt        string
	SentByApplication bool
}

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
