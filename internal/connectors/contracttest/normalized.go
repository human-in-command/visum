// What a value an adapter gives must look like: the collection stores it as it is, so a local hour, an unknown type or
// a message without a reference has to be seen here.

package contracttest

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

// NormalizationProblems is how a value given by a read breaks the normalized formats. A value of another type than
// those of the read port has nothing to check.
func NormalizationProblems(value any) []string {
	switch read := value.(type) {
	case core.Collection:
		return collectionProblems(read)
	case core.SourceMessage:
		return messageProblems(read)
	case []core.SourceMessage:
		return eachProblem(read, messageProblems)
	case core.SourceEvent:
		return eventProblems(read)
	case []core.SourceEvent:
		return eachProblem(read, eventProblems)
	case []core.SourceFile:
		return eachProblem(read, fileProblems)
	case core.ConnectorRights:
		return instantProblems("rights.expires_at", read.ExpiresAt, true)
	}
	return nil
}

func eachProblem[T any](values []T, check func(T) []string) []string {
	problems := []string{}
	for _, value := range values {
		problems = append(problems, check(value)...)
	}
	return problems
}

// instantProblems checks an instant: UTC ISO, to the second, as the store writes it.
func instantProblems(field, text string, optional bool) []string {
	if text == "" && optional {
		return nil
	}
	if instant, err := core.ParseUTC(text); err != nil || core.ToUTCISO(instant) != text {
		return []string{fmt.Sprintf("%s is not a UTC ISO instant: %q", field, text)}
	}
	return nil
}

func messageProblems(message core.SourceMessage) []string {
	problems := instantProblems("message.received_at", message.ReceivedAt, false)
	if message.Ref == "" || message.ChannelRef == "" {
		problems = append(problems, fmt.Sprintf("message %q of channel %q: a reference is missing", message.Ref, message.ChannelRef))
	}
	if size := utf8.RuneCountInString(message.Body); size > core.SourceBodyMaxRunes {
		problems = append(problems, fmt.Sprintf("message %s: a body of %d characters, %d at most", message.Ref, size, core.SourceBodyMaxRunes))
	}
	if !slices.Contains([]string{"", core.SourceClassPrimary, core.SourceClassOther}, message.SourceClass) {
		problems = append(problems, fmt.Sprintf("message %s: unknown source class %q", message.Ref, message.SourceClass))
	}
	if !slices.Contains([]string{"", "request", "cancel"}, message.MeetingType) {
		problems = append(problems, fmt.Sprintf("message %s: unknown meeting type %q", message.Ref, message.MeetingType))
	}
	if len(message.Attachments) > 0 && !message.HasAttachments {
		problems = append(problems, fmt.Sprintf("message %s: attachments it says it does not have", message.Ref))
	}
	for _, recipient := range message.Recipients {
		if recipient.Role != "to" && recipient.Role != "cc" {
			problems = append(problems, fmt.Sprintf("message %s: unknown recipient role %q", message.Ref, recipient.Role))
		}
	}
	problems = append(problems, eachProblem(message.Attachments, fileProblems)...)
	return append(problems, eachProblem(message.Images, fileProblems)...)
}

func fileProblems(file core.SourceFile) []string {
	if file.ID == "" || file.Size < 0 {
		return []string{fmt.Sprintf("file %q: no id, or a negative size", file.Name)}
	}
	return nil
}

func eventProblems(event core.SourceEvent) []string {
	problems := []string{}
	if event.Ref == "" {
		problems = append(problems, "an event without a reference")
	}
	problems = append(problems, instantProblems("event.start", event.Start, false)...)
	problems = append(problems, instantProblems("event.end", event.End, false)...)
	problems = append(problems, instantProblems("event.modified_at", event.ModifiedAt, true)...)
	if !slices.Contains([]string{core.EventNew, core.EventModified, core.EventUnchanged}, event.Change) {
		problems = append(problems, fmt.Sprintf("event %s: unknown change %q", event.Ref, event.Change))
	}
	return problems
}

func collectionProblems(collection core.Collection) []string {
	problems := append(eachProblem(collection.Messages, messageProblems), eachProblem(collection.Events, eventProblems)...)
	channels := map[string]bool{}
	for _, channel := range collection.Channels {
		if channel.Ref == "" || channels[channel.Ref] {
			problems = append(problems, fmt.Sprintf("channel %q: no reference, or given twice", channel.Ref))
		}
		if !slices.Contains(core.StyleChannelTypes, channel.Type) {
			problems = append(problems, fmt.Sprintf("channel %s: unknown type %q", channel.Ref, channel.Type))
		}
		channels[channel.Ref] = true
	}
	previous := ""
	for _, message := range collection.Messages {
		if !channels[message.ChannelRef] {
			problems = append(problems, fmt.Sprintf("message %s: its channel %s is not collected", message.Ref, message.ChannelRef))
		}
		if message.ReceivedAt < previous {
			problems = append(problems, fmt.Sprintf("message %s: the messages are not sorted by instant", message.Ref))
		}
		previous = message.ReceivedAt
	}
	for section, cursor := range collection.Cursors {
		if !json.Valid(cursor) {
			problems = append(problems, fmt.Sprintf("cursor %s is not JSON", section))
		}
	}
	if len(collection.FailedSections) > 0 && len(collection.Warnings) == 0 {
		problems = append(problems, "a section failed and no warning tells it")
	}
	return problems
}
