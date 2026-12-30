// Pure JMAP RFC 8621 email normalization and reference parsing (no network, no clock).
package jmap

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/wire"
	"github.com/human-in-command/visum/internal/core"
)

type jmapAddress struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type jmapBodyPart struct {
	PartID      string `json:"partId"`
	BlobID      string `json:"blobId"`
	Size        int64  `json:"size"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Disposition string `json:"disposition"`
}

type jmapBodyValue struct {
	Value       string `json:"value"`
	IsTruncated bool   `json:"isTruncated"`
}

type jmapEmail struct {
	ID          string                   `json:"id"`
	BlobID      string                   `json:"blobId"`
	ThreadID    string                   `json:"threadId"`
	MailboxIDs  map[string]bool          `json:"mailboxIds"`
	Keywords    map[string]bool          `json:"keywords"`
	Size        int64                    `json:"size"`
	ReceivedAt  string                   `json:"receivedAt"`
	MessageID   []string                 `json:"messageId"`
	InReplyTo   []string                 `json:"inReplyTo"`
	References  []string                 `json:"references"`
	Sender      []jmapAddress            `json:"sender"`
	From        []jmapAddress            `json:"from"`
	To          []jmapAddress            `json:"to"`
	Cc          []jmapAddress            `json:"cc"`
	Bcc         []jmapAddress            `json:"bcc"`
	ReplyTo     []jmapAddress            `json:"replyTo"`
	Subject     string                   `json:"subject"`
	Preview     string                   `json:"preview"`
	TextBody    []jmapBodyPart           `json:"textBody"`
	HTMLBody    []jmapBodyPart           `json:"htmlBody"`
	BodyValues  map[string]jmapBodyValue `json:"bodyValues"`
	Attachments []jmapBodyPart           `json:"attachments"`
}

type jmapMailbox struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

var emailFetchProperties = []string{
	"id", "blobId", "threadId", "mailboxIds", "keywords", "size", "receivedAt",
	"messageId", "inReplyTo", "references", "sender", "from", "to", "cc", "bcc",
	"replyTo", "subject", "preview", "textBody", "htmlBody", "bodyValues", "attachments",
}

func isValidID(id string) bool {
	return id != "" && !wire.HasUnsafeRefChars(id)
}

func messageRef(emailID string) string {
	return RefPrefix + ":" + emailID
}

func channelRef(threadID, emailID string) string {
	if isValidID(threadID) {
		return RefPrefix + ":thread:" + threadID
	}
	return RefPrefix + ":mail:" + emailID
}

func parseMessageRef(ref string) (string, bool) {
	id, ok := strings.CutPrefix(strings.TrimSpace(ref), RefPrefix+":")
	if !ok || strings.HasPrefix(id, "thread:") || strings.HasPrefix(id, "mail:") || !isValidID(id) {
		return "", false
	}
	return id, true
}

func parseConversationRef(ref string) (isThread bool, id string, ok bool) {
	trimmed := strings.TrimSpace(ref)
	if threadID, has := strings.CutPrefix(trimmed, RefPrefix+":thread:"); has && isValidID(threadID) {
		return true, threadID, true
	}
	if mailID, has := strings.CutPrefix(trimmed, RefPrefix+":mail:"); has && isValidID(mailID) {
		return false, mailID, true
	}
	if mailID, has := parseMessageRef(trimmed); has {
		return false, mailID, true
	}
	return false, "", false
}

func mailboxRolesMap(mailboxes []jmapMailbox) map[string]string {
	out := make(map[string]string, len(mailboxes))
	for _, mb := range mailboxes {
		if mb.ID != "" {
			out[mb.ID] = strings.ToLower(strings.TrimSpace(mb.Role))
		}
	}
	return out
}

func findMailboxByRole(mailboxes []jmapMailbox, role string) string {
	for _, mb := range mailboxes {
		if strings.EqualFold(strings.TrimSpace(mb.Role), role) && isValidID(mb.ID) {
			return mb.ID
		}
	}
	return ""
}

func normalizeEmail(email jmapEmail, ownerAddrs []string, mailboxRoles map[string]string) core.SourceMessage {
	chRef := channelRef(email.ThreadID, email.ID)
	author, ownerAuthor := extractAuthor(email.From, ownerAddrs)
	fromOwner := ownerAuthor && hasRole(email.MailboxIDs, mailboxRoles, "sent")
	recipients := extractRecipients(email)
	body := extractBody(email)
	files := extractAttachments(email.Attachments)
	seen := email.Keywords["$seen"]
	flagged := email.Keywords["$flagged"]
	msgID := ""
	if len(email.MessageID) > 0 {
		msgID = strings.TrimSpace(email.MessageID[0])
	}
	inReplyTo := ""
	if len(email.InReplyTo) > 0 {
		inReplyTo = strings.TrimSpace(email.InReplyTo[0])
	}
	facts := &core.SourceMailFacts{
		Kind:      core.MailKindOrdinary,
		Flagged:   flagged,
		Addresses: recipients,
		InReplyTo: inReplyTo,
	}
	return core.SourceMessage{
		ChannelRef:        chRef,
		Ref:               messageRef(email.ID),
		ConversationRef:   chRef,
		InternetMessageID: msgID,
		Author:            author,
		FromOwner:         fromOwner,
		ReceivedAt:        normalizeTimestamp(email.ReceivedAt),
		Subject:           strings.TrimSpace(email.Subject),
		Body:              body,
		HasAttachments:    len(files) > 0,
		Attachments:       files,
		Recipients:        recipients,
		SourceClass:       classifyMailboxes(email.MailboxIDs, mailboxRoles),
		Read:              &seen,
		MailFacts:         facts,
	}
}

func extractAuthor(from []jmapAddress, ownerAddrs []string) (core.SourcePerson, bool) {
	if len(from) == 0 {
		return core.SourcePerson{}, false
	}
	addr := strings.ToLower(strings.TrimSpace(from[0].Email))
	name := strings.TrimSpace(from[0].Name)
	fromOwner := ownsAddress(ownerAddrs, addr)
	return core.SourcePerson{
		Name: cmp.Or(name, addr),
		Mail: addr,
	}, fromOwner
}

func isWildcardAddress(address string) bool {
	return strings.HasPrefix(address, "*@")
}

func ownsAddress(ownerAddrs []string, address string) bool {
	addr := strings.ToLower(address)
	return addr != "" && slices.ContainsFunc(ownerAddrs, func(owned string) bool {
		return owned == addr || isWildcardAddress(owned) && strings.HasSuffix(addr, owned[1:])
	})
}

func extractRecipients(email jmapEmail) []core.SourceRecipient {
	var out []core.SourceRecipient
	add := func(list []jmapAddress, role string) {
		for _, item := range list {
			addr := strings.ToLower(strings.TrimSpace(item.Email))
			if addr == "" {
				continue
			}
			out = append(out, core.SourceRecipient{
				Name: strings.TrimSpace(item.Name),
				Mail: addr,
				Role: role,
			})
		}
	}
	add(email.To, "to")
	add(email.Cc, "cc")
	add(email.Bcc, "bcc")
	return out
}

func extractBody(email jmapEmail) string {
	var parts []string
	for _, part := range email.TextBody {
		text := strings.TrimSpace(email.BodyValues[part.PartID].Value)
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(part.Type)), "text/html") {
			text = htmlToText(text)
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) == 0 {
		for _, part := range email.HTMLBody {
			if val, ok := email.BodyValues[part.PartID]; ok && strings.TrimSpace(val.Value) != "" {
				if plain := htmlToText(val.Value); plain != "" {
					parts = append(parts, plain)
				}
			}
		}
	}
	if len(parts) == 0 && strings.TrimSpace(email.Preview) != "" {
		parts = append(parts, strings.TrimSpace(email.Preview))
	}
	return wire.TruncateRunes(strings.Join(parts, "\n\n"), core.SourceBodyMaxRunes)
}

func extractAttachments(parts []jmapBodyPart) []core.SourceFile {
	if len(parts) == 0 {
		return nil
	}
	out := make([]core.SourceFile, 0, len(parts))
	for _, p := range parts {
		if !isValidID(p.BlobID) {
			continue
		}
		out = append(out, core.SourceFile{
			ID:   p.BlobID,
			Name: wire.SafeFileName(p.Name),
			Type: strings.TrimSpace(p.Type),
			Size: p.Size,
		})
	}
	return out
}

func classifyMailboxes(mailboxIDs map[string]bool, roles map[string]string) string {
	hasInbox := false
	for id, member := range mailboxIDs {
		if !member {
			continue
		}
		role := roles[id]
		if role == "junk" || role == "trash" {
			return core.SourceClassOther
		}
		if role == "inbox" {
			hasInbox = true
		}
	}
	if hasInbox {
		return core.SourceClassPrimary
	}
	return ""
}

func hasRole(mailboxIDs map[string]bool, roles map[string]string, target string) bool {
	for id, member := range mailboxIDs {
		if member && roles[id] == target {
			return true
		}
	}
	return false
}

func normalizeTimestamp(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return core.ToUTCISO(t)
		}
	}
	return ""
}

var (
	reScriptBlock = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	reStyleBlock  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	reBRTag       = regexp.MustCompile(`(?i)<br\s*/?>`)
	reBlockEndTag = regexp.MustCompile(`(?i)</(p|div|li|tr|h[1-6]|blockquote)>`)
	reAnyTag      = regexp.MustCompile(`<[^>]+>`)
	reBlankRuns   = regexp.MustCompile(`\n{3,}`)
)

func htmlToText(source string) string {
	s := reScriptBlock.ReplaceAllString(source, "")
	s = reStyleBlock.ReplaceAllString(s, "")
	s = reBRTag.ReplaceAllString(s, "\n")
	s = reBlockEndTag.ReplaceAllString(s, "\n")
	s = reAnyTag.ReplaceAllString(s, "")
	s = core.UnescapeHTML(s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t\r")
	}
	return strings.TrimSpace(reBlankRuns.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}
