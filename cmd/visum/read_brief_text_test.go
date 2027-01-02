package main

import (
	"reflect"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestBriefCollectedSourcesSinglePass(t *testing.T) {
	lines := []store.BriefSourceLine{
		{Connector: "gmail", AtLocal: strPtr("2026-12-27T18:14:00+01:00")},
		{Connector: "whatsapp:teams", AtLocal: strPtr("2026-12-27T18:15:00+01:00")},
	}
	got := briefCollectedSources(lines)
	want := []string{"gmail 27/12 18:14", "whatsapp 27/12 18:15"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestBriefCollectedSourcesTwoPassesKeepsOlderTime(t *testing.T) {
	older := "2026-12-27T17:30:00+01:00"
	newer := "2026-12-27T18:14:00+01:00"

	got1 := briefCollectedSources([]store.BriefSourceLine{
		{Connector: "whatsapp:teams", AtLocal: strPtr(newer)},
		{Connector: "gmessages:teams", AtLocal: strPtr(older)},
		{Connector: "whatsapp", AtLocal: strPtr(older)},
	})
	want1 := []string{"whatsapp 27/12 17:30", "gmessages 27/12 17:30"}
	if !reflect.DeepEqual(got1, want1) {
		t.Fatalf("order 1: got %v, want %v", got1, want1)
	}

	got2 := briefCollectedSources([]store.BriefSourceLine{
		{Connector: "whatsapp", AtLocal: strPtr(older)},
		{Connector: "whatsapp:teams", AtLocal: strPtr(newer)},
	})
	want2 := []string{"whatsapp 27/12 17:30"}
	if !reflect.DeepEqual(got2, want2) {
		t.Fatalf("order 2: got %v, want %v", got2, want2)
	}
}

func TestBriefCollectedSourcesNilAtLocalStaysDash(t *testing.T) {
	got := briefCollectedSources([]store.BriefSourceLine{
		{Connector: "gmessages:teams", AtLocal: strPtr("2026-12-27T18:14:00+01:00")},
		{Connector: "gmessages", AtLocal: nil},
	})
	want := []string{"gmessages -"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestBriefPointScreenLinesOwnerLastWordBefore(t *testing.T) {
	title := "Project alpha"
	conv := int64(10)
	base := store.BriefPointLine{
		Conversation: &conv,
		Title:        &title,
		State:        core.StateToHandle,
		Messages:     1,
		LastMessage: store.BriefMessageLine{
			ID:      42,
			Author:  "Daniel",
			AtLocal: "2027-01-01T09:00:00+01:00",
			Excerpt: "Can we check?",
		},
	}

	for _, tc := range []struct {
		lang       string
		ownerName  string
		wantBefore string
		wantAfter  string
	}{
		{
			lang:       core.LangEnglish,
			ownerName:  "Owner",
			wantBefore: "     #1 Owner, 26/12 14:00 (earlier, before #42) : Previous note",
			wantAfter:  "     #43 Owner, 01/01 10:00 : Handled",
		},
		{
			lang:       core.LangFrench,
			ownerName:  "Titulaire",
			wantBefore: "     #1 Titulaire, 26/12 14:00 (antérieur, avant #42) : Previous note",
			wantAfter:  "     #43 Titulaire, 01/01 10:00 : Handled",
		},
	} {
		tr := mustCmdTranslator(t, tc.lang)

		earlier := base
		earlier.OwnerLastWord = &store.BriefMessageLine{
			ID:      1,
			Author:  tc.ownerName,
			AtLocal: "2026-12-26T14:00:00+01:00",
			Excerpt: "Previous note",
		}
		earlier.OwnerLastWordBefore = true
		linesBefore := briefPointScreenLines(earlier, tr)
		if len(linesBefore) < 3 || linesBefore[2] != tc.wantBefore {
			t.Errorf("%s earlier: got %q, want %q", tc.lang, linesBefore, tc.wantBefore)
		}

		after := base
		after.State = core.StateToConfirm
		after.OwnerLastWord = &store.BriefMessageLine{
			ID:      43,
			Author:  tc.ownerName,
			AtLocal: "2027-01-01T10:00:00+01:00",
			Excerpt: "Handled",
		}
		after.OwnerLastWordBefore = false
		linesAfter := briefPointScreenLines(after, tr)
		if len(linesAfter) < 3 || linesAfter[2] != tc.wantAfter {
			t.Errorf("%s after: got %q, want %q", tc.lang, linesAfter, tc.wantAfter)
		}

		sameBefore := earlier
		sameAfter := earlier
		sameAfter.OwnerLastWordBefore = false
		jsonBefore, err1 := core.EncodeJSON(core.Translate(briefPointValue(sameBefore), tr), false)
		jsonAfter, err2 := core.EncodeJSON(core.Translate(briefPointValue(sameAfter), tr), false)
		if err1 != nil || err2 != nil || jsonBefore != jsonAfter {
			t.Errorf("%s JSON must stay identical: %v / %v\nbefore: %s\nafter:  %s", tc.lang, err1, err2, jsonBefore, jsonAfter)
		}
	}
}
