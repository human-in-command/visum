package core

import (
	"strings"
	"testing"
)

func TestRegisterVerdictTable(t *testing.T) {
	answers := []string{AnswerValidatedAsIs, AnswerCorrected, AnswerRefused, AnswerNoFollowUp, ""}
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
	note := DraftAnnotationNote(5, "chat_1a1", latest, loc, nil)
	if !strings.Contains(note, "draft 5 is older than the last answer (owner, 2026-01-01T12:00+01:00)") {
		t.Fatalf("the single-chat note, owner named in English and hour local: %s", note)
	}
	group := DraftAnnotationNote(5, "chat_groupe", latest, loc, nil)
	if !strings.Contains(group, "someone answered for the owner in this group after draft 5") {
		t.Fatalf("the group note concludes nothing: %s", group)
	}
}

func TestDraftReplyNoteTranslations(t *testing.T) {
	loc := parisZone(t)
	for _, c := range []struct{ lang, by, channel, want string }{
		{"en", "titulaire", "chat_1a1", "draft 5 is older than the last answer (owner, 2026-01-01T12:00+01:00). To put it away: `visum proposal drop 5`"},
		{"en", "assistant", "canal_equipe", "someone answered for the owner in this group after draft 5 (assistant, 2026-01-01T12:00+01:00). If it is no longer wanted: `visum proposal drop 5`"},
		{"fr", "titulaire", "chat_1a1", "le brouillon 5 est plus ancien que la dernière réponse (titulaire, 2026-01-01T12:00+01:00). Pour le ranger : `visum proposal drop 5`"},
		{"fr", "assistant", "chat_groupe", "quelqu'un a répondu pour le titulaire dans ce groupe après le brouillon 5 (assistant, 2026-01-01T12:00+01:00). S'il n'a plus lieu d'être : `visum proposal drop 5`"},
	} {
		tr, err := NewTranslator(c.lang)
		if err != nil {
			t.Fatal(err)
		}
		reply := DraftReply{By: c.by, At: "2026-01-01T11:00:00Z"}
		if got := DraftAnnotationNote(5, c.channel, reply, loc, tr); got != c.want {
			t.Errorf("%s/%s: got %q, want %q", c.lang, c.channel, got, c.want)
		}
	}
}
