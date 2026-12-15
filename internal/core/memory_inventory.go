// The contact inventory, pure (ported from `assistant/noyau/inventaire.py`, with the sender
// read of `noyau/emetteur.py` and the one-to-one fallback of `noyau/membres.py`): lists in,
// aggregates out, no database, no clock.
//
// Who is the owner here? Only what `message.emetteur` / `message.de_titulaire` say (set by the
// connector from the account id and addresses) and `personne.est_titulaire`: never a name
// fragment. A namesake is a contact like any other. Messages of the agent never count as the
// owner's, nor as their correspondent's.

package core

import (
	"sort"
	"strings"
)

// The channel types of the inventory and the families they fold into
// (`inventaire.TYPE_VERS_FAMILLE`).
const (
	ChannelTypeMail      = "conversation_mail"
	ChannelTypeChat1a1   = "chat_1a1"
	ChannelTypeGroupChat = "chat_groupe"
	ChannelTypeTeam      = "canal_equipe"
	FamilyMail           = "mail"
	FamilyChat1a1        = "chat_1a1"
	FamilyGroup          = "groupe"
)

// The stored sender values (`message.emetteur`).
const (
	SenderOwner         = "titulaire"
	SenderAgent         = "assistant"
	SenderPresumedAgent = "assistant_presume"
	SenderOther         = "autrui"
)

// The sender kinds the inventory decides between (`inventaire.qui`).
const (
	SenderKindOwner = "owner"
	SenderKindAgent = "agent"
	SenderKindOther = "other_party"
)

// InventoryStatusTags are the status tags of a contact (`inventaire.STATUTS`).
var InventoryStatusTags = []string{"jamais_presente", "sans_fiche", "style_non_valide", "sans_mandat", "a_qualifier"}

// InventorySorts are the inventory sort orders (`inventaire.TRIS`).
var InventorySorts = []string{"volume", "recent", "nom"}

// ChannelFamily folds a channel type into its inventory family: « mail », « chat_1a1 »,
// « groupe », or false for the rest (notes, agenda: outside the inventory).
func ChannelFamily(channelType string) (string, bool) {
	switch channelType {
	case ChannelTypeMail:
		return FamilyMail, true
	case ChannelTypeChat1a1:
		return FamilyChat1a1, true
	case ChannelTypeGroupChat, ChannelTypeTeam:
		return FamilyGroup, true
	default:
		return "", false
	}
}

// IsAgentSender says whether a stored sender is the agent (`emetteur.DE_AGENT`).
func IsAgentSender(sender string) bool {
	return sender == SenderAgent || sender == SenderPresumedAgent
}

// IsOwnerSender is the owner test (`emetteur.est_de_titulaire`): the sender column when it is
// set, the de_titulaire fallback while it is NULL.
func IsOwnerSender(sender string, senderKnown, fromOwner bool) bool {
	if senderKnown {
		return sender == SenderOwner
	}
	return fromOwner
}

// SenderKindOf is « owner » | « agent » | « other_party » by the sender only
// (`inventaire.qui`).
func SenderKindOf(sender string, senderKnown, fromOwner bool) string {
	if IsAgentSender(sender) {
		return SenderKindAgent
	}
	if IsOwnerSender(sender, senderKnown, fromOwner) {
		return SenderKindOwner
	}
	return SenderKindOther
}

// InventoryMessage is one message as the aggregation reads it.
type InventoryMessage struct {
	ID             int64
	ChannelID      int64
	ChannelType    string
	AuthorPersonID int64 // 0 when the author is not attached to a person
	SenderKnown    bool
	Sender         string
	FromOwner      bool
	ReceivedAt     string
	TopicID        int64
	TopicKnown     bool
	CaseID         int64
	CaseKnown      bool
}

// UnattachedChannel is one one-to-one channel where the owner wrote with no interlocutor: how
// many of the owner's messages it holds, and why no fallback answered.
type UnattachedChannel struct {
	Messages int
	Reason   string
}

// InventoryEntry is the aggregate of one contact: received per family, sent per family, sent
// to groups, first and last exchange, the channels seen and the topics and cases counted.
type InventoryEntry struct {
	ReceivedMail  int
	ReceivedChat  int
	ReceivedGroup int
	SentMail      int
	SentChat      int
	SentGroups    int
	First         string
	HasFirst      bool
	Last          string
	HasLast       bool
	ChannelIDs    map[string]map[int64]bool
	TopicCounts   map[int64]int
	CaseCounts    map[int64]int
}

// NewInventoryEntry is an empty aggregate (`inventaire._entree`): zero counts, no channel,
// no span.
func NewInventoryEntry() *InventoryEntry {
	return &InventoryEntry{
		ChannelIDs:  map[string]map[int64]bool{FamilyMail: {}, FamilyChat1a1: {}, FamilyGroup: {}},
		TopicCounts: map[int64]int{},
		CaseCounts:  map[int64]int{},
	}
}

// ReceivedIn answers how many messages of one family the contact sent the owner.
func (e *InventoryEntry) ReceivedIn(family string) int {
	switch family {
	case FamilyMail:
		return e.ReceivedMail
	case FamilyChat1a1:
		return e.ReceivedChat
	case FamilyGroup:
		return e.ReceivedGroup
	default:
		return 0
	}
}

// SentIn answers how many messages of one family the owner sent the contact directly.
func (e *InventoryEntry) SentIn(family string) int {
	switch family {
	case FamilyMail:
		return e.SentMail
	case FamilyChat1a1:
		return e.SentChat
	default:
		return 0
	}
}

// ReceivedTotal is every received message, all families.
func (e *InventoryEntry) ReceivedTotal() int {
	return e.ReceivedMail + e.ReceivedChat + e.ReceivedGroup
}

// SentTotal is every directly sent message, groups excluded.
func (e *InventoryEntry) SentTotal() int { return e.SentMail + e.SentChat }

// Volume is the exchanges, direct and group, received and sent (`inventaire.volume`).
func (e *InventoryEntry) Volume() int {
	return e.ReceivedTotal() + e.SentTotal() + e.SentGroups
}

// touch stretches first/last to the received instant.
func (e *InventoryEntry) touch(receivedAt string) {
	if receivedAt == "" {
		return
	}
	if !e.HasFirst || receivedAt < e.First {
		e.First, e.HasFirst = receivedAt, true
	}
	if !e.HasLast || receivedAt > e.Last {
		e.Last, e.HasLast = receivedAt, true
	}
}

func countTopic(e *InventoryEntry, m InventoryMessage) {
	if m.TopicKnown {
		e.TopicCounts[m.TopicID]++
	}
	if m.CaseKnown {
		e.CaseCounts[m.CaseID]++
	}
}

func addChannel(e *InventoryEntry, family string, channelID int64) {
	if e.ChannelIDs[family] == nil {
		e.ChannelIDs[family] = map[int64]bool{}
	}
	e.ChannelIDs[family][channelID] = true
}

// dedupeInOrder drops repeats, keeping the first occurrence; 0 and ownerID are kept here and
// skipped by the caller loop, as in Python.
func dedupeInOrder(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// DecideOneToOneFallback decides the interlocutor of an unresolved one-to-one chat
// (`membres.decider_repli`): the unique « other » author of the channel. It answers the person
// id, or 0 with the refusal reason of the Python module. authors holds the author ids of the
// channel's other-party messages (0 ignored); freeMembers is how many unattached members the
// chat holds besides the owner (default 1 at the call site).
func DecideOneToOneFallback(authors []int64, ownerID int64, alreadyAttached []int64, freeMembers int) (int64, string) {
	distinct := map[int64]bool{}
	for _, a := range authors {
		if a != 0 && a != ownerID {
			distinct[a] = true
		}
	}
	switch {
	case len(distinct) == 0:
		return 0, "aucun_auteur_autrui"
	case len(distinct) > 1:
		return 0, "plusieurs_auteurs"
	case freeMembers > 1:
		return 0, "plusieurs_membres_libres"
	}
	for pid := range distinct {
		if containsInt64(alreadyAttached, pid) {
			return 0, "auteur_deja_membre"
		}
		return pid, ""
	}
	return 0, "aucun_auteur_autrui"
}

func containsInt64(list []int64, v int64) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// AggregateInventory folds the messages into one entry per contact, never the owner
// (`inventaire.agreger`).
//
//   - mailRecipients: message id to known recipient person ids (to + cc);
//   - channelMembers: channel id to member person ids (the owner included, dropped here);
//   - freeMembers: channel id to unattached non-owner members (bounds the fallback; absent = 1);
//   - unattached: when non-nil, filled with the one-to-one channels where the owner wrote
//     with no interlocutor.
func AggregateInventory(messages []InventoryMessage, mailRecipients map[int64][]int64,
	channelMembers map[int64][]int64, ownerID int64, freeMembers map[int64]int,
	unattached map[int64]*UnattachedChannel) map[int64]*InventoryEntry {

	authors1a1 := map[int64][]int64{}
	for _, m := range messages {
		if fam, ok := ChannelFamily(m.ChannelType); ok && fam == FamilyChat1a1 &&
			SenderKindOf(m.Sender, m.SenderKnown, m.FromOwner) == SenderKindOther {
			authors1a1[m.ChannelID] = append(authors1a1[m.ChannelID], m.AuthorPersonID)
		}
	}
	if freeMembers == nil {
		freeMembers = map[int64]int{}
	}
	type fallback struct {
		personID int64
		reason   string
	}
	cache := map[int64]fallback{}
	targets1a1 := func(channelID int64) []int64 {
		resolved := []int64{}
		for _, pid := range dedupeInOrder(channelMembers[channelID]) {
			if pid != 0 && pid != ownerID {
				resolved = append(resolved, pid)
			}
		}
		if len(resolved) > 0 {
			return resolved
		}
		fb, seen := cache[channelID]
		if !seen {
			free, ok := freeMembers[channelID]
			if !ok {
				free = 1
			}
			pid, reason := DecideOneToOneFallback(authors1a1[channelID], ownerID, nil, free)
			fb = fallback{personID: pid, reason: reason}
			cache[channelID] = fb
		}
		if fb.personID != 0 {
			return []int64{fb.personID}
		}
		return []int64{}
	}

	out := map[int64]*InventoryEntry{}
	entryOf := func(pid int64) *InventoryEntry {
		e, ok := out[pid]
		if !ok {
			e = NewInventoryEntry()
			out[pid] = e
		}
		return e
	}

	for _, m := range messages {
		fam, ok := ChannelFamily(m.ChannelType)
		if !ok {
			continue
		}
		kind := SenderKindOf(m.Sender, m.SenderKnown, m.FromOwner)
		if kind == SenderKindAgent {
			continue
		}
		if kind == SenderKindOther {
			pid := m.AuthorPersonID
			if pid == 0 || pid == ownerID {
				continue
			}
			e := entryOf(pid)
			switch fam {
			case FamilyMail:
				e.ReceivedMail++
			case FamilyChat1a1:
				e.ReceivedChat++
			case FamilyGroup:
				e.ReceivedGroup++
			}
			addChannel(e, fam, m.ChannelID)
			e.touch(m.ReceivedAt)
			countTopic(e, m)
			continue
		}
		// a message of the owner: to whom?
		var targets []int64
		switch fam {
		case FamilyMail:
			targets = dedupeInOrder(mailRecipients[m.ID])
		case FamilyChat1a1:
			targets = targets1a1(m.ChannelID)
			if len(targets) == 0 && unattached != nil {
				line := unattached[m.ChannelID]
				if line == nil {
					line = &UnattachedChannel{Reason: cache[m.ChannelID].reason}
					unattached[m.ChannelID] = line
				}
				line.Messages++
			}
		default:
			targets = dedupeInOrder(channelMembers[m.ChannelID])
		}
		for _, pid := range targets {
			if pid == 0 || pid == ownerID {
				continue
			}
			e := entryOf(pid)
			if fam == FamilyGroup {
				e.SentGroups++
			} else if fam == FamilyMail {
				e.SentMail++
			} else {
				e.SentChat++
			}
			addChannel(e, fam, m.ChannelID)
			e.touch(m.ReceivedAt)
			countTopic(e, m)
		}
	}
	return out
}

// InventoryRow is one line of the inventory as the pure filter, sort and summary read it. The
// store layer fills it; the numbers keep the aggregation honest.
type InventoryRow struct {
	PersonID      int64
	Name          string
	Volume        int
	LastISO       string
	ReceivedTotal int
	SentTotal     int
	Statuses      []string
}

// InventoryStatuses answers the status tags of one contact (`inventaire.statuts`): never
// presented, no card, style not validated, no mandate, trust to qualify. trustKnown is false
// when the contact has no trust level at all.
func InventoryStatuses(hasCard bool, trustLevel string, trustKnown bool, styleValidation string, hasMandate, presented bool) []string {
	tags := []string{}
	if !presented {
		tags = append(tags, "jamais_presente")
	}
	if !hasCard {
		tags = append(tags, "sans_fiche")
	}
	if styleValidation != "valide" {
		tags = append(tags, "style_non_valide")
	}
	if !hasMandate {
		tags = append(tags, "sans_mandat")
	}
	if !trustKnown || trustLevel == "a_qualifier" {
		tags = append(tags, "a_qualifier")
	}
	return tags
}

func hasString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// FilterInventoryRows keeps the rows at or past minMessages in the given status ("": every
// status) (`inventaire.filtrer`).
func FilterInventoryRows(rows []InventoryRow, status string, minMessages int) []InventoryRow {
	out := []InventoryRow{}
	for _, row := range rows {
		if row.Volume >= minMessages && (status == "" || hasString(row.Statuses, status)) {
			out = append(out, row)
		}
	}
	return out
}

// SortInventoryRows orders the rows (`inventaire.trier`): by name ascending; by last exchange
// then volume, newest first; else by volume then last exchange, newest first — an unknown
// order reads as volume, as in Python.
func SortInventoryRows(rows []InventoryRow, sortBy string) []InventoryRow {
	out := append([]InventoryRow{}, rows...)
	switch sortBy {
	case "nom":
		sort.SliceStable(out, func(i, j int) bool {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		})
	case "recent":
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].LastISO != out[j].LastISO {
				return out[i].LastISO > out[j].LastISO
			}
			return out[i].Volume > out[j].Volume
		})
	default:
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Volume != out[j].Volume {
				return out[i].Volume > out[j].Volume
			}
			return out[i].LastISO > out[j].LastISO
		})
	}
	return out
}

// InventorySummary counts the rows by status (`inventaire.resume`).
type InventorySummary struct {
	Contacts       int   `json:"contacts"`
	NeverPresented int   `json:"never_presented"`
	NoCard         int   `json:"no_card"`
	StyleInvalid   int   `json:"style_not_validated"`
	NoMandate      int   `json:"no_mandate"`
	ToQualify      int   `json:"to_qualify"`
	WroteToOwner   int   `json:"wrote_to_owner"`
	OwnerWrote     int   `json:"owner_wrote_to_them"`
	ByStatus       []int `json:"-"` // counts in InventoryStatusTags order, for callers that index
}

// SummarizeInventory counts the given rows (`inventaire.resume`).
func SummarizeInventory(rows []InventoryRow) InventorySummary {
	summary := InventorySummary{Contacts: len(rows), ByStatus: make([]int, len(InventoryStatusTags))}
	for _, row := range rows {
		for i, tag := range InventoryStatusTags {
			if hasString(row.Statuses, tag) {
				summary.ByStatus[i]++
			}
		}
		if row.ReceivedTotal > 0 {
			summary.WroteToOwner++
		}
		if row.SentTotal > 0 {
			summary.OwnerWrote++
		}
	}
	if len(summary.ByStatus) == len(InventoryStatusTags) {
		summary.NeverPresented = summary.ByStatus[0]
		summary.NoCard = summary.ByStatus[1]
		summary.StyleInvalid = summary.ByStatus[2]
		summary.NoMandate = summary.ByStatus[3]
		summary.ToQualify = summary.ByStatus[4]
	}
	return summary
}
