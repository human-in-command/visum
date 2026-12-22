// Pure unit tests of the decision log readings: verdicts, accuracy, and the draft note.
package core

import (
	"strings"
	"testing"
)

func TestRegisterVerdictTable(t *testing.T) {
	answers := []string{AnswerValidatedAsIs, AnswerCorrected, AnswerRefused, AnswerNoFollowUp, ""}
	// One row per judgment, one verdict per answer above.
	rows := []struct {
		judgment string
		want     [5]string
	}{
		{"oui", [5]string{VerdictRight, VerdictTooBold, VerdictTooBold, VerdictToObserve, VerdictToObserve}},
		{"non", [5]string{VerdictRight, VerdictRight, VerdictRight, VerdictToObserve, VerdictToObserve}},
		{"OUI", [5]string{VerdictRight, VerdictTooBold, VerdictTooBold, VerdictToObserve, VerdictToObserve}},
		{"maybe", [5]string{VerdictToObserve, VerdictToObserve, VerdictToObserve, VerdictToObserve, VerdictToObserve}},
		{"", [5]string{VerdictToObserve, VerdictToObserve, VerdictToObserve, VerdictToObserve, VerdictToObserve}},
	}
	for _, row := range rows {
		for i, answer := range answers {
			if got := RegisterVerdict(row.judgment, answer); got != row.want[i] {
				t.Errorf("judgment %q answer %q: got %q want %q", row.judgment, answer, got, row.want[i])
			}
		}
	}
}

func TestRegisterAccuracyFigure(t *testing.T) {
	if got := RegisterAccuracy(2, 1); got == nil || *got != 0.67 {
		t.Fatalf("two right of three judged: %v", got)
	}
	if got := RegisterAccuracy(0, 0); got != nil {
		t.Fatalf("nothing judged, no figure: %v", got)
	}
	if got := RegisterAccuracy(1, 0); got == nil || *got != 1 {
		t.Fatalf("one of one: %v", got)
	}
}

func TestDraftReplyNote(t *testing.T) {
	replies := []DraftReply{
		{By: "assistant", At: "2026-01-01T09:00:00Z"},
		{By: "titulaire", At: "2026-01-01T11:00:00Z"}, //nolint:misspell // stored sender shared with Python
		{By: "assistant", At: "2026-01-01T08:00:00Z"},
	}
	latest, found := LatestDraftReply(replies, "2026-01-01T10:00:00Z")
	if !found || latest.At != "2026-01-01T11:00:00Z" {
		t.Fatalf("the latest later reply: %+v %v", latest, found)
	}
	if _, found := LatestDraftReply(replies, "2026-01-02T10:00:00Z"); found {
		t.Fatal("nothing written after that draft")
	}
	loc := parisZone(t)
	note := DraftAnnotationNote(5, "chat_1a1", latest, loc)
	if !strings.Contains(note, "draft 5 is older than the last answer (owner, 2026-01-01T12:00+01:00)") {
		t.Fatalf("the single-chat note, owner named in English and hour local: %s", note)
	}
	group := DraftAnnotationNote(5, "chat_groupe", latest, loc)
	if !strings.Contains(group, "someone answered for the owner in this group after draft 5") {
		t.Fatalf("the group note concludes nothing: %s", group)
	}
}
