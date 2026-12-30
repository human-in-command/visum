// Pure: lists in, aggregates out; no database, no clock.
// The owner is decided by the stored sender and personne.est_titulaire, never by a name fragment:
// a namesake is a contact like any other. Agent messages never count as the owner's.

package core

import (
	"sort"
	"strings"
)

const (
	ChannelTypeMail      = "conversation_mail"
	ChannelTypeChat1a1   = "chat_1a1"
	ChannelTypeGroupChat = "chat_groupe"
	ChannelTypeTeam      = "canal_equipe"
	FamilyMail           = "mail"
	FamilyChat1a1        = "chat_1a1"
	FamilyGroup          = "groupe"
)

const (
	SenderOwner         = "titulaire"
	SenderAgent         = "assistant"
	SenderPresumedAgent = "assistant_presume"
	SenderOther         = "autrui"
)

const (
	SenderKindOwner = "owner"
	SenderKindAgent = "agent"
	SenderKindOther = "other_party"
)

var InventoryStatusTags = []string{"jamais_presente", "sans_fiche", "style_non_valide", "sans_mandat", "a_qualifier"}

var InventorySorts = []string{"volume", "recent", "nom"}

// false for the rest: notes and agenda are outside the inventory.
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

func IsAgentSender(sender string) bool {
	return sender == SenderAgent || sender == SenderPresumedAgent
}

// A NULL sender falls back to the from-owner flag.
func IsOwnerSender(sender string, senderKnown, fromOwner bool) bool {
	if senderKnown {
		return sender == SenderOwner
	}
	return fromOwner
}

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

type UnattachedChannel struct {
	Messages int
	Reason   string
}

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

func NewInventoryEntry() *InventoryEntry {
	return &InventoryEntry{
		ChannelIDs:  map[string]map[int64]bool{FamilyMail: {}, FamilyChat1a1: {}, FamilyGroup: {}},
		TopicCounts: map[int64]int{},
		CaseCounts:  map[int64]int{},
	}
}

func (e *InventoryEntry) ReceivedTotal() int {
	return e.ReceivedMail + e.ReceivedChat + e.ReceivedGroup
}

func (e *InventoryEntry) SentTotal() int { return e.SentMail + e.SentChat }

func (e *InventoryEntry) Volume() int {
	return e.ReceivedTotal() + e.SentTotal() + e.SentGroups
}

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

// 0 and ownerID are kept here; the caller loop skips them, as Python does.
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

// 0 with a refusal reason when undecided. Author 0 is ignored.
// freeMembers is the unattached members besides the owner; the call site defaults it to 1.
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

type oneToOneFallback struct {
	personID int64
	reason   string
}

type inventoryAggregator struct {
	ownerID        int64
	mailRecipients map[int64][]int64
	channelMembers map[int64][]int64
	freeMembers    map[int64]int
	unattached     map[int64]*UnattachedChannel
	authors1a1     map[int64][]int64
	fallbackCache  map[int64]oneToOneFallback
	out            map[int64]*InventoryEntry
}

func newInventoryAggregator(messages []InventoryMessage, mailRecipients map[int64][]int64,
	channelMembers map[int64][]int64, ownerID int64, freeMembers map[int64]int,
	unattached map[int64]*UnattachedChannel) *inventoryAggregator {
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
	return &inventoryAggregator{
		ownerID:        ownerID,
		mailRecipients: mailRecipients,
		channelMembers: channelMembers,
		freeMembers:    freeMembers,
		unattached:     unattached,
		authors1a1:     authors1a1,
		fallbackCache:  map[int64]oneToOneFallback{},
		out:            map[int64]*InventoryEntry{},
	}
}

func (a *inventoryAggregator) entryOf(pid int64) *InventoryEntry {
	e, ok := a.out[pid]
	if !ok {
		e = NewInventoryEntry()
		a.out[pid] = e
	}
	return e
}

func (a *inventoryAggregator) targets1a1(channelID int64) []int64 {
	resolved := []int64{}
	for _, pid := range dedupeInOrder(a.channelMembers[channelID]) {
		if pid != 0 && pid != a.ownerID {
			resolved = append(resolved, pid)
		}
	}
	if len(resolved) > 0 {
		return resolved
	}
	fb, seen := a.fallbackCache[channelID]
	if !seen {
		free, ok := a.freeMembers[channelID]
		if !ok {
			free = 1
		}
		pid, reason := DecideOneToOneFallback(a.authors1a1[channelID], a.ownerID, nil, free)
		fb = oneToOneFallback{personID: pid, reason: reason}
		a.fallbackCache[channelID] = fb
	}
	if fb.personID != 0 {
		return []int64{fb.personID}
	}
	return []int64{}
}

func (a *inventoryAggregator) recordReceived(fam string, m InventoryMessage) {
	pid := m.AuthorPersonID
	if pid == 0 || pid == a.ownerID {
		return
	}
	e := a.entryOf(pid)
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
}

func (a *inventoryAggregator) sentTargets(fam string, m InventoryMessage) []int64 {
	switch fam {
	case FamilyMail:
		return dedupeInOrder(a.mailRecipients[m.ID])
	case FamilyChat1a1:
		targets := a.targets1a1(m.ChannelID)
		if len(targets) == 0 && a.unattached != nil {
			line := a.unattached[m.ChannelID]
			if line == nil {
				line = &UnattachedChannel{Reason: a.fallbackCache[m.ChannelID].reason}
				a.unattached[m.ChannelID] = line
			}
			line.Messages++
		}
		return targets
	default:
		return dedupeInOrder(a.channelMembers[m.ChannelID])
	}
}

func (a *inventoryAggregator) recordSent(fam string, m InventoryMessage) {
	for _, pid := range a.sentTargets(fam, m) {
		if pid == 0 || pid == a.ownerID {
			continue
		}
		e := a.entryOf(pid)
		switch fam {
		case FamilyGroup:
			e.SentGroups++
		case FamilyMail:
			e.SentMail++
		default:
			e.SentChat++
		}
		addChannel(e, fam, m.ChannelID)
		e.touch(m.ReceivedAt)
		countTopic(e, m)
	}
}

// The owner is never an entry. A channel absent from freeMembers counts as 1 free member.
func AggregateInventory(messages []InventoryMessage, mailRecipients map[int64][]int64,
	channelMembers map[int64][]int64, ownerID int64, freeMembers map[int64]int,
	unattached map[int64]*UnattachedChannel) map[int64]*InventoryEntry {
	agg := newInventoryAggregator(messages, mailRecipients, channelMembers, ownerID, freeMembers, unattached)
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
			agg.recordReceived(fam, m)
			continue
		}
		agg.recordSent(fam, m)
	}
	return agg.out
}

type InventoryRow struct {
	PersonID      int64
	Name          string
	Volume        int
	LastISO       string
	ReceivedTotal int
	SentTotal     int
	Statuses      []string
}

// trustKnown is false when the contact has no trust level at all.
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

// status "" means every status.
func FilterInventoryRows(rows []InventoryRow, status string, minMessages int) []InventoryRow {
	out := []InventoryRow{}
	for _, row := range rows {
		if row.Volume >= minMessages && (status == "" || hasString(row.Statuses, status)) {
			out = append(out, row)
		}
	}
	return out
}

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
