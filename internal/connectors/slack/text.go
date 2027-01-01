package slack

import (
	"cmp"
	"regexp"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

var (
	markPattern    = regexp.MustCompile(`<[^<>]*>`)
	mentionPattern = regexp.MustCompile(`<@([A-Za-z0-9_-]+)[|>]`)
)

func renderText(raw string, people map[string]core.SourcePerson, channelName func(string) string) string {
	var out strings.Builder
	last := 0
	for _, span := range markPattern.FindAllStringIndex(raw, -1) {
		out.WriteString(mrkdwnDecoder.Replace(raw[last:span[0]]))
		out.WriteString(renderMark(raw[span[0]+1:span[1]-1], people, channelName))
		last = span[1]
	}
	out.WriteString(mrkdwnDecoder.Replace(raw[last:]))
	return out.String()
}

func renderMark(mark string, people map[string]core.SourcePerson, channelName func(string) string) string {
	target, label, _ := strings.Cut(mark, "|")
	label = mrkdwnDecoder.Replace(label)
	switch {
	case strings.HasPrefix(target, "@"):
		id := target[1:]
		return "@" + strings.TrimPrefix(cmp.Or(people[id].Name, label, id), "@")
	case strings.HasPrefix(target, "#"):
		id := target[1:]
		if label == "" && channelName != nil {
			label = channelName(id)
		}
		return "#" + cmp.Or(label, id)
	case strings.HasPrefix(target, "!subteam^"):
		return "@" + strings.TrimPrefix(cmp.Or(label, strings.TrimPrefix(target, "!subteam^")), "@")
	case strings.HasPrefix(target, "!date^"):
		return cmp.Or(label, "<"+mark+">")
	case target == "!channel" || target == "!here" || target == "!everyone":
		return "@" + target[1:]
	case strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") ||
		strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "tel:"):
		address := mrkdwnDecoder.Replace(target)
		bare := strings.TrimPrefix(strings.TrimPrefix(address, "mailto:"), "tel:")
		if label == "" || label == address || label == bare {
			return bare
		}
		return label + " (" + address + ")"
	default:
		return mrkdwnDecoder.Replace("<" + mark + ">")
	}
}

func mentionedIDs(msgs []slackMessage) []string {
	var ids []string
	for _, msg := range msgs {
		for _, match := range mentionPattern.FindAllStringSubmatch(msg.Text, -1) {
			ids = append(ids, match[1])
		}
	}
	return ids
}
