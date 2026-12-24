package core

import (
	"math"
	"regexp"
	"strings"
	"time"
)

const (
	NatureHuman   = "humain" //nolint:misspell // stored person nature shared with Python
	NatureMachine = "machine"

	AttachByIdentity = "identite" //nolint:misspell // attachment decision shared with Python
	AttachCreate     = "creer"    //nolint:misspell // attachment decision shared with Python
	AttachUnknown    = "inconnu"  //nolint:misspell // attachment decision shared with Python

	WriteJournalWindowSeconds = 180
)

var (
	// Microsoft 365 message writes only: a send of another connector can never be taken for a Teams write.
	writeJournalTypes = []string{"teams", "teams-chat", "teams-canal-auto"}
)

type WriteLogEntry struct {
	Instant time.Time
	Type    string
	Target  string
}

// Unreadable lines are skipped on purpose, so one bad line never fails the collection.
func ParseWriteJournal(text string) []WriteLogEntry {
	out := []WriteLogEntry{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		parts := strings.Split(line, "\t")
		if len(parts) < 3 || !containsString(writeJournalTypes, parts[1]) {
			continue
		}
		instant, err := ParseUTC(strings.ReplaceAll(parts[0], " ", "T"))
		if err != nil {
			continue
		}
		out = append(out, WriteLogEntry{Instant: instant, Type: parts[1], Target: parts[2]})
	}
	return out
}

// An empty channel title never matches.
func WriteTargetMatches(target, channelTitle, writeType string) bool {
	titleNorm := NormalizeName(channelTitle)
	if titleNorm == "" {
		return false
	}
	if writeType == "teams-canal-auto" && strings.HasPrefix(titleNorm, "canal automatique") { //nolint:misspell // legacy auto-channel title prefix shared with Python
		return true
	}
	titleWords := map[string]bool{}
	for _, w := range strings.Fields(titleNorm) {
		titleWords[w] = true
	}
	matched := 0
	for _, w := range strings.Fields(NormalizeName(target)) {
		if len(w) < 2 {
			continue
		}
		matched++
		if !titleWords[w] {
			return false
		}
	}
	return matched > 0
}

func InWriteJournal(receivedAt, channelTitle string, entries []WriteLogEntry, windowSeconds int) bool {
	if len(entries) == 0 {
		return false
	}
	if windowSeconds <= 0 {
		windowSeconds = WriteJournalWindowSeconds
	}
	instant, err := ParseUTC(receivedAt)
	if err != nil {
		return false
	}
	limit := float64(windowSeconds)
	for _, e := range entries {
		if math.Abs(instant.Sub(e.Instant).Seconds()) <= limit &&
			WriteTargetMatches(e.Target, channelTitle, e.Type) {
			return true
		}
	}
	return false
}

// An empty mark defaults to DefaultMarkText.
func HasAgentMark(text, mark string) bool {
	if mark == "" || mark == DefaultMarkText {
		return agentMarkPattern.MatchString(text)
	}
	words := strings.FieldsFunc(mark, searchSpace)
	if len(words) == 0 {
		return true
	}
	const everyI = `[iI\x{130}\x{131}]`
	iReplacer := strings.NewReplacer("i", everyI, "I", everyI)
	escaped := make([]string, len(words))
	for i, w := range words {
		escaped[i] = iReplacer.Replace(regexp.QuoteMeta(w))
	}
	space := `[` + guardSpaceSet + `]*`
	re, err := regexp.Compile(`(?i)^` + space + strings.Join(escaped, space))
	if err != nil {
		return false
	}
	return re.MatchString(text)
}

// A third party quoting the mark stays "autrui": only the owner's own messages can be the assistant's.
func DecideMessageSender(msg SourceMessage, sentRefs map[string]bool, mark string,
	writes []WriteLogEntry, channelTitle string) string {
	if msg.Ref != "" && sentRefs[msg.Ref] {
		return SenderAgent
	}
	if !msg.FromOwner {
		return SenderOther
	}
	if HasAgentMark(msg.Body, mark) {
		return SenderAgent
	}
	if InWriteJournal(msg.ReceivedAt, channelTitle, writes, WriteJournalWindowSeconds) {
		return SenderPresumedAgent
	}
	return SenderOwner
}

// The provider signs every notes post with the owner's account, so sentByApp is what tells the assistant apart.
func NotesMessageAuthor(body string, sentByApp bool) string {
	if sentByApp || HasAgentMark(body, DefaultMarkText) {
		return SenderAgent
	}
	return SenderOwner
}

// Never guessed from an address pattern or a missing identifier: a sender is a machine or a list only when the
// owner declared it on the person record.
func AuthorNature(name, mail, accountID, phone, messagingID, defaultCountryCode string) string {
	return NatureHuman
}

type AuthorIdentifier struct {
	Type  string
	Value string
}

func AuthorIdentifiers(mail, accountID, appID, phone, messagingID, defaultCountryCode string) []AuthorIdentifier {
	out := []AuthorIdentifier{}
	add := func(kind, val string) {
		if val != "" {
			out = append(out, AuthorIdentifier{Type: kind, Value: val})
		}
	}
	tel := ""
	if phone != "" {
		tel, _ = TryNormalizePhoneNumber(phone, nil, defaultCountryCode)
	}
	add("compte_id", accountID) //nolint:misspell // stored identity type shared with Python
	add("application_id", appID)
	add("mail", strings.ToLower(strings.TrimSpace(mail)))
	add("telephone", tel)                                //nolint:misspell // stored identity type shared with Python
	add("messagerie_id", strings.TrimSpace(messagingID)) //nolint:misspell // stored identity type shared with Python
	return out
}

// nil when the identifier is free.
type ResolvedIdentifier struct {
	Type     string
	Value    string
	PersonID *int64
}

// Never by display name. The first known carrier wins and receives only the unclaimed identifiers (visum#144).
func DecideAuthorAttachment(identifiers []ResolvedIdentifier) (string, *int64, []AuthorIdentifier) {
	if len(identifiers) == 0 {
		return AttachUnknown, nil, nil
	}
	free := []AuthorIdentifier{}
	var carrier *int64
	for _, ident := range identifiers {
		if ident.PersonID == nil {
			free = append(free, AuthorIdentifier{Type: ident.Type, Value: ident.Value})
		} else if carrier == nil {
			carrier = cloneInt64Ptr(ident.PersonID)
		}
	}
	if carrier == nil {
		return AttachCreate, nil, free
	}
	return AttachByIdentity, carrier, free
}

func PersonSlugBase(name, mail, phone, messagingID string) string {
	if name != "" {
		if base := SlugName(name); base != "" {
			return base
		}
	}
	if mail != "" {
		local, _, _ := strings.Cut(mail, "@")
		local = strings.ReplaceAll(strings.ReplaceAll(local, ".", " "), "_", " ")
		if base := SlugName(local); base != "" {
			return base
		}
	}
	if phone != "" {
		if base := SlugName(phone); base != "" {
			return base
		}
	}
	if messagingID != "" {
		if base := SlugName(messagingID); base != "" {
			return base
		}
	}
	return AttachUnknown
}

type StoredChannelMember struct {
	ID         int64
	Mail       string
	Name       string
	PersonID   *int64
	AccountRef string
}

// nil when none matches. A name alone matches only a row with no address and no other account ref (visum#144).
func MatchChannelMember(rows []StoredChannelMember, member SourcePerson) *StoredChannelMember {
	ref := member.AccountID
	if ref == "" {
		ref = strings.TrimSpace(member.MessagingID)
	}
	if ref != "" {
		if matched := matchMemberByRef(rows, ref); matched != nil {
			return matched
		}
	}
	if mail := strings.ToLower(strings.TrimSpace(member.Mail)); mail != "" {
		return matchMemberByMail(rows, mail, ref != "")
	}
	return matchMemberByName(rows, NormalizeName(member.Name), ref != "")
}

func matchMemberByRef(rows []StoredChannelMember, ref string) *StoredChannelMember {
	for i := range rows {
		if rows[i].AccountRef == ref {
			return &rows[i]
		}
	}
	return nil
}

func matchMemberByMail(rows []StoredChannelMember, mail string, requireEmptyRef bool) *StoredChannelMember {
	for i := range rows {
		if requireEmptyRef && rows[i].AccountRef != "" {
			continue
		}
		if strings.ToLower(strings.TrimSpace(rows[i].Mail)) == mail {
			return &rows[i]
		}
	}
	return nil
}

func matchMemberByName(rows []StoredChannelMember, nameNorm string, requireEmptyRef bool) *StoredChannelMember {
	if nameNorm == "" {
		return nil
	}
	for i := range rows {
		if requireEmptyRef && rows[i].AccountRef != "" {
			continue
		}
		if rows[i].Mail == "" && NormalizeName(rows[i].Name) == nameNorm {
			return &rows[i]
		}
	}
	return nil
}
