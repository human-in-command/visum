// The body of `brief --about` (`vue` of `assistant/services_propos.py`): what the subject is (people,
// topics), the conversations that say it, then the meetings, the traces and the rules, and the closest
// names when nothing says it.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"sort"

	"github.com/human-in-command/visum/internal/core"
)

// read is `vue` after the words are weighed.
func (r *aboutRun) read() (AboutResult, error) {
	result := AboutResult{Subject: r.subject}
	people, err := r.peopleNamed(r.subject)
	if err != nil {
		return result, err
	}
	topics, err := r.topicIDs()
	if err != nil {
		return result, err
	}
	if len(people) == 1 {
		r.personID = people[0].ID
	}
	found, err := r.messages()
	if err != nil {
		return result, err
	}
	sure := []int64{}
	if r.personID != 0 {
		if sure, err = r.ofPerson(); err != nil {
			return result, err
		}
	}
	ofTopics, err := r.ofTopics(topics)
	if err != nil {
		return result, err
	}
	sure = append(sure, ofTopics...)
	chosen, left, atCore := r.choose(found, sure)
	if r.personID != 0 {
		card, cerr := r.card(people[0])
		if cerr != nil {
			return result, cerr
		}
		result.Person = &card
	} else if len(people) > 0 {
		result.People = people[:min(len(people), core.ViewPeopleShown)]
	}
	result.Discussions = []AboutDiscussion{}
	for _, id := range chosen {
		discussion, derr := r.discussion(id, atCore[id], found, containsID(sure, id))
		if derr != nil {
			return result, derr
		}
		if discussion != nil {
			result.Discussions = append(result.Discussions, *discussion)
		}
	}
	sort.SliceStable(result.Discussions, func(i, j int) bool {
		return lastAt(result.Discussions[i]) > lastAt(result.Discussions[j])
	})
	if left > 0 {
		result.MoreDiscussions = r.more(left)
	}
	return r.readRest(result, found, topics)
}

// readRest reads the automated senders, the meetings, the traces and the rules, and settles the
// answer: found, or the closest names.
func (r *aboutRun) readRest(result AboutResult, found aboutFound, topics []int64) (AboutResult, error) {
	var more *string
	result.Automated, more = cutAbout(found.automated, core.ViewShortList, r)
	result.MoreAutomated = more
	meetings, moreMeetings, err := r.meetings()
	if err != nil {
		return result, err
	}
	result.Meetings, result.MoreMeetings = meetings, moreMeetings
	traces, err := r.traces()
	if err != nil {
		return result, err
	}
	result.Traces, result.MoreTraces = cutAbout(traces, core.ViewTraceLines, r)
	rules, err := r.rules(topics)
	if err != nil {
		return result, err
	}
	result.Rules, result.MoreRules = cutAbout(rules, core.ViewRulesShown, r)
	result.Found = result.Person != nil || len(result.People) > 0 || len(result.Discussions) > 0 ||
		len(result.Automated) > 0 || len(result.Meetings) > 0 || len(result.Traces) > 0 || len(result.Rules) > 0
	if result.Found {
		return result, nil
	}
	return r.nothingFound(result, found)
}

// nothingFound adds what helps when nothing says the subject (`vue`): the names that look like it, the
// people it may be, and the messages closest in meaning.
func (r *aboutRun) nothingFound(result AboutResult, found aboutFound) (AboutResult, error) {
	names, err := r.knownNames()
	if err != nil {
		return result, err
	}
	result.CloseNames = core.CloseNames(r.subject, names)
	similar, err := r.similarPeople(result.CloseNames)
	if err != nil {
		return result, err
	}
	result.People = similar
	for _, near := range found.nearby {
		line, lerr := r.messageLine(near.id, 0, nil)
		if lerr != nil {
			return result, lerr
		}
		channel := r.scope.channels[near.channel]
		result.Nearby = append(result.Nearby, AboutNearby{AboutMessage: line, Title: channel.Title, Conversation: near.channel})
	}
	return result, nil
}

// choose is the conversations to show, how many are left out, and the ones shown at more length.
func (r *aboutRun) choose(found aboutFound, sure []int64) ([]int64, int, map[int64]bool) {
	bySearch := []int64{}
	seen := map[int64]bool{}
	for _, m := range found.said {
		if !seen[m.channel] {
			seen[m.channel] = true
			bySearch = append(bySearch, m.channel)
		}
	}
	ordered := append([]aboutSaid{}, found.said...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].receivedAt > ordered[j].receivedAt })
	recent := []int64{}
	seenRecent := map[int64]bool{}
	for _, m := range ordered {
		if !seenRecent[m.channel] {
			seenRecent[m.channel] = true
			recent = append(recent, m.channel)
		}
	}
	for _, id := range r.sortedVisibleDesc() {
		channel := r.scope.channels[id]
		title := ""
		if channel.Title != nil {
			title = *channel.Title
		}
		if !seen[id] && !found.aside[id] && r.said(title) {
			seen[id] = true
			bySearch = append(bySearch, id)
		}
	}
	chosen, left := core.ChooseConversations(sure, bySearch, recent)
	direct := []int64{}
	for _, id := range sure {
		if r.personID != 0 && r.scope.channels[id].Type == "chat_1a1" {
			direct = append(direct, id)
		}
	}
	foundChannels := []int64{}
	if r.personID == 0 {
		for _, m := range found.said {
			foundChannels = append(foundChannels, m.channel)
		}
	}
	atCore := map[int64]bool{}
	for _, id := range core.AtCore(chosen, foundChannels, direct) {
		atCore[id] = true
	}
	return chosen, left, atCore
}

// more is the "and N more" line.
func (r *aboutRun) more(n int) *string {
	text := r.opts.Translator.M("msg.services_vues.more", core.IntParam("n", int64(n)))
	return &text
}

// cutAbout cuts a list at its maximum and counts what is left, as `_liste` does.
func cutAbout[T any](items []T, maximum int, r *aboutRun) ([]T, *string) {
	cut, left := core.CutList(items, maximum)
	if left == 0 {
		return cut, nil
	}
	return cut, r.more(left)
}

func lastAt(d AboutDiscussion) string {
	if len(d.Messages) == 0 {
		return ""
	}
	return d.Messages[len(d.Messages)-1].AtLocal
}

func containsID(ids []int64, id int64) bool {
	for _, other := range ids {
		if other == id {
			return true
		}
	}
	return false
}
