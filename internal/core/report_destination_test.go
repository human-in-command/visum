package core

import "testing"

func TestReportDestinationFollowsTheMode(t *testing.T) {
	for mode, want := range map[string]string{
		"bridge":  ReportToBridge,
		"notes":   ReportToNotes,
		"command": ReportToAgent,
		"none":    ReportToAgent,
	} {
		if got := ReportDestinationOf(mode); got != want {
			t.Errorf("mode %s: destination %q, want %q", mode, got, want)
		}
	}
}

func TestReportRelayTextIsTheNotesChatText(t *testing.T) {
	const composed = "  Report of send 7\nto the owner.  \n"
	// The notes chat receives the trimmed text with its mark, as plain text: the relayed text is the same bytes.
	want := ApplyMark("Report of send 7\nto the owner.", MarkMarquee, nil)
	if got := ReportRelayText(composed); got != want {
		t.Errorf("relayed text %q, want %q", got, want)
	}
}
