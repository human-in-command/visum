// The pure rules of `brief --about` (ported from `assistant/noyau/vues.py` and the helpers of
// `assistant/services_propos.py`): what a text must say to be about the subject, which people a name
// designates, which one the unknown subject may be a misspelling of, and how the conversations found
// are ordered. Visum gathers; the agent sorts, so nothing here scores by meaning.

package core

import (
	"regexp"
	"sort"
	"strings"
)

// The sizes of the about view of the reference.
const (
	AboutSearched        = 200 // messages the search gives, before they are gathered by conversation
	AboutPersonDays      = 60  // a conversation of a person counts by itself when they wrote in it since
	AboutMeetingDays     = 30  // the window of the meetings, either side of now
	AboutMessagesFew     = 5   // messages of a conversation shown at the core
	AboutMessagesMany    = 2   // messages of a conversation shown beside the core
	AboutWordsMany       = 30  // words of a message beside the core
	AboutOneWayThreads   = 3   // mails nobody answered, in as many conversations: an automated sender
	AboutHistoryMessages = 30  // messages read of a conversation
)

// AboutSaid builds the test of the reference: a text says the subject when it holds at least the
// threshold of the weight of its words and every hyphenated name of the subject, whatever its spelling.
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

// AboutPerson is one person a subject may name: the id and every spelling the person goes by (the name,
// the slug, the aliases).
type AboutPerson struct {
	ID    int64
	Names []string
}

// AboutPeopleNamed is the people the subject names (`_personnes`): the ones with exactly this name, else
// the ones whose name, slug or alias holds all its words. The order of the input is kept.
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

// wordsHeld reports whether every wanted word stands among the held words.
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

// AboutSimilarIDs is the people shown when nothing says the subject (`vue`): ordered by the position of
// their last appearance in the list, at most ViewShortList of them.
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
