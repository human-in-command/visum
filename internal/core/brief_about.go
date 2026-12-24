// Visum gathers; the agent sorts, so nothing here scores by meaning.

package core

import (
	"regexp"
	"sort"
	"strings"
)

const (
	AboutSearched        = 200 // messages the search returns
	AboutPersonDays      = 60
	AboutMeetingDays     = 30
	AboutMessagesFew     = 5
	AboutMessagesMany    = 2
	AboutWordsMany       = 30
	AboutOneWayThreads   = 3 // unanswered mails, in as many conversations: an automated sender
	AboutHistoryMessages = 30
)

func AboutSaid(words *WeightedWords, composites []*regexp.Regexp) func(string) bool {
	return func(text string) bool {
		if words.Part(text) < ViewTopicWordWeight {
			return false
		}
		folded := WithoutAccent(text)
		for _, pattern := range composites {
			if !pattern.MatchString(folded) {
				return false
			}
		}
		return true
	}
}

type AboutPerson struct {
	ID    int64
	Names []string
}

func AboutPeopleNamed(subject string, people []AboutPerson) []int64 {
	wanted := WithoutAccent(subject)
	words := strings.Fields(strings.ReplaceAll(wanted, "-", " "))
	exact := []int64{}
	partial := []int64{}
	for _, person := range people {
		folded := make([]string, 0, len(person.Names))
		for _, name := range person.Names {
			if name != "" {
				folded = append(folded, WithoutAccent(name))
			}
		}
		if aboutNameIn(folded, wanted) {
			exact = append(exact, person.ID)
			continue
		}
		for _, name := range folded {
			if wordsHeld(words, strings.Fields(strings.ReplaceAll(name, "-", " "))) {
				partial = append(partial, person.ID)
				break
			}
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return partial
}

func aboutNameIn(list []string, wanted string) bool {
	for _, item := range list {
		if item == wanted {
			return true
		}
	}
	return false
}

func wordsHeld(wanted, held []string) bool {
	set := map[string]bool{}
	for _, word := range held {
		set[word] = true
	}
	for _, word := range wanted {
		if !set[word] {
			return false
		}
	}
	return true
}

func AboutSimilarIDs(ids []int64) []int64 {
	last := map[int64]int{}
	for i, id := range ids {
		last[id] = i
	}
	unique := make([]int64, 0, len(last))
	for id := range last {
		unique = append(unique, id)
	}
	sort.Slice(unique, func(i, j int) bool { return last[unique[i]] < last[unique[j]] })
	if len(unique) > ViewShortList {
		unique = unique[:ViewShortList]
	}
	return unique
}
