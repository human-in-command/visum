package core

import (
	"sort"
	"time"
)

const (
	ConversationSectionToHandle      = "to_handle"
	ConversationSectionFirstContacts = "first_contacts"
	ConversationSectionToConfirm     = "to_confirm"
	ConversationSectionToRead        = "to_read"
	ConversationSectionInformational = "informational"
	ConversationSectionHandled       = "handled"
)

const ConversationFirstContactCause = "first_contact"

var ConversationSections = []string{
	ConversationSectionToHandle, ConversationSectionFirstContacts,
	ConversationSectionToConfirm, ConversationSectionToRead,
}

var ConversationAllSections = []string{
	ConversationSectionToHandle, ConversationSectionFirstContacts,
	ConversationSectionToConfirm, ConversationSectionToRead,
	ConversationSectionInformational, ConversationSectionHandled,
}

var ConversationNoWaitTypes = []string{"notes", "agenda"} //nolint:misspell // stored channel types, shared with Python

func urgencyRank(urgency string) int {
	switch urgency {
	case "immediate":
		return 0
	case "point":
		return 1
	case "aucune": //nolint:misspell // stored urgency value, shared with Python
		return 2
	default:
		return 3
	}
}

func conversationStateRank(state string) (int, bool) {
	for i, known := range TriageStates {
		if known == state {
			return i, true
		}
	}
	return 0, false
}

// "" for a closed or unknown state.
func ConversationSectionOf(state string, toHandleCauses []string) string {
	if state == StateToHandle && len(toHandleCauses) > 0 {
		allFirst := true
		for _, cause := range toHandleCauses {
			if cause != ConversationFirstContactCause {
				allFirst = false
			}
		}
		if allFirst {
			return ConversationSectionFirstContacts
		}
	}
	switch state {
	case StateToHandle, StateToValidate:
		return ConversationSectionToHandle
	case StateToConfirm:
		return ConversationSectionToConfirm
	case StateToRead:
		return ConversationSectionToRead
	case StateInformational:
		return ConversationSectionInformational
	case StateHandledByOwner, StateHandledAuto:
		return ConversationSectionHandled
	default:
		return ""
	}
}

type ConversationMessage struct {
	ID          int64
	ChannelID   *int64
	ChannelType string
	ReceivedAt  string
	Urgency     string
}

type ConversationPair struct {
	Message   ConversationMessage
	State     string
	Cause     string
	CoveredBy *int64
}

type ConversationChannel struct {
	Title *string
	Type  string
}

type ConversationEntry struct {
	Conversation   *int64
	Title          *string
	ChannelType    string
	State          string
	Section        string
	Cause          string
	Messages       int
	IDs            []int64
	LastReceived   *string
	Oldest         *string
	Urgency        string
	FirstContact   bool
	ToValidateIDs  []int64
	CoveredByReply *int64
	ToConfirmIDs   []int64
}

type conversationBucket struct {
	key     *int64
	members []ConversationPair
}

func GroupConversations(pairs []ConversationPair, channels map[int64]ConversationChannel) []ConversationEntry {
	buckets := bucketConversationPairs(pairs)
	out := make([]ConversationEntry, 0, len(buckets))
	for _, bucket := range buckets {
		out = append(out, buildConversationEntry(bucket, channels))
	}
	return out
}

func bucketConversationPairs(pairs []ConversationPair) []conversationBucket {
	buckets := []conversationBucket{}
	indexOf := map[int64]int{}
	for _, pair := range pairs {
		if _, known := conversationStateRank(pair.State); !known || pair.State == StateClosed {
			continue
		}
		key := int64(0)
		if pair.Message.ChannelID != nil {
			key = *pair.Message.ChannelID
		}
		at, found := indexOf[key]
		if !found {
			at = len(buckets)
			indexOf[key] = at
			var bucketKey *int64
			if pair.Message.ChannelID != nil {
				v := *pair.Message.ChannelID
				bucketKey = &v
			}
			buckets = append(buckets, conversationBucket{key: bucketKey})
		}
		// A nil channel id groups with the other nil ones.
		buckets[at].members = append(buckets[at].members, pair)
	}
	return buckets
}

func buildConversationEntry(bucket conversationBucket, channels map[int64]ConversationChannel) ConversationEntry {
	state := strongestConversationState(bucket.members)
	ownSection := ConversationSectionOf(state, nil)
	leaders, causes := conversationLeadersAndCauses(bucket.members, ownSection)
	channel := lookupConversationChannel(bucket.key, channels)
	ctype := channel.Type
	if ctype == "" && len(leaders) > 0 {
		ctype = leaders[0].Message.ChannelType
	}
	ids, lastPtr, strongest := collectConversationMetrics(bucket.members, ownSection)
	oldestPtr := oldestLeaderTimestamp(leaders)
	toValidate, toConfirm, coveredBy := collectConversationFlags(bucket.members, state)
	cause := ""
	if len(leaders) > 0 {
		cause = leaders[0].Cause
	}
	return ConversationEntry{
		Conversation: bucket.key, Title: channel.Title, ChannelType: ctype, State: state,
		Section: ConversationSectionOf(state, causes), Cause: cause, Messages: len(leaders),
		IDs: ids, LastReceived: lastPtr, Oldest: oldestPtr, Urgency: strongest,
		FirstContact: allFirstContactCauses(causes), ToValidateIDs: toValidate,
		CoveredByReply: coveredBy, ToConfirmIDs: toConfirm,
	}
}

func strongestConversationState(members []ConversationPair) string {
	bestRank := len(TriageStates)
	state := ""
	for _, p := range members {
		if rank, _ := conversationStateRank(p.State); rank < bestRank {
			bestRank = rank
			state = p.State
		}
	}
	return state
}

func conversationLeadersAndCauses(members []ConversationPair, ownSection string) ([]ConversationPair, []string) {
	leaders := []ConversationPair{}
	causes := []string{}
	for _, p := range members {
		if ConversationSectionOf(p.State, nil) == ownSection {
			leaders = append(leaders, p)
		}
		if p.State == StateToHandle {
			causes = append(causes, p.Cause)
		}
	}
	sort.Slice(leaders, func(i, j int) bool {
		if urgencyRank(leaders[i].Message.Urgency) != urgencyRank(leaders[j].Message.Urgency) {
			return urgencyRank(leaders[i].Message.Urgency) < urgencyRank(leaders[j].Message.Urgency)
		}
		if leaders[i].Message.ReceivedAt != leaders[j].Message.ReceivedAt {
			return leaders[i].Message.ReceivedAt < leaders[j].Message.ReceivedAt
		}
		return leaders[i].Message.ID < leaders[j].Message.ID
	})
	return leaders, causes
}

func lookupConversationChannel(key *int64, channels map[int64]ConversationChannel) ConversationChannel {
	if key != nil && channels != nil {
		return channels[*key]
	}
	return ConversationChannel{}
}

func collectConversationMetrics(members []ConversationPair, ownSection string) ([]int64, *string, string) {
	ids := []int64{}
	lastReceived := ""
	strongest := ""
	for _, p := range members {
		if ConversationSectionOf(p.State, nil) == ownSection {
			ids = append(ids, p.Message.ID)
		}
		if p.Message.ReceivedAt > lastReceived {
			lastReceived = p.Message.ReceivedAt
		}
		if p.Message.Urgency != "" && (strongest == "" || urgencyRank(p.Message.Urgency) < urgencyRank(strongest)) {
			strongest = p.Message.Urgency
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if strongest == "" {
		strongest = "aucune" //nolint:misspell // stored urgency value, shared with Python
	}
	var lastPtr *string
	if lastReceived != "" {
		lastPtr = &lastReceived
	}
	return ids, lastPtr, strongest
}

func oldestLeaderTimestamp(leaders []ConversationPair) *string {
	oldest := ""
	for _, p := range leaders {
		if oldest == "" || p.Message.ReceivedAt < oldest {
			oldest = p.Message.ReceivedAt
		}
	}
	if oldest == "" {
		return nil
	}
	return &oldest
}

func collectConversationFlags(members []ConversationPair, state string) ([]int64, []int64, *int64) {
	toValidate := []int64{}
	toConfirm := []int64{}
	var coveredBy *int64
	for _, p := range members {
		if p.State == StateToValidate {
			toValidate = append(toValidate, p.Message.ID)
		}
		if p.State != StateToConfirm {
			continue
		}
		if p.CoveredBy != nil && (coveredBy == nil || *p.CoveredBy > *coveredBy) {
			v := *p.CoveredBy
			coveredBy = &v
		}
		if state != StateToConfirm {
			toConfirm = append(toConfirm, p.Message.ID)
		}
	}
	sort.Slice(toValidate, func(i, j int) bool { return toValidate[i] < toValidate[j] })
	sort.Slice(toConfirm, func(i, j int) bool { return toConfirm[i] < toConfirm[j] })
	return toValidate, toConfirm, coveredBy
}

func allFirstContactCauses(causes []string) bool {
	if len(causes) == 0 {
		return false
	}
	for _, cause := range causes {
		if cause != ConversationFirstContactCause {
			return false
		}
	}
	return true
}

func SortConversations(entries []ConversationEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if urgencyRank(entries[i].Urgency) != urgencyRank(entries[j].Urgency) {
			return urgencyRank(entries[i].Urgency) < urgencyRank(entries[j].Urgency)
		}
		oi, oj := "", ""
		if entries[i].Oldest != nil {
			oi = *entries[i].Oldest
		}
		if entries[j].Oldest != nil {
			oj = *entries[j].Oldest
		}
		if oi != oj {
			return oi < oj
		}
		var ci, cj int64
		if entries[i].Conversation != nil {
			ci = *entries[i].Conversation
		}
		if entries[j].Conversation != nil {
			cj = *entries[j].Conversation
		}
		return ci < cj
	})
}

func ConversationsBySection(entries []ConversationEntry, all bool) map[string][]ConversationEntry {
	names := ConversationSections
	if all {
		names = ConversationAllSections
	}
	out := map[string][]ConversationEntry{}
	for _, name := range names {
		out[name] = []ConversationEntry{}
	}
	for _, entry := range entries {
		if list, shown := out[entry.Section]; shown {
			out[entry.Section] = append(list, entry)
		}
	}
	for name := range out {
		SortConversations(out[name])
	}
	return out
}

func ConversationSectionCounts(entries []ConversationEntry) map[string]int {
	out := map[string]int{}
	for _, name := range ConversationAllSections {
		out[name] = 0
	}
	for _, entry := range entries {
		if _, known := out[entry.Section]; known {
			out[entry.Section]++
		}
	}
	return out
}

// Deadline counts are in working days.
type WaitingCase struct {
	CaseID      int64   `json:"case_id"`
	Title       string  `json:"title"`
	CaseState   string  `json:"case_state"`
	Deadline    *string `json:"deadline,omitempty"`
	WorkingDays *int    `json:"working_days,omitempty"`
}

// An unparseable deadline leaves the working-days count empty.
func WaitingCases(cases []CaseRow, state, nowISO string, loc *time.Location) []WaitingCase {
	chosen := []CaseRow{}
	for _, c := range cases {
		if c.State == state {
			chosen = append(chosen, c)
		}
	}
	sort.Slice(chosen, func(i, j int) bool {
		iNone := chosen[i].Deadline == ""
		jNone := chosen[j].Deadline == ""
		if iNone != jNone {
			return jNone
		}
		if chosen[i].Deadline != chosen[j].Deadline {
			return chosen[i].Deadline < chosen[j].Deadline
		}
		return chosen[i].ID < chosen[j].ID
	})
	out := []WaitingCase{}
	for _, c := range chosen {
		entry := WaitingCase{CaseID: c.ID, Title: c.Title, CaseState: c.State}
		if c.Deadline != "" {
			deadline := c.Deadline
			entry.Deadline = &deadline
			if days, err := WorkingDaysBetween(nowISO, c.Deadline, loc); err == nil {
				entry.WorkingDays = &days
			}
		}
		out = append(out, entry)
	}
	return out
}

type LastWordInput struct {
	ChannelID       int64
	Title           *string
	ChannelType     string
	Sender          *string
	ReceivedAt      *string
	MeetingResponse bool
	Mode            *string
}

type CaseDeadline struct {
	CaseID   *int64
	Deadline *string
}

type LastWordEntry struct {
	Conversation int64   `json:"conversation"`
	Title        *string `json:"title,omitempty"`
	ChannelType  string  `json:"channel_type"`
	LastWord     string  `json:"last_word"`
	Mode         *string `json:"mode,omitempty"`
	LastAt       *string `json:"last_at,omitempty"`
	SinceDays    *int    `json:"since_working_days,omitempty"`
	CaseID       *int64  `json:"case_id,omitempty"`
	CaseDeadline *string `json:"case_deadline,omitempty"`
	WorkingDays  *int    `json:"case_working_days,omitempty"`
}

func LastWordEntries(last []LastWordInput, sinceISO, nowISO string, loc *time.Location, deadlines map[int64]CaseDeadline) []LastWordEntry {
	out := []LastWordEntry{}
	for _, d := range last {
		entry, waiting := lastWordEntryOf(d, sinceISO, nowISO, loc)
		if !waiting {
			continue
		}
		if link, ok := deadlines[d.ChannelID]; ok {
			attachCaseDeadline(&entry, link, nowISO, loc)
		}
		out = append(out, entry)
	}
	sortLastWordEntries(out)
	return out
}

func lastWordSpeaker(d LastWordInput) (string, bool) {
	if d.MeetingResponse || d.Sender == nil {
		return "", false
	}
	switch *d.Sender {
	case "titulaire": //nolint:misspell // stored sender value, shared with Python
		return "owner", true
	case "assistant", "assistant_presume": //nolint:misspell // stored sender values, shared with Python
		return "assistant", true
	default:
		return "", false
	}
}

func lastWordEntryOf(d LastWordInput, sinceISO, nowISO string, loc *time.Location) (LastWordEntry, bool) {
	word, spoken := lastWordSpeaker(d)
	if !spoken || containsString(ConversationNoWaitTypes, d.ChannelType) {
		return LastWordEntry{}, false
	}
	received := ""
	if d.ReceivedAt != nil {
		received = *d.ReceivedAt
	}
	if sinceISO != "" && received < sinceISO {
		return LastWordEntry{}, false
	}
	entry := LastWordEntry{
		Conversation: d.ChannelID, Title: d.Title, ChannelType: d.ChannelType,
		LastWord: word, LastAt: d.ReceivedAt,
	}
	if word == "assistant" {
		entry.Mode = d.Mode
	}
	if received != "" {
		if days, err := WorkingDaysBetween(received, nowISO, loc); err == nil {
			entry.SinceDays = &days
		}
	}
	return entry, true
}

func attachCaseDeadline(entry *LastWordEntry, link CaseDeadline, nowISO string, loc *time.Location) {
	entry.CaseID = link.CaseID
	entry.CaseDeadline = link.Deadline
	if link.Deadline == nil || *link.Deadline == "" {
		return
	}
	if days, err := WorkingDaysBetween(nowISO, *link.Deadline, loc); err == nil {
		entry.WorkingDays = &days
	}
}

func sortLastWordEntries(entries []LastWordEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		li, lj := "", ""
		if entries[i].LastAt != nil {
			li = *entries[i].LastAt
		}
		if entries[j].LastAt != nil {
			lj = *entries[j].LastAt
		}
		if li != lj {
			return li < lj
		}
		return entries[i].Conversation < entries[j].Conversation
	})
}

// The first result is the unit of n: "min" under an hour, "h" under a day, else "d".
func ElapsedParts(iso, nowISO string) (string, int, error) {
	at, err := ParseUTC(iso)
	if err != nil {
		return "", 0, err
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", 0, err
	}
	seconds := now.Sub(at).Seconds()
	if seconds < 0 {
		seconds = 0
	}
	if seconds < 3600 {
		return "min", int(seconds / 60), nil
	}
	if seconds < 86400 {
		return "h", int(seconds / 3600), nil
	}
	return "d", int(seconds / 86400), nil
}
