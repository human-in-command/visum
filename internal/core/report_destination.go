// In command and none modes no chat is tried: the text goes back in the send's answer,
// so a report never fails on a provider that cannot take it.

package core

import "strings"

const (
	ReportToBridge = "bridge"
	ReportToNotes  = "notes"
	ReportToAgent  = "agent"
)

func ReportDestinationOf(mode string) string {
	switch mode {
	case "bridge":
		return ReportToBridge
	case "notes":
		return ReportToNotes
	default:
		return ReportToAgent
	}
}

func ReportRelayText(text string) string {
	return ApplyMark(strings.TrimSpace(text), MarkMarquee, nil)
}
