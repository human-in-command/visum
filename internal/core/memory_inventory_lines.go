// Pure: typed rows in, the answer of `person inventory` out; no database, no clock. The local time zone is injected.

package core

import (
	"fmt"
	"sort"
	"time"
)

type InventoryReceived struct {
	Mail    int `json:"mail"`
	Chat1a1 int `json:"chat_1a1"`
	Group   int `json:"groupe"`
	Total   int `json:"total"`
}

type InventorySent struct {
	Mail    int `json:"mail"`
	Chat1a1 int `json:"chat_1a1"`
	Total   int `json:"total"`
}

type MandateRef struct {
	Rule    int64  `json:"rule"`
	Send    string `json:"send"`
	Mark    string `json:"mark"`
	Mandate *int64 `json:"mandate"`
}

type FollowRef struct {
	Rule  int64  `json:"rule"`
	Level string `json:"level"`
}

type InventoryLine struct {
	ID                  int64             `json:"id"`
	Slug                string            `json:"slug"`
	Name                string            `json:"name"`
	Received            InventoryReceived `json:"received"`
	Sent                InventorySent     `json:"sent"`
	SentGroups          int               `json:"sent_groups"`
	Volume              int               `json:"volume"`
	First               *string           `json:"first"`
	Last                *string           `json:"last"`
	Channels            map[string]int    `json:"channels"`
	ChannelTitles       []string          `json:"channel_titles"`
	Topics              []string          `json:"topics"`
	Links               []string          `json:"links"`
	Card                bool              `json:"card"`
	Trust               *string           `json:"trust"`
	Style               string            `json:"style"`
	OwnStyle            bool              `json:"own_style"`
	Mandate             []MandateRef      `json:"mandate"`
	FollowUp            []FollowRef       `json:"follow"`
	PresentedToOwner    bool              `json:"presented_to_owner"`
	PresentationReasons []string          `json:"presentation_reasons"`
	Statuses            []string          `json:"statuses"`
}

type UnattachedInfo struct {
	Channels      int                `json:"channels"`
	OwnerMessages int                `json:"owner_messages"`
	Detail        []UnattachedDetail `json:"detail"`
}

type UnattachedDetail struct {
	Channel       int64   `json:"channel"`
	Title         *string `json:"title"`
	OwnerMessages int     `json:"owner_messages"`
	Reason        string  `json:"reason"`
}

type InventoryResult struct {
	Total       int               `json:"total"`
	Shown       int               `json:"shown"`
	Sort        string            `json:"sort"`
	Status      *string           `json:"status"`
	Nature      *string           `json:"nature"`
	MinMessages int               `json:"min_messages"`
	Summary     *InventorySummary `json:"summary,omitempty"`
	Unattached  UnattachedInfo    `json:"unattached"`
	Lines       []InventoryLine   `json:"contacts"`
}

type InventoryPerson struct {
	ID   int64
	Slug string
	Name string
}

type InventoryFacts struct {
	OwnerID        int64 // 0 when no owner card exists
	Messages       []InventoryMessage
	MailRecipients map[int64][]int64
	ChannelMembers map[int64][]int64
	FreeMembers    map[int64]int
	People         []InventoryPerson
	TopicLabels    map[int64]string
	CaseTitles     map[int64]string
	ChannelTitles  map[int64]string
	HasFacts       map[int64]bool
	Trust          map[int64]string // the current trust level, absent when none
	TrustHidden    map[int64]bool   // a current level the reader is not shown (#930)
	Mandates       map[int64][]MandateRef
	FollowUp       map[int64][]FollowRef
	PersonTopics   map[int64][]string
	PersonCases    map[int64][]string
	PersonLinks    map[int64][]string
	Presentations  map[int64][]string
	Styles         []InventoryStyleRow
	GroupsOf       map[int64]map[int64]bool
}

// Sort "" reads as volume; nil floor and limit read as 1 and 100.
type InventoryView struct {
	Sort        string
	Status      string
	Nature      string
	MinMessages *int
	Limit       *int
	SummaryOnly bool
	Location    *time.Location
}

const (
	inventoryTopicsShown  = 6
	inventoryTitlesShown  = 5
	inventoryLinksShown   = 3
	inventoryPreviewWidth = 60
)

func BuildInventory(facts InventoryFacts, view InventoryView) InventoryResult {
	sortBy := view.Sort
	if sortBy == "" {
		sortBy = "volume"
	}
	minMessages := 1
	if view.MinMessages != nil {
		minMessages = *view.MinMessages
	}
	result := InventoryResult{Sort: sortBy, MinMessages: minMessages, Lines: []InventoryLine{}}
	if view.Status != "" {
		status := view.Status
		result.Status = &status
	}
	if view.Nature != "" {
		nature := view.Nature
		result.Nature = &nature
	}
	unattached := map[int64]*UnattachedChannel{}
	agg := AggregateInventory(facts.Messages, facts.MailRecipients, facts.ChannelMembers, facts.OwnerID,
		facts.FreeMembers, unattached)
	rows := make([]InventoryRow, 0, len(facts.People))
	lineOf := map[int64]InventoryLine{}
	for _, person := range facts.People {
		entry := agg[person.ID]
		if entry == nil {
			entry = NewInventoryEntry()
		}
		line := inventoryLine(facts, person, entry, view.Location)
		rows = append(rows, InventoryRow{
			PersonID: person.ID, Name: person.Name, Volume: entry.Volume(),
			LastISO: entry.lastISO(), ReceivedTotal: entry.ReceivedTotal(), SentTotal: entry.SentTotal(),
			Statuses: line.Statuses,
		})
		lineOf[person.ID] = line
	}
	filtered := FilterInventoryRows(rows, "", minMessages)
	result.Unattached = inventoryUnattached(unattached, facts.ChannelTitles)
	if view.SummaryOnly {
		summary := SummarizeInventory(filtered)
		result.Summary = &summary
		result.Total = len(filtered)
		return result
	}
	chosen := SortInventoryRows(FilterInventoryRows(filtered, view.Status, 0), sortBy)
	result.Total = len(chosen)
	limit := 100
	if view.Limit != nil {
		limit = *view.Limit
	}
	if limit > 0 && len(chosen) > limit {
		chosen = chosen[:limit]
	}
	for _, row := range chosen {
		result.Lines = append(result.Lines, lineOf[row.PersonID])
	}
	result.Shown = len(result.Lines)
	return result
}

// "" when there was no exchange.
func (e *InventoryEntry) lastISO() string {
	if e.HasLast {
		return e.Last
	}
	return ""
}

func inventoryLine(facts InventoryFacts, person InventoryPerson, entry *InventoryEntry, loc *time.Location) InventoryLine {
	pid := person.ID
	trust, trustKnown := facts.Trust[pid]
	hidden := facts.TrustHidden[pid]
	hasCard := facts.HasFacts[pid] || hidden || (trustKnown && trust != "" && trust != "a_qualifier")
	validation, own := inventoryStyleValidation(facts.Styles, pid, facts.GroupsOf[pid], entry.channelTypes())
	styleArg := validation
	if validation == "valide" && !own {
		styleArg = "valide_par_defaut"
	}
	mandateRefs := facts.Mandates[pid]
	if mandateRefs == nil {
		mandateRefs = []MandateRef{}
	}
	followRefs := facts.FollowUp[pid]
	if followRefs == nil {
		followRefs = []FollowRef{}
	}
	reasons := facts.Presentations[pid]
	presentedReasons := reasons
	if len(presentedReasons) == 0 {
		presentedReasons = []string{"never presented"}
	}
	var trustPtr *string
	statusTrust, statusKnown := trust, trustKnown
	if hidden { // set, and not to be asked about; the level is not said
		statusTrust, statusKnown = "", true
	}
	if trustKnown {
		value := trust
		trustPtr = &value
	}
	return InventoryLine{
		ID: pid, Slug: person.Slug, Name: person.Name,
		Received:   InventoryReceived{Mail: entry.ReceivedMail, Chat1a1: entry.ReceivedChat, Group: entry.ReceivedGroup, Total: entry.ReceivedTotal()},
		Sent:       InventorySent{Mail: entry.SentMail, Chat1a1: entry.SentChat, Total: entry.SentTotal()},
		SentGroups: entry.SentGroups,
		Volume:     entry.Volume(),
		First:      localISOOrNil(entry.First, loc), Last: localISOOrNil(entry.Last, loc),
		Channels: map[string]int{
			FamilyMail:    len(entry.ChannelIDs[FamilyMail]),
			FamilyChat1a1: len(entry.ChannelIDs[FamilyChat1a1]),
			FamilyGroup:   len(entry.ChannelIDs[FamilyGroup]),
		},
		ChannelTitles: inventoryChannelTitles(entry, facts.ChannelTitles),
		Topics:        inventoryTopics(entry, facts.TopicLabels, facts.CaseTitles, facts.PersonTopics[pid], facts.PersonCases[pid]),
		Links:         inventoryPreviews(facts.PersonLinks[pid], inventoryLinksShown),
		Card:          hasCard, Trust: trustPtr, Style: validation, OwnStyle: own,
		Mandate: mandateRefs, FollowUp: followRefs,
		PresentedToOwner: len(reasons) > 0, PresentationReasons: presentedReasons,
		Statuses: InventoryStatuses(hasCard, statusTrust, statusKnown, styleArg, len(mandateRefs) > 0, len(reasons) > 0),
	}
}

func (e *InventoryEntry) channelTypes() []string {
	types := []string{}
	for _, pair := range []struct{ kind, family string }{
		{ChannelTypeMail, FamilyMail}, {ChannelTypeChat1a1, FamilyChat1a1}, {ChannelTypeGroupChat, FamilyGroup},
	} {
		if len(e.ChannelIDs[pair.family]) > 0 {
			types = append(types, pair.kind)
		}
	}
	return types
}

func inventoryTopics(entry *InventoryEntry, topicLabels, caseTitles map[int64]string, personTopics, personCases []string) []string {
	counts := map[string]int{}
	for sid, n := range entry.TopicCounts {
		if label, ok := topicLabels[sid]; ok {
			counts[label] += n
		}
	}
	for did, n := range entry.CaseCounts {
		if title, ok := caseTitles[did]; ok {
			counts[inventoryCaseLabel(title)] += n
		}
	}
	for _, label := range personTopics {
		if _, ok := counts[label]; !ok {
			counts[label] = 0
		}
	}
	for _, title := range personCases {
		label := inventoryCaseLabel(title)
		if _, ok := counts[label]; !ok {
			counts[label] = 0
		}
	}
	labels := make([]string, 0, len(counts))
	for label := range counts {
		labels = append(labels, label)
	}
	sort.Slice(labels, func(i, j int) bool {
		if counts[labels[i]] != counts[labels[j]] {
			return counts[labels[i]] > counts[labels[j]]
		}
		return labels[i] < labels[j]
	})
	if len(labels) > inventoryTopicsShown {
		labels = labels[:inventoryTopicsShown]
	}
	return labels
}

func inventoryCaseLabel(title string) string { return fmt.Sprintf("case: %s", title) }

func inventoryChannelTitles(entry *InventoryEntry, channelTitles map[int64]string) []string {
	titleSet := map[string]bool{}
	for _, fam := range []string{FamilyMail, FamilyChat1a1, FamilyGroup} {
		for cid := range entry.ChannelIDs[fam] {
			if title, ok := channelTitles[cid]; ok && title != "" {
				titleSet[title] = true
			}
		}
	}
	titles := make([]string, 0, len(titleSet))
	for title := range titleSet {
		titles = append(titles, title)
	}
	sort.Strings(titles)
	return inventoryPreviews(titles, inventoryTitlesShown)
}

// Never nil.
func inventoryPreviews(labels []string, limit int) []string {
	out := []string{}
	for i, label := range labels {
		if i == limit {
			break
		}
		out = append(out, PreviewText(label, inventoryPreviewWidth))
	}
	return out
}

func inventoryUnattached(unattached map[int64]*UnattachedChannel, channelTitles map[int64]string) UnattachedInfo {
	ids := make([]int64, 0, len(unattached))
	for cid := range unattached {
		ids = append(ids, cid)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	detail := []UnattachedDetail{}
	ownerMessages := 0
	for _, cid := range ids {
		line := unattached[cid]
		ownerMessages += line.Messages
		var title *string
		if t, ok := channelTitles[cid]; ok && t != "" {
			preview := PreviewText(t, inventoryPreviewWidth)
			title = &preview
		}
		detail = append(detail, UnattachedDetail{Channel: cid, Title: title, OwnerMessages: line.Messages, Reason: line.Reason})
	}
	return UnattachedInfo{Channels: len(unattached), OwnerMessages: ownerMessages, Detail: detail}
}
