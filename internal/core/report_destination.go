// Where the report of an automatic send goes, by the wake-up channel of the configuration: the owner's bridge thread in
// bridge mode, the self-notes chat in notes mode, and otherwise to the agent itself. In command and none modes no chat is
// tried: the composed text is handed back in the answer of the send, for the agent to pass on to the owner, so a report
// never fails on a provider that cannot take it. Pure: the caller hands the mode and the composed text.

package core

import "strings"

// The destinations of a report.
const (
	ReportToBridge = "bridge" // the owner's bridge thread
	ReportToNotes  = "notes"  // the owner's self-notes chat
	ReportToAgent  = "agent"  // relayed: the text goes back in the answer of the send
)

// ReportDestinationOf is where the report of a send goes for a `[notification] mode` already resolved. command and none
// relay to the agent; an unknown mode never reaches here (ResolveNotificationMode refuses it).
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

// ReportRelayText is the report text handed to the agent: the text the notes chat would have received, as plain text,
// with the mark the owner reads (the same trim and mark the notes writer applies).
func ReportRelayText(text string) string {
	return ApplyMark(strings.TrimSpace(text), MarkMarquee, nil)
}
