// A chat and its messages as the rules read them (ported from the chat half of `assistant/connecteurs/m365/analyse.py`).
// The messages of a team channel have the same shape. Pure: no call is made here.

package m365

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// chatFields is what a read of the messages of a chat asks for (`CHAMPS_MESSAGE_CHAT`).
// `lastModifiedDateTime` is asked on purpose: it moves on any modification, reactions included, and that is what the
// cursors compare against so a message whose reactions changed is read again. `lastEditedDateTime` is the edit signal
// alone — it is null until the message is edited — and that is how edits reach `SourceMessage.EditedAt`.
const chatFields = "id,createdDateTime,lastModifiedDateTime,lastEditedDateTime,from,body,messageType,subject,replyToId,attachments,deletedDateTime,mentions,reactions"

const (
	notesPrefix = "48:notes"
	notesTitle  = "Chat de notes du titulaire" //nolint:misspell // stored title, shared with Python
)

// reactionEmojis are the reactions Graph used to name. It takes and gives an emoji today.
var reactionEmojis = map[string]string{"like": "\U0001F44D", "heart": "\u2764\uFE0F", "laugh": "\U0001F606",
	"surprised": "\U0001F62E", "sad": "\U0001F622", "angry": "\U0001F620"}

// hostedImage is an image pasted in a message of Teams: the address of its content holds its id.
var hostedImage = regexp.MustCompile(`(?is)<img\b[^>]*?\ssrc\s*=\s*["'][^"']*?/hostedContents/([^"']+?)/\$value["'][^>]*>`)

type graphChat struct {
	ID      string            `json:"id"`
	Topic   string            `json:"topic"`
	Type    string            `json:"chatType"`
	Members []graphMember     `json:"members"`
	Last    *graphChatMessage `json:"lastMessagePreview"`
}

type graphMember struct {
	Name      string `json:"displayName"`
	Mail      string `json:"email"`
	AccountID string `json:"userId"`
	TenantID  string `json:"tenantId"`
}

type graphIdentity struct {
	ID   string `json:"id"`
	Name string `json:"displayName"`
}

// graphChatMessage is a message as Graph gives it, or the preview of the last one of a chat, which has neither its
// mentions nor its reactions: nil then.
type graphChatMessage struct {
	ID         string `json:"id"`
	CreatedAt  string `json:"createdDateTime"`
	ModifiedAt string `json:"lastModifiedDateTime"`
	EditedAt   string `json:"lastEditedDateTime"`
	DeletedAt  string `json:"deletedDateTime"`
	Deleted    bool   `json:"isDeleted"`
	Type       string `json:"messageType"`
	Subject    string `json:"subject"`
	ReplyToID  string `json:"replyToId"`
	From       struct {
		User        graphIdentity `json:"user"`
		Application graphIdentity `json:"application"`
	} `json:"from"`
	Body        *graphBody            `json:"body"`
	Attachments []graphChatAttachment `json:"attachments"`
	Mentions    []struct {
		Mentioned struct {
			User graphIdentity `json:"user"`
		} `json:"mentioned"`
	} `json:"mentions"`
	Reactions []graphReaction `json:"reactions"`
}

type graphChatAttachment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	ContentURL  string `json:"contentUrl"`
}

type graphReaction struct {
	Type      string `json:"reactionType"`
	CreatedAt string `json:"createdDateTime"`
	User      struct {
		User graphIdentity `json:"user"`
	} `json:"user"`
}

// written says that a person or an application wrote the message, and that it is still there: Teams also puts in a chat
// the arrivals, the calls and the meetings.
func (m graphChatMessage) written() bool {
	return (m.Type == "" || m.Type == "message") && m.DeletedAt == "" && !m.Deleted
}

// message is the normalized message. parentRef is the message a reply of a team channel was read under.
func (m graphChatMessage) message(owner core.SourceAccount, channelRef, parentRef string) core.SourceMessage {
	text, images := m.Body.chatText()
	files := []core.SourceFile{}
	for _, attachment := range m.Attachments {
		if attachment.Name != "" && attachment.ContentType != "messageReference" {
			files = append(files, core.SourceFile{ID: attachment.ID, Name: attachment.Name, Type: attachment.ContentType})
		}
	}
	message := core.SourceMessage{ChannelRef: channelRef, Ref: m.ID, ReplyToRef: cmp.Or(m.ReplyToID, parentRef),
		Author:    core.SourcePerson{Name: cmp.Or(m.From.User.Name, m.From.Application.Name), AccountID: m.From.User.ID},
		FromOwner: isOwnerAccount(owner, m.From.User.ID), ReceivedAt: utcISO(m.CreatedAt), Subject: m.Subject, Body: text,
		HasAttachments: len(files)+len(images) > 0, Attachments: files, Images: images}
	if m.From.User.ID == "" {
		message.AuthorAppID = m.From.Application.ID
	}
	if editedSince(m) {
		message.EditedAt = utcISO(m.EditedAt)
	}
	if m.Mentions != nil && owner.AccountID != "" {
		named := false
		for _, mention := range m.Mentions {
			named = named || mention.Mentioned.User.ID == owner.AccountID
		}
		message.MentionsOwner = &named
	}
	if m.Reactions != nil {
		message.Reactions = m.reactions(owner)
	}
	return message
}

// reactions are those of an identified person, never nil.
func (m graphChatMessage) reactions(owner core.SourceAccount) []core.SourceReaction {
	out := []core.SourceReaction{}
	for _, reaction := range m.Reactions {
		person, kind := reaction.User.User, strings.TrimSpace(reaction.Type)
		if person.ID == "" || kind == "" {
			continue
		}
		out = append(out, core.SourceReaction{Reaction: cmp.Or(reactionEmojis[strings.ToLower(kind)], kind),
			AccountID: person.ID, Name: person.Name, At: utcISO(reaction.CreatedAt), FromOwner: isOwnerAccount(owner, person.ID)})
	}
	return out
}

func isOwnerAccount(owner core.SourceAccount, accountID string) bool {
	return accountID != "" && accountID == owner.AccountID
}

// chatText is the text of the body, and its pasted images, each one marked "[image N]" in it.
func (b *graphBody) chatText() (string, []core.SourceFile) {
	if b == nil {
		return "", []core.SourceFile{}
	}
	if !b.isHTML() {
		return b.text(), []core.SourceFile{}
	}
	marked, images := *b, []core.SourceFile{}
	marked.Content = hostedImage.ReplaceAllStringFunc(b.Content, func(tag string) string {
		id := hostedImage.FindStringSubmatch(tag)[1]
		at := slices.IndexFunc(images, func(image core.SourceFile) bool { return image.ID == id })
		if at < 0 {
			at = len(images)
			images = append(images, core.SourceFile{ID: id, Name: fmt.Sprintf("image-%d", at+1)})
		}
		return fmt.Sprintf(" [image %d] ", at+1)
	})
	return marked.text(), images
}

// channel is the normalized chat: without a topic, its title is the other members, three at most.
func (c graphChat) channel(owner core.SourceAccount) core.SourceChannel {
	channel := core.SourceChannel{Ref: c.ID, Type: core.ChannelTypeGroupChat, Title: c.Topic, Members: people(c.Members, owner)}
	switch {
	case strings.HasPrefix(c.ID, notesPrefix):
		channel.Type = core.ChannelNotes
	case c.Type == "oneOnOne":
		channel.Type = core.ChannelTypeChat1a1
	}
	if channel.Title == "" {
		others := []string{}
		for _, person := range channel.Members {
			name := cmp.Or(person.Name, person.Mail)
			if name != "" && len(others) < 3 && !isOwnerAccount(owner, person.AccountID) && !isOwner(owner, person.Mail) {
				others = append(others, name)
			}
		}
		channel.Title = strings.Join(others, " & ")
	}
	return channel
}

// people are the members of a chat. The address of one of another organization is not certain: the organization of the
// owner is the one of their own account among these members.
func people(members []graphMember, owner core.SourceAccount) []core.SourcePerson {
	organization, out := "", []core.SourcePerson{}
	if at := slices.IndexFunc(members, func(m graphMember) bool { return isOwnerAccount(owner, m.AccountID) }); at >= 0 {
		organization = members[at].TenantID
	}
	for _, member := range members {
		out = append(out, core.SourcePerson{Name: member.Name, Mail: member.Mail, AccountID: member.AccountID,
			MailUncertain: member.Mail != "" && organization != "" && member.TenantID != "" && member.TenantID != organization})
	}
	return out
}

// notesChannel is the chat the owner keeps for their notes. Graph does not list it, and it has no member to read.
func notesChannel(ref string) core.SourceChannel {
	return core.SourceChannel{Ref: ref, Type: core.ChannelNotes, Title: notesTitle, Members: []core.SourcePerson{}}
}
