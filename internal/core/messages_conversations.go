// `to-handle` by conversation (ported from `assistant/noyau/conversations.py`), pure: the shared triage
// list gives one derived state per open message; here they are grouped by conversation, one entry per
// conversation in sections, so one busy group no longer floods the list. The state of a conversation is
// the strongest of its messages; the order inside a section is the most urgent, then the oldest waiting.

package core

import (
	"sort"
	"time"
)

// The conversation sections, in the English keys of the public surface.
const (
	ConversationSectionToHandle      = "to_handle"
	ConversationSectionFirstContacts = "first_contacts"
	ConversationSectionToConfirm     = "to_confirm"
	ConversationSectionToRead        = "to_read"
	ConversationSectionInformational = "informational"
	ConversationSectionHandled       = "handled"
)

// The first-contact cause of a message to handle.
const ConversationFirstContactCause = "first_contact"

// ConversationSections are the shown sections; ConversationAllSections adds the hidden ones.
var ConversationSections = []string{
	ConversationSectionToHandle, ConversationSectionFirstContacts,
	ConversationSectionToConfirm, ConversationSectionToRead,
}

var ConversationAllSections = []string{
	ConversationSectionToHandle, ConversationSectionFirstContacts,
	ConversationSectionToConfirm, ConversationSectionToRead,
	ConversationSectionInformational, ConversationSectionHandled,
}

// ConversationNoWaitTypes are the channel types that never await a reply.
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

// ConversationSectionOf is the section of a conversation from its state and the causes of its
// to-handle messages. "" for a closed or unknown state.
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

// ConversationMessage is one message as the grouping reads it.
type ConversationMessage struct {
	ID          int64
	ChannelID   *int64
	ChannelType string
	ReceivedAt  string
	Urgency     string
}

// ConversationPair is a message with its derived processing state.
type ConversationPair struct {
	Message   ConversationMessage
	State     string
	Cause     string
	CoveredBy *int64
}

// ConversationChannel is the channel row a group reads its title and type from.
type ConversationChannel struct {
	Title *string
	Type  string
}

// ConversationEntry is one conversation of the grouped list.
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

// GroupConversations is one entry per conversation from the shared list's pairs. Closed messages are
// left out. The leading messages are the ones of the entry's own section.
func GroupConversations(pairs []ConversationPair, channels map[int64]ConversationChannel) []ConversationEntry {
	type member struct {
		pair ConversationPair
	}
	buckets := []struct {
		key     *int64
		members []member
	}{}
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
			buckets = append(buckets, struct {
				key     *int64
				members []member
			}{key: bucketKey})
		}
		// An absent channel id groups with the other absent ones, as the reference groups by None.
		buckets[at].members = append(buckets[at].members, member{pair: pair})
	}
	out := []ConversationEntry{}
	for _, bucket := range buckets {
		bestRank := len(TriageStates)
		state := ""
		for _, m := range bucket.members {
			if rank, _ := conversationStateRank(m.pair.State); rank < bestRank {
				bestRank = rank
				state = m.pair.State
			}
		}
		ownSection := ConversationSectionOf(state, nil)
		leaders := []ConversationPair{}
		causes := []string{}
		for _, m := range bucket.members {
			if ConversationSectionOf(m.pair.State, nil) == ownSection {
				leaders = append(leaders, m.pair)
			}
			if m.pair.State == StateToHandle {
				causes = append(causes, m.pair.Cause)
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
		var channel ConversationChannel
		if bucket.key != nil && channels != nil {
			channel = channels[*bucket.key]
		}
		ctype := channel.Type
		if ctype == "" && len(leaders) > 0 {
			ctype = leaders[0].Message.ChannelType
		}
		ids := []int64{}
		lastReceived := ""
		oldest := ""
		strongest := ""
		for _, m := range bucket.members {
			p := m.pair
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
		for _, p := range leaders {
			if oldest == "" || p.Message.ReceivedAt < oldest {
				oldest = p.Message.ReceivedAt
			}
		}
		if strongest == "" {
			strongest = "aucune" //nolint:misspell // stored urgency value, shared with Python
		}
		toValidate := []int64{}
		toConfirm := []int64{}
		var coveredBy *int64
		for _, m := range bucket.members {
			p := m.pair
			if p.State == StateToValidate {
				toValidate = append(toValidate, p.Message.ID)
			}
			if p.State == StateToConfirm {
				if p.CoveredBy != nil && (coveredBy == nil || *p.CoveredBy > *coveredBy) {
					v := *p.CoveredBy
					coveredBy = &v
				}
				if state != StateToConfirm {
					toConfirm = append(toConfirm, p.Message.ID)
				}
			}
		}
		sort.Slice(toValidate, func(i, j int) bool { return toValidate[i] < toValidate[j] })
		sort.Slice(toConfirm, func(i, j int) bool { return toConfirm[i] < toConfirm[j] })
		firstContact := len(causes) > 0
		for _, cause := range causes {
			if cause != ConversationFirstContactCause {
				firstContact = false
			}
		}
		var lastPtr, oldestPtr *string
		if lastReceived != "" {
			lastPtr = &lastReceived
		}
		if oldest != "" {
			oldestPtr = &oldest
		}
		cause := ""
		if len(leaders) > 0 {
			cause = leaders[0].Cause
		}
		out = append(out, ConversationEntry{
			Conversation: bucket.key, Title: channel.Title, ChannelType: ctype, State: state,
			Section: ConversationSectionOf(state, causes), Cause: cause, Messages: len(leaders),
			IDs: ids, LastReceived: lastPtr, Oldest: oldestPtr, Urgency: strongest,
			FirstContact: firstContact, ToValidateIDs: toValidate, CoveredByReply: coveredBy,
			ToConfirmIDs: toConfirm,
		})
	}
	return out
}

// SortConversations orders a section: the most urgent first, then the oldest waiting message, then the
// conversation id.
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

// ConversationsBySection is {section: [conversations sorted]} for every section shown. Without all,
// the hidden sections are left out.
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

// ConversationSectionCounts is the number of conversations per section, every section present.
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

// WaitingCase is one case waiting for someone, with its deadline in working days when it has one.
type WaitingCase struct {
	CaseID      int64   `json:"case_id"`
	Title       string  `json:"title"`
	CaseState   string  `json:"case_state"`
	Deadline    *string `json:"deadline,omitempty"`
	WorkingDays *int    `json:"working_days,omitempty"`
}

// WaitingCases is the cases in state, the nearest deadline first, then by id. An unparseable deadline
// keeps its working-days count empty.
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

// LastWordInput is the last message of a conversation.
type LastWordInput struct {
	ChannelID       int64
	Title           *string
	ChannelType     string
	Sender          *string
	ReceivedAt      *string
	MeetingResponse bool
	Mode            *string
}

// CaseDeadline is the case a conversation is attached to, for the waiting reminder.
type CaseDeadline struct {
	CaseID   *int64
	Deadline *string
}

// LastWordEntry is one conversation where the last word is the owner's or the assistant's.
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

// LastWordEntries is the conversations whose last message is the owner's or the assistant's, received
// at sinceISO or after, oldest last word first. A meeting answer awaits nothing.
func LastWordEntries(last []LastWordInput, sinceISO, nowISO string, loc *time.Location, deadlines map[int64]CaseDeadline) []LastWordEntry {
	out := []LastWordEntry{}
	for _, d := range last {
		if d.MeetingResponse {
			continue
		}
		if d.Sender == nil {
			continue
		}
		word := ""
		switch *d.Sender {
		case "titulaire": //nolint:misspell // stored sender value, shared with Python
			word = "owner"
		case "assistant", "assistant_presume": //nolint:misspell // stored sender values, shared with Python
			word = "assistant"
		default:
			continue
		}
		if containsString(ConversationNoWaitTypes, d.ChannelType) {
			continue
		}
		received := ""
		if d.ReceivedAt != nil {
			received = *d.ReceivedAt
		}
		if sinceISO != "" && received < sinceISO {
			continue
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
		if link, ok := deadlines[d.ChannelID]; ok {
			entry.CaseID = link.CaseID
			entry.CaseDeadline = link.Deadline
			if link.Deadline != nil && *link.Deadline != "" {
				if days, err := WorkingDaysBetween(nowISO, *link.Deadline, loc); err == nil {
					entry.WorkingDays = &days
				}
			}
		}
		out = append(out, entry)
	}
	sort.SliceStable(out, func(i, j int) bool {
		li, lj := "", ""
		if out[i].LastAt != nil {
			li = *out[i].LastAt
		}
		if out[j].LastAt != nil {
			lj = *out[j].LastAt
		}
		if li != lj {
			return li < lj
		}
		return out[i].Conversation < out[j].Conversation
	})
	return out
}

// ElapsedParts is how long ago an instant was: ("min", n) under an hour, ("h", n) under a day, else ("d", n).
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
