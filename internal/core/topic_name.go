package core

import (
	"slices"
	"strings"
	"unicode"
)

type TopicName struct{ Slug, Label, Perimeter string }

func foldTopicName(text string) string {
	var b strings.Builder
	for _, r := range text {
		lower := unicode.ToLower(r)
		switch folded, ok := foldedLetters[lower]; {
		case lower >= 0x300 && lower <= 0x36f:
		case ok:
			b.WriteString(folded)
		case lower == '-' || lower == '_' || unicode.IsSpace(lower):
			b.WriteByte(' ')
		default:
			b.WriteRune(lower)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func TopicNamedLoosely(ref string, topics []TopicName) (int, bool) {
	key := foldTopicName(ref)
	if key == "" {
		return 0, false
	}
	var matches []int
	for i, topic := range topics {
		if foldTopicName(topic.Slug) == key || foldTopicName(topic.Label) == key {
			matches = append(matches, i)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	return strictestReserved(matches, topics)
}

func TopicOfSameName(topics []TopicName) int {
	all := make([]int, len(topics))
	for i := range topics {
		all[i] = i
	}
	i, _ := strictestReserved(all, topics)
	return i
}

func strictestReserved(matches []int, topics []TopicName) (int, bool) {
	for _, scope := range []string{topicNotToHandle, topicOwnerOnly} {
		if i := slices.IndexFunc(matches, func(m int) bool { return topics[m].Perimeter == scope }); i >= 0 {
			return matches[i], true
		}
	}
	return 0, false
}
