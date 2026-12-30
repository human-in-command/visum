// Pure AT Protocol chat.bsky.convo payload parsing and reference validation.
package bluesky

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

const (
	messageViewType        = "chat.bsky.convo.defs#messageView"
	deletedMessageViewType = "chat.bsky.convo.defs#deletedMessageView"
	systemMessageViewType  = "chat.bsky.convo.defs#systemMessageView"
	groupConvoKindType     = "chat.bsky.convo.defs#groupConvo"
	logCreateMessageType   = "chat.bsky.convo.defs#logCreateMessage"
)

type atProfile struct {
	DID         string `json:"did"`
	Handle      string `json:"handle"`
	DisplayName string `json:"displayName"`
}

type atConvoKind struct {
	Type string `json:"$type"`
	Name string `json:"name"`
}

type atConvo struct {
	ID          string         `json:"id"`
	Rev         string         `json:"rev"`
	Members     []atProfile    `json:"members"`
	Kind        *atConvoKind   `json:"kind"`
	LastMessage *atMessageView `json:"lastMessage"`
}

type atMessageSender struct {
	DID string `json:"did"`
}

type atReplyRef struct {
	Type string `json:"$type"`
	ID   string `json:"id"`
}

type atMessageView struct {
	Type    string          `json:"$type"`
	ID      string          `json:"id"`
	Rev     string          `json:"rev"`
	Text    string          `json:"text"`
	SentAt  string          `json:"sentAt"`
	Sender  atMessageSender `json:"sender"`
	ReplyTo *atReplyRef     `json:"replyTo"`
}

type atLogEntry struct {
	Type            string         `json:"$type"`
	Rev             string         `json:"rev"`
	ConvoID         string         `json:"convoId"`
	Message         *atMessageView `json:"message"`
	RelatedProfiles []atProfile    `json:"relatedProfiles"`
}

func isValidID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func isValidDID(did string) bool {
	if len(did) < 5 || len(did) > 256 || !strings.HasPrefix(did, "did:") || strings.Contains(did, "..") {
		return false
	}
	for i := 0; i < len(did); i++ {
		c := did[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != ':' && c != '.' && c != '_' && c != '%' && c != '-' {
			return false
		}
	}
	return true
}

func chatRef(convoID string) string {
	return RefPrefix + ":" + convoID
}

func messageRef(convoID, msgID string) string {
	return RefPrefix + ":" + convoID + ":" + msgID
}

func userRef(did string) string {
	return RefPrefix + ":" + did
}

func parseChatRef(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	id, hasPrefix := strings.CutPrefix(trimmed, RefPrefix+":")
	if !hasPrefix || !isValidID(id) {
		return "", false
	}
	return id, true
}

func parseSendTarget(raw string) (convoID, replyToID string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	rest, hasPrefix := strings.CutPrefix(trimmed, RefPrefix+":")
	if !hasPrefix {
		return "", "", false
	}
	convo, reply, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		if !isValidID(convo) {
			return "", "", false
		}
		return convo, "", true
	}
	if !isValidID(convo) || !isValidID(reply) {
		return "", "", false
	}
	return convo, reply, true
}

func profileDisplayName(p atProfile) string {
	return cmp.Or(strings.TrimSpace(p.DisplayName), strings.TrimSpace(p.Handle), strings.TrimSpace(p.DID))
}

func profileToPerson(p atProfile) core.SourcePerson {
	return core.SourcePerson{
		Name:        profileDisplayName(p),
		MessagingID: userRef(strings.TrimSpace(p.DID)),
	}
}

func convoChannelType(convo atConvo) string {
	if convo.Kind != nil && strings.TrimSpace(convo.Kind.Type) == groupConvoKindType {
		return core.ChannelTypeGroupChat
	}
	if convo.Kind == nil && len(convo.Members) > 2 {
		return core.ChannelTypeGroupChat
	}
	return core.ChannelTypeChat1a1
}

func convoMembers(convo atConvo) []core.SourcePerson {
	members := make([]core.SourcePerson, 0, len(convo.Members))
	for _, m := range convo.Members {
		if isValidDID(strings.TrimSpace(m.DID)) {
			members = append(members, profileToPerson(m))
		}
	}
	return wire.MergePeople(members)
}

func directConvoTitle(convo atConvo, ownerDID string) string {
	for _, m := range convo.Members {
		did := strings.TrimSpace(m.DID)
		if !isValidDID(did) || did == ownerDID {
			continue
		}
		if name := strings.TrimSpace(m.DisplayName); name != "" {
			return name
		}
		if handle := strings.TrimSpace(m.Handle); handle != "" {
			return "@" + handle
		}
		return did
	}
	return strings.TrimSpace(convo.ID)
}

func groupConvoTitle(convo atConvo, ownerDID string) string {
	if convo.Kind != nil && strings.TrimSpace(convo.Kind.Name) != "" {
		return strings.TrimSpace(convo.Kind.Name)
	}
	var names []string
	for _, m := range convo.Members {
		did := strings.TrimSpace(m.DID)
		if !isValidDID(did) || did == ownerDID {
			continue
		}
		names = append(names, profileDisplayName(m))
	}
	if len(names) > 0 {
		return strings.Join(names, ", ")
	}
	return strings.TrimSpace(convo.ID)
}

func parseConvo(convo atConvo, ownerDID string) (core.SourceChannel, bool) {
	id := strings.TrimSpace(convo.ID)
	if !isValidID(id) {
		return core.SourceChannel{}, false
	}
	chType := convoChannelType(convo)
	title := directConvoTitle(convo, ownerDID)
	if chType == core.ChannelTypeGroupChat {
		title = groupConvoTitle(convo, ownerDID)
	}
	return core.SourceChannel{
		Ref:     chatRef(id),
		Type:    chType,
		Title:   title,
		Members: convoMembers(convo),
	}, true
}

func parseMessage(
	msg atMessageView, convoID, ownerDID string, lookupProfile func(string) (atProfile, bool),
) (core.SourceMessage, bool) {
	kind := strings.TrimSpace(msg.Type)
	if kind != "" && kind != messageViewType {
		return core.SourceMessage{}, false
	}
	msgID := strings.TrimSpace(msg.ID)
	if !isValidID(convoID) || !isValidID(msgID) {
		return core.SourceMessage{}, false
	}
	receivedAt := normalizeUTCInstant(msg.SentAt)
	if receivedAt == "" {
		return core.SourceMessage{}, false
	}

	senderDID := strings.TrimSpace(msg.Sender.DID)
	fromOwner := ownerDID != "" && senderDID != "" && senderDID == ownerDID
	var author core.SourcePerson
	if isValidDID(senderDID) {
		if lookupProfile != nil {
			if p, ok := lookupProfile(senderDID); ok {
				author = profileToPerson(p)
			} else {
				author = core.SourcePerson{MessagingID: userRef(senderDID)}
			}
		} else {
			author = core.SourcePerson{MessagingID: userRef(senderDID)}
		}
	}

	replyTo := ""
	if msg.ReplyTo != nil {
		replyKind := strings.TrimSpace(msg.ReplyTo.Type)
		replyID := strings.TrimSpace(msg.ReplyTo.ID)
		if (replyKind == "" || replyKind == messageViewType) && isValidID(replyID) {
			replyTo = messageRef(convoID, replyID)
		}
	}

	return core.SourceMessage{
		ChannelRef: chatRef(convoID),
		Ref:        messageRef(convoID, msgID),
		ReplyToRef: replyTo,
		Author:     author,
		FromOwner:  fromOwner,
		ReceivedAt: receivedAt,
		Body:       wire.TruncateRunes(msg.Text, core.SourceBodyMaxRunes),
	}, true
}

func normalizeUTCInstant(raw string) string {
	t, err := parseInstant(raw)
	if err != nil {
		return ""
	}
	return core.ToUTCISO(t.UTC())
}

func parseInstant(raw string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
}

func chronological(raw []atMessageView) []atMessageView {
	sorted := slices.Clone(raw)
	slices.SortStableFunc(sorted, func(a, b atMessageView) int {
		at, _ := parseInstant(a.SentAt)
		bt, _ := parseInstant(b.SentAt)
		return cmp.Or(at.Compare(bt), strings.Compare(a.ID, b.ID))
	})
	return sorted
}
