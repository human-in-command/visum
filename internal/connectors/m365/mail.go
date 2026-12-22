// A mail of Graph as the rules read it (ported from the mail half of `assistant/connecteurs/m365/analyse.py`). Pure: no
// call is made here.

package m365

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// mailFields is what every read of a mail asks for. Graph returns `internetMessageHeaders` only when asked for.
const mailFields = "id,receivedDateTime,sentDateTime,subject,from,toRecipients,ccRecipients,bodyPreview,body," +
	"hasAttachments,conversationId,internetMessageId,isRead,inferenceClassification,isDraft,parentFolderId," +
	"sender,replyTo,bccRecipients,importance,isReadReceiptRequested,flag,internetMessageHeaders"

// The kinds of a meeting mail, and of an attachment, as Graph names them.
const (
	typePrefix          = "#microsoft.graph."
	typeMeetingMail     = typePrefix + "eventMessage"
	typeMeetingRequest  = typePrefix + "eventMessageRequest"
	typeMeetingResponse = typePrefix + "eventMessageResponse"
	typeMail            = typePrefix + "message"
	typeFile            = typePrefix + "fileAttachment"
	typeItem            = typePrefix + "itemAttachment"
	typeCloudFile       = typePrefix + "referenceAttachment"
)

// graphMail is a mail as Graph gives it. Its instants are kept as they are written, to compare them with the cursor.
type graphMail struct {
	Type               string           `json:"@odata.type"`
	ID                 string           `json:"id"`
	ReceivedAt         string           `json:"receivedDateTime"`
	SentAt             string           `json:"sentDateTime"`
	Subject            string           `json:"subject"`
	From               *graphRecipient  `json:"from"`
	To                 []graphRecipient `json:"toRecipients"`
	Cc                 []graphRecipient `json:"ccRecipients"`
	Preview            string           `json:"bodyPreview"`
	Body               *graphBody       `json:"body"`
	HasAttachments     bool             `json:"hasAttachments"`
	ConversationID     string           `json:"conversationId"`
	InternetMessageID  string           `json:"internetMessageId"`
	Class              string           `json:"inferenceClassification"`
	Draft              bool             `json:"isDraft"`
	FolderID           string           `json:"parentFolderId"`
	MeetingMessageType string           `json:"meetingMessageType"`
	ResponseType       string           `json:"responseType"`
	Sender             *graphRecipient  `json:"sender"`
	ReplyTo            []graphRecipient `json:"replyTo"`
	Bcc                []graphRecipient `json:"bccRecipients"`
	Importance         string           `json:"importance"`
	ReadReceipt        *bool            `json:"isReadReceiptRequested"`
	Flag               struct {
		Status string `json:"flagStatus"`
	} `json:"flag"`
	Headers []graphHeader `json:"internetMessageHeaders"`
}

type graphRecipient struct {
	Address struct {
		Name    string `json:"name"`
		Address string `json:"address"`
	} `json:"emailAddress"`
}

// graphAttachment is an attachment without its content.
type graphAttachment struct {
	Type        string `json:"@odata.type"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	Inline      bool   `json:"isInline"`
	ContentID   string `json:"contentId"`
}

func (a graphAttachment) file() core.SourceFile {
	return core.SourceFile{ID: a.ID, Name: a.Name, Type: a.ContentType, Size: max(a.Size, 0)}
}

// graphEventID names the event an invitation is about.
type graphEventID struct {
	ID      string `json:"id"`
	ICalUID string `json:"iCalUId"`
}

// mailDetails is what is read of a mail apart from it.
type mailDetails struct {
	attachments []graphAttachment
	listed      bool // the attachments were read: none is then an answer
	event       *graphEventID
}

// channelRef is the conversation of the mail, the mail itself when it has none.
func (m graphMail) channelRef() string { return cmp.Or(m.ConversationID, m.ID) }

// needsAttachments says whether the attachments have to be listed. `hasAttachments` does not count the inline ones: an
// image in the body asks for the list too.
func (m graphMail) needsAttachments() bool {
	return m.HasAttachments || m.Body != nil && pastedImage.MatchString(m.Body.Content)
}

// message is the normalized mail. mayBeOwner says that the address is enough to tell the owner: an address is easy to
// forge, so a collected mail is theirs only when it is also one of the sent items.
func (m graphMail) message(owner core.SourceAccount, mayBeOwner bool, details mailDetails) core.SourceMessage {
	var author core.SourcePerson
	if m.From != nil {
		author = core.SourcePerson{Name: m.From.Address.Name, Mail: strings.ToLower(m.From.Address.Address)}
	}
	files, images := []core.SourceFile{}, []core.SourceFile{}
	for _, attachment := range details.attachments {
		if !attachment.Inline {
			files = append(files, attachment.file())
		}
	}
	text := ""
	switch {
	case m.Body == nil:
		text = graphBody{ContentType: "text", Content: spaceRun.ReplaceAllString(m.Preview, " ")}.text()
	case details.listed && m.Body.isHTML():
		marked := *m.Body
		marked.Content, images = markPastedImages(m.Body.Content, details.attachments)
		text = marked.text()
	default:
		text = m.Body.text()
	}
	hasAttachments := m.HasAttachments
	if details.listed {
		hasAttachments = len(files)+len(images) > 0
	}
	facts := m.mailFacts()
	message := core.SourceMessage{MailFacts: &facts, ReplyToRef: facts.InReplyTo, ChannelRef: m.channelRef(), Ref: m.ID, ConversationRef: m.ConversationID,
		InternetMessageID: m.InternetMessageID, Author: author, FromOwner: mayBeOwner && isOwner(owner, author.Mail),
		ReceivedAt: utcISO(cmp.Or(m.ReceivedAt, m.SentAt)), Subject: m.Subject, Body: text,
		HasAttachments: hasAttachments, Attachments: files, Images: images, Recipients: m.recipients(),
		SourceClass: sourceClass(m.Class), MeetingType: m.meetingType(), MeetingResponse: m.meetingResponse()}
	if details.event != nil {
		message.ICalUID, message.EventRef = strings.TrimSpace(details.event.ICalUID), strings.TrimSpace(details.event.ID)
	}
	return message
}

func isOwner(owner core.SourceAccount, address string) bool {
	address = strings.ToLower(strings.TrimSpace(address))
	return address != "" && slices.Contains(owner.Addresses, address)
}

// recipients are the people of a mail, each once by role.
func (m graphMail) recipients() []core.SourceRecipient {
	recipients, seen := []core.SourceRecipient{}, map[core.SourceRecipient]bool{}
	for _, group := range []struct {
		role   string
		people []graphRecipient
	}{{"to", m.To}, {"cc", m.Cc}} {
		for _, person := range group.people {
			address := strings.ToLower(person.Address.Address)
			key := core.SourceRecipient{Role: group.role, Mail: cmp.Or(address, strings.ToLower(person.Address.Name))}
			if key.Mail == "" || seen[key] {
				continue
			}
			seen[key] = true
			recipients = append(recipients, core.SourceRecipient{Name: person.Address.Name, Mail: address, Role: group.role})
		}
	}
	return recipients
}

// meetingType tells an invitation ("request") or its cancellation ("cancel"). An answer is neither.
func (m graphMail) meetingType() string {
	kind := strings.ToLower(m.MeetingMessageType)
	canceled := kind == "meetingcancelled" //nolint:misspell // the value Graph gives
	switch {
	case m.Type != typeMeetingRequest && m.Type != typeMeetingMail:
		return ""
	case canceled:
		return "cancel"
	case m.Type == typeMeetingRequest || kind == "meetingrequest":
		return "request"
	}
	return ""
}

// meetingAnswers are the answers Graph names, in either of the two fields that can hold one.
var meetingAnswers = map[string]string{
	"accepted": "accepted", "meetingaccepted": "accepted", "declined": "declined", "meetingdeclined": "declined",
	"tentativelyaccepted": "tentative", "meetingtentativelyaccepted": "tentative",
	"meetingtenativelyaccepted": "tentative", // the value of the documentation, misspelled there
}

// meetingResponse is the answer to an invitation, "" for any other mail.
func (m graphMail) meetingResponse() string {
	if m.Type != typeMeetingResponse {
		return ""
	}
	for _, field := range []string{m.ResponseType, m.MeetingMessageType} {
		if told := meetingAnswers[strings.ToLower(field)]; told != "" {
			return told
		}
	}
	if told, known := core.MeetingAnswerFromSubject(m.Subject); known {
		return told
	}
	return "unknown"
}

// sourceClass is the tab of Outlook: focused or other. Anything else is not told.
func sourceClass(class string) string {
	switch strings.ToLower(strings.TrimSpace(class)) {
	case "focused":
		return core.SourceClassPrimary
	case "other":
		return core.SourceClassOther
	}
	return ""
}

// instant reads an instant of Graph with its fraction, to compare two of them: the epoch when it cannot be read.
func instant(text string) time.Time {
	read, err := core.ParseUTC(text)
	if err != nil {
		return time.Unix(0, 0).UTC()
	}
	return read
}

// utcISO is an instant of Graph as it is stored, "" when it cannot be read.
func utcISO(text string) string {
	read, err := core.ParseUTC(text)
	if err != nil {
		return ""
	}
	return core.ToUTCISO(read)
}
