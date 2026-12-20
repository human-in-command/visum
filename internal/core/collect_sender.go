// Pure sender, author and channel-member resolution rules for collection ingest (ported from
// `assistant/noyau/emetteur.py`, `assistant/noyau/membres.py`, `assistant/noyau/regles.py` and
// `assistant/collecte.py`). No database, no filesystem, no clock: inputs are values handed in by
// the caller.

package core

import (
	"math"
	"regexp"
	"strings"
	"time"
)

// Author nature and attachment outcomes shared with Python.
const (
	NatureHuman   = "humain" //nolint:misspell // stored person nature shared with Python
	NatureMachine = "machine"

	AttachByIdentity = "identite" //nolint:misspell // attachment decision shared with Python
	AttachCreate     = "creer"    //nolint:misspell // attachment decision shared with Python
	AttachUnknown    = "inconnu"  //nolint:misspell // attachment decision shared with Python

	// WriteJournalWindowSeconds is the +/- tolerance (3 minutes) around a write-log entry.
	WriteJournalWindowSeconds = 180
)

var (
	writeJournalTypes = []string{"teams", "teams-chat", "teams-canal-auto"}

	// machineAuthorPattern mirrors `_RE_MACHINE` (visum#127): technical mailboxes only.
	machineAuthorPattern = regexp.MustCompile(`(?i)(no[-_.]?reply|do[-_.]?not[-_.]?reply|mailer-daemon|postmaster|microsoftexchange[0-9a-f]{32}@|teams\.mail)`)
)

// WriteLogEntry is one Teams write line parsed from `ecritures.log`.
type WriteLogEntry struct {
	Instant time.Time
	Type    string
	Target  string
}

// ParseWriteJournal parses the contents of `ecritures.log` (`emetteur.lire_ecritures`): only Teams
// write types are kept, and unreadable lines are skipped without failing collection.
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

// WriteTargetMatches reports whether a write-log target points to channelTitle
// (`emetteur.cible_correspond`). An empty channel title never matches.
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

// InWriteJournal reports whether any entry in entries targets channelTitle within +/-windowSeconds
// of receivedAt (`emetteur.dans_une_ecriture`).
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

// HasAgentMark reports whether text begins (after optional Unicode whitespace) with the agent
// signature mark (`emetteur.porte_la_marque`). An empty mark defaults to DefaultMarkText.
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

// DecideMessageSender determines who actually wrote a message (`emetteur.decider_emetteur`):
//   - "assistant" if its reference is in sentRefs, or (when FromOwner) its body starts with the mark;
//   - "autrui" if it is not from the owner's account (a third party quoting the mark stays "autrui");
//   - "assistant_presume" if FromOwner and it matches a recent write-log entry for channelTitle;
//   - "titulaire" otherwise.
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

// NotesMessageAuthor separates the owner from the assistant in the notes chat
// (`regles.auteur_message_notes`), where the provider signs every post with the owner's account.
func NotesMessageAuthor(body string, sentByApp bool) string {
	if sentByApp || HasAgentMark(body, DefaultMarkText) {
		return SenderAgent
	}
	return SenderOwner
}

// AuthorNature returns "machine" for a technical address (noreply, mailer-daemon, postmaster,
// teams.mail) or an author with no mail, account id, valid E.164 phone or messaging id; else
// "humain" (`collecte.nature_auteur`).
func AuthorNature(name, mail, accountID, phone, messagingID, defaultCountryCode string) string {
	parts := []string{}
	if name != "" {
		parts = append(parts, name)
	}
	if mail != "" {
		parts = append(parts, mail)
	}
	if len(parts) > 0 && machineAuthorPattern.MatchString(strings.Join(parts, " ")) {
		return NatureMachine
	}
	tel := ""
	if phone != "" {
		tel, _ = TryNormalizePhoneNumber(phone, nil, defaultCountryCode)
	}
	msgID := strings.TrimSpace(messagingID)
	if mail == "" && accountID == "" && tel == "" && msgID == "" {
		return NatureMachine
	}
	return NatureHuman
}

// AuthorIdentifier is one certain identifier of an author (`(type, value)`).
type AuthorIdentifier struct {
	Type  string
	Value string
}

// AuthorIdentifiers returns the certain identifiers of an author, most certain first
// (`collecte._identifiants`): account id, application id, lower-cased mail, E.164 phone, messaging id.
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

// ResolvedIdentifier pairs an AuthorIdentifier with the person id already carrying it (nil if free).
type ResolvedIdentifier struct {
	Type     string
	Value    string
	PersonID *int64
}

// DecideAuthorAttachment settles how an author attaches to a person (visum#144): never by display
// name. Returns (way, personID, freeIdentifiers):
//   - (AttachByIdentity, pid, free): first known carrier wins and receives only unclaimed identifiers;
//   - (AttachCreate, nil, all): no identifier is known -> create a new "to qualify" person;
//   - (AttachUnknown, nil, nil): no certain identifier -> no person attached.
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

// PersonSlugBase computes the base slug for a newly created person (`_creer_personne` in
// `assistant/collecte.py`): from name, else mail local-part, else phone, else messaging id, else
// "inconnu".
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

// StoredChannelMember is an active row of `canal_membre` as member matching reads it.
type StoredChannelMember struct {
	ID         int64
	Mail       string
	Name       string
	PersonID   *int64
	AccountRef string
}

// MatchChannelMember finds the existing `canal_membre` row for member (`membres.ligne_du_membre`,
// visum#144), or nil: account/messaging ref first, then lower-cased mail, then normalized name only
// for address-less rows without another account ref.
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
