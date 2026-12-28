package core

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	NatureHuman   = "humain" //nolint:misspell // stored person nature shared with Python
	NatureMachine = "machine"

	AttachByIdentity = "identite" //nolint:misspell // attachment decision shared with Python
	AttachCreate     = "creer"    //nolint:misspell // attachment decision shared with Python
	AttachUnknown    = "inconnu"  //nolint:misspell // attachment decision shared with Python

	WriteJournalWindowSeconds    = 180
	WriteJournalSendMatchSeconds = 30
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

type TracedSend struct {
	Instant      time.Time
	ChannelTitle string
	ChannelRef   string
	Ref          string
	System       string
}

func hasKnownSendRef(ref string) bool {
	return ref != "" && ref != ManualSentReference
}

func isTeamsSendSystem(system string) bool {
	return system == "" || system == m365Connector || system == "graph"
}

func normalizedWords(text string) map[string]bool {
	words := map[string]bool{}
	for _, w := range strings.Fields(NormalizeName(text)) {
		if len(w) < 2 {
			continue
		}
		words[w] = true
	}
	return words
}

func sameNormalizedWords(a, b string) bool {
	wa, wb := normalizedWords(a), normalizedWords(b)
	if len(wa) == 0 || len(wa) != len(wb) {
		return false
	}
	for w := range wa {
		if !wb[w] {
			return false
		}
	}
	return true
}

func writeEntryMatchesSend(entry WriteLogEntry, send TracedSend) bool {
	if !isTeamsSendSystem(send.System) {
		return false
	}
	target := strings.TrimSpace(entry.Target)
	if send.ChannelRef != "" && target == strings.TrimSpace(send.ChannelRef) {
		return true
	}
	title := strings.TrimSpace(send.ChannelTitle)
	if title == "" {
		return false
	}
	if target == title {
		return true
	}
	return sameNormalizedWords(target, title)
}

type writeSendMatch struct {
	entryIdx int
	sendIdx  int
	delta    float64
}

func partitionTracedSends(sends []TracedSend) (known, unknown []TracedSend) {
	known = make([]TracedSend, 0, len(sends))
	for _, s := range sends {
		if !isTeamsSendSystem(s.System) || s.Instant.IsZero() {
			continue
		}
		if hasKnownSendRef(s.Ref) {
			known = append(known, s)
		} else {
			unknown = append(unknown, s)
		}
	}
	return known, unknown
}

func blockedJournalEntries(entries []WriteLogEntry, unknown []TracedSend, limit float64) []bool {
	blocked := make([]bool, len(entries))
	for i, e := range entries {
		for _, s := range unknown {
			if math.Abs(e.Instant.Sub(s.Instant).Seconds()) <= limit && writeEntryMatchesSend(e, s) {
				blocked[i] = true
				break
			}
		}
	}
	return blocked
}

func matchKnownJournalEntries(entries []WriteLogEntry, known []TracedSend, blocked []bool, limit float64) []bool {
	pairs := []writeSendMatch{}
	for i, e := range entries {
		if blocked[i] {
			continue
		}
		for j, s := range known {
			delta := math.Abs(e.Instant.Sub(s.Instant).Seconds())
			if delta <= limit && writeEntryMatchesSend(e, s) {
				pairs = append(pairs, writeSendMatch{entryIdx: i, sendIdx: j, delta: delta})
			}
		}
	}
	slices.SortFunc(pairs, func(a, b writeSendMatch) int {
		if c := cmp.Compare(a.delta, b.delta); c != 0 {
			return c
		}
		if c := cmp.Compare(a.entryIdx, b.entryIdx); c != 0 {
			return c
		}
		return cmp.Compare(a.sendIdx, b.sendIdx)
	})
	explained := make([]bool, len(entries))
	usedSend := make([]bool, len(known))
	for _, p := range pairs {
		if explained[p.entryIdx] || usedSend[p.sendIdx] {
			continue
		}
		explained[p.entryIdx] = true
		usedSend[p.sendIdx] = true
	}
	return explained
}

func UnexplainedWriteJournal(entries []WriteLogEntry, sends []TracedSend) []WriteLogEntry {
	if len(entries) == 0 || len(sends) == 0 {
		return entries
	}
	known, unknown := partitionTracedSends(sends)
	if len(known) == 0 {
		return entries
	}
	limit := float64(WriteJournalSendMatchSeconds)
	blocked := blockedJournalEntries(entries, unknown, limit)
	explained := matchKnownJournalEntries(entries, known, blocked, limit)
	out := make([]WriteLogEntry, 0, len(entries))
	for i, e := range entries {
		if !explained[i] {
			out = append(out, e)
		}
	}
	return out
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
