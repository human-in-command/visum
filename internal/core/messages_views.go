// What the brief views keep of what they read (ported from `assistant/noyau/vues.py`), pure: first words,
// the cut lists, a failing source, why a case shows today, the words around a hit, close names, the
// conversations chosen for a topic, and whose exchanges a meeting shows. Visum gathers; the agent sorts.

package core

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// The brief view sizes of the reference.
const (
	ViewResemblance          = 0.75
	ViewOpenPoints           = 8
	ViewShortList            = 3
	ViewWaitingConversations = 5
	ViewMeetingsOfDay        = 12
	ViewRulesShown           = 5
	ViewCasesShown           = 5
	ViewUrgencies            = 8
	ViewFailingPasses        = 3
	ViewPeopleShown          = 6
	ViewAttendeesShown       = 12
	ViewWords                = 40
	ViewOwnerWords           = 25
	ViewNearMessages         = 5
	ViewNearDays             = 7
	ViewOtherDays            = 30
	ViewTopicWordWeight      = 0.6
	ViewDiscussions          = 5
	ViewBestOfFound          = 2
	ViewTraceLines           = 4
	ViewFewConversations     = 2
)

// The reasons a case shows in the day view, most urgent first.
const (
	CaseReasonLate    = "late"
	CaseReasonToday   = "today"
	CaseReasonWaiting = "waiting"
)

// ViewCaseReasons is that order.
var ViewCaseReasons = []string{CaseReasonLate, CaseReasonToday, CaseReasonWaiting}

// FirstWords is the first n words of a text on one line, with an ellipsis when there are more. A text
// already cut in that shape is returned as written.
func FirstWords(text string, n int) string {
	if n <= 0 {
		n = ViewWords
	}
	words := strings.Fields(text)
	if len(words) == n+1 && words[len(words)-1] == "…" { //nolint:misspell // the ellipsis mark of a cut text
		return strings.Join(words, " ")
	}
	shown := words
	more := ""
	if len(words) > n {
		shown = words[:n]
		more = " …" //nolint:misspell // the ellipsis mark of a cut text
	}
	return strings.Join(shown, " ") + more
}

// IsSourceFailing reports whether a source is failing: its last passes (latest first) all ended in an
// error that is not a mere warning.
func IsSourceFailing(errors []string, warningPrefix string) bool {
	if len(errors) < ViewFailingPasses {
		return false
	}
	for _, e := range errors {
		if e == "" || strings.HasPrefix(e, warningPrefix) {
			return false
		}
	}
	return true
}

// CaseReason is why an open case is seen today, from the local dates as rendered: "late", "today" or
// "waiting" for the owner; "" when it is not. The deadline and now are local ISO strings; only their
// dates are compared.
func CaseReason(state, deadlineLocal, nowLocal string) string {
	if deadlineLocal != "" && len(deadlineLocal) >= 10 && len(nowLocal) >= 10 {
		if deadlineLocal[:10] <= nowLocal[:10] {
			if deadlineLocal[:10] == nowLocal[:10] {
				return CaseReasonToday
			}
			return CaseReasonLate
		}
	}
	if state == "attente_titulaire" { //nolint:misspell // stored case state, shared with Python
		return CaseReasonWaiting
	}
	return ""
}

// WordsAround is n words of a text around the first place where holds(words) is true, the beginning when
// it holds nowhere.
func WordsAround(text string, holds func(string) bool, n int) string {
	words := strings.Fields(text)
	if n <= 0 {
		n = ViewWords
	}
	for i := 0; i <= max(0, len(words)-n); i++ {
		window := words[i:min(len(words), i+n)]
		if holds != nil && holds(strings.Join(window, " ")) {
			start := 0
			if i > 0 {
				start = min(i+n/3, max(0, len(words)-n))
			}
			prefix := ""
			if start > 0 {
				prefix = "… " //nolint:misspell // the ellipsis mark of a windowed excerpt
			}
			return prefix + FirstWords(strings.Join(words[start:], " "), n)
		}
	}
	return FirstWords(text, n)
}

// CloseNames is the names that look like text, three at most, closest first: a name misheard or
// misspelt. The name itself and each of its long words are tried, accentless.
func CloseNames(text string, names []string) []string {
	want := WithoutAccent(text)
	scores := map[string]float64{}
	for _, name := range names {
		folded := WithoutAccent(name)
		candidates := []string{folded}
		for _, word := range nameWordRuns(folded) {
			if utf8.RuneCountInString(word) >= 4 {
				candidates = append(candidates, word)
			}
		}
		for _, candidate := range candidates {
			if score := NameProximity(want, candidate); score >= ViewResemblance {
				if score > scores[candidate] {
					scores[candidate] = score
				}
			}
		}
	}
	out := make([]string, 0, len(scores))
	for name := range scores {
		out = append(out, name)
	}
	sort.Slice(out, func(i, j int) bool {
		if scores[out[i]] != scores[out[j]] {
			return scores[out[i]] > scores[out[j]]
		}
		return out[i] < out[j]
	})
	if len(out) > ViewShortList {
		out = out[:ViewShortList]
	}
	return out
}

// nameWordRuns splits a folded name into its word runs.
func nameWordRuns(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return !(r == '_' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
}

// ChooseConversations is the conversations to show for a topic and how many are left out: those known to
// be about it, then of those the search found the best and the ones that said it last.
func ChooseConversations(known, found, recent []int64) ([]int64, int) {
	known = dedupeIDs(known)
	foundSet := map[int64]bool{}
	for _, id := range known {
		foundSet[id] = true
	}
	foundKept := []int64{}
	for _, id := range dedupeIDs(found) {
		if !foundSet[id] {
			foundKept = append(foundKept, id)
		}
	}
	order := append([]int64{}, foundKept[:min(ViewBestOfFound, len(foundKept))]...)
	inFound := map[int64]bool{}
	for _, id := range foundKept {
		inFound[id] = true
	}
	for _, id := range recent {
		if inFound[id] {
			order = append(order, id)
		}
	}
	order = append(order, foundKept...)
	combined := dedupeIDs(append(append([]int64{}, known...), order...))
	shown, left := CutList(combined, ViewDiscussions)
	return shown, left
}

func dedupeIDs(ids []int64) []int64 {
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

// AtCore is the conversations shown at more length: all of them when they are few, else the ones holding
// half of the found messages, and the direct ones with the person asked about.
func AtCore(chosen, foundPerMessage, direct []int64) []int64 {
	if len(chosen) <= ViewFewConversations {
		return append([]int64{}, chosen...)
	}
	directSet := map[int64]bool{}
	for _, id := range direct {
		directSet[id] = true
	}
	counts := map[int64]int{}
	for _, id := range foundPerMessage {
		counts[id]++
	}
	out := []int64{}
	for _, id := range chosen {
		if directSet[id] || (len(foundPerMessage) > 0 && counts[id]*2 >= len(foundPerMessage)) {
			out = append(out, id)
		}
	}
	return out
}

// OrderAttendees is the people of a meeting in the order their exchanges are shown: the organiser, then
// those with something open, then the others as listed.
func OrderAttendees(present []int64, organizer *int64, open map[int64]bool) []int64 {
	ordered := dedupeIDs(present)
	sort.SliceStable(ordered, func(i, j int) bool {
		iOrganizer := organizer != nil && ordered[i] == *organizer
		jOrganizer := organizer != nil && ordered[j] == *organizer
		if iOrganizer != jOrganizer {
			return iOrganizer
		}
		return open[ordered[i]] && !open[ordered[j]]
	})
	return ordered
}

// MeetingMessage is one message as the meeting view reads it.
type MeetingMessage struct {
	ID         int64
	ReceivedAt string
	FromOwner  bool
	Direct     bool
}

// LatestMeetingMessages is the messages to show of someone, oldest first, since the bound at most and
// never one already seen. For a close person: the last five of each side, those of their own chat first.
// Otherwise the last one, whoever wrote it.
func LatestMeetingMessages(messages []MeetingMessage, close bool, sinceISO string, seen map[int64]bool) []MeetingMessage {
	filtered := []MeetingMessage{}
	for _, m := range messages {
		if seen[m.ID] {
			continue
		}
		if sinceISO != "" && m.ReceivedAt < sinceISO {
			continue
		}
		filtered = append(filtered, m)
	}
	if !close {
		if len(filtered) == 0 {
			return []MeetingMessage{}
		}
		return []MeetingMessage{filtered[len(filtered)-1]}
	}
	keptIDs := map[int64]bool{}
	for _, side := range []bool{false, true} {
		sideMessages := []MeetingMessage{}
		for _, m := range filtered {
			if m.FromOwner == side {
				sideMessages = append(sideMessages, m)
			}
		}
		sort.SliceStable(sideMessages, func(i, j int) bool {
			return !sideMessages[i].Direct && sideMessages[j].Direct
		})
		for _, m := range sideMessages[max(0, len(sideMessages)-ViewNearMessages):] {
			keptIDs[m.ID] = true
		}
	}
	out := []MeetingMessage{}
	for _, m := range filtered {
		if keptIDs[m.ID] {
			out = append(out, m)
		}
	}
	return out
}
