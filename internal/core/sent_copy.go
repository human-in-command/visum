package core

import (
	"regexp"
	"strings"
)

const sentTextMinLength = 20

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

type SentCandidate struct {
	SendID, MessageID    int64
	SentText, Mark, Body string
	Movable              bool
}

func SentCopies(pairs []SentCandidate) []int64 {
	sends, copies := map[int64]int{}, map[int64]int{}
	matched := []SentCandidate{}
	skeleton := func(text, mark string) string {
		return EchoSkeleton(UnescapeHTML(htmlTagPattern.ReplaceAllString(MailMarkdownHTML(text, mark), " ")))
	}
	for _, p := range pairs {
		markText := ""
		if p.Mark == MarkMarquee {
			markText = DefaultMarkText
		}
		if len([]rune(skeleton(p.SentText, ""))) < sentTextMinLength ||
			!strings.HasPrefix(EchoSkeleton(p.Body), skeleton(p.SentText, markText)) {
			continue
		}
		matched = append(matched, p)
		sends[p.SendID]++
		copies[p.MessageID]++
	}
	out := []int64{}
	for _, p := range matched {
		if p.Movable && sends[p.SendID] == 1 && copies[p.MessageID] == 1 {
			out = append(out, p.MessageID)
		}
	}
	return out
}
