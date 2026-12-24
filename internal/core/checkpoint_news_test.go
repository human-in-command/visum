package core

import "testing"

func TestALaterCheckpointWakesForNewsOnly(t *testing.T) {
	tr := mustTranslator(t, "en")
	waiting := CheckpointBacklog{NotUrgent: 2, FollowUpsDue: 1}
	for name, c := range map[string]struct {
		news   *CheckpointBacklog
		detail string // "" for no wake-up
	}{
		"first of the day": {nil, "13h checkpoint: non_urgent=2, due_retries=1"},
		"nothing new":      {&CheckpointBacklog{}, ""},
		"a new message": {&CheckpointBacklog{NotUrgent: 1},
			"13h checkpoint: new non_urgent=1 (waiting in all: non_urgent=2, due_retries=1)"},
		"a send to report": {&CheckpointBacklog{Reports: 1},
			"13h checkpoint: new auto_send_reports=1 (waiting in all: non_urgent=2, due_retries=1)"},
		"a follow-up due": {&CheckpointBacklog{FollowUpsDue: 1},
			"13h checkpoint: new due_retries=1 (waiting in all: non_urgent=2, due_retries=1)"},
	} {
		backlog := waiting
		backlog.New = c.news
		got := ""
		if wakeup := checkpointWakeup(WakeupState{Checkpoint: "13h", Backlog: backlog}, tr); wakeup != nil {
			got = wakeup.Detail
		}
		if got != c.detail {
			t.Errorf("%s: got %q, want %q", name, got, c.detail)
		}
	}
}

func TestOnlyASeenCheckpointAgesAConversation(t *testing.T) {
	const shown = "2026-01-05T08:00:00Z"
	for name, c := range map[string]struct {
		acknowledged, followUp, cursor string
		seen                           bool
	}{
		"nobody opened it":           {},
		"read":                       {acknowledged: "2026-01-05T08:10:00Z", seen: true},
		"read before this joined it": {acknowledged: "2026-01-05T07:00:00Z"},
		"wake-up closed":             {followUp: "nothing", seen: true},
		"checkpoint closed after":    {cursor: "2026-01-05T09:00:00Z", seen: true},
		"checkpoint closed before":   {cursor: "2026-01-04T17:00:00Z"},
	} {
		if got := ReadingSeen(shown, c.acknowledged, c.followUp, c.cursor); got != c.seen {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
