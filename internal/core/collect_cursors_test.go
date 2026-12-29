package core

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPassKindLabelAndSections(t *testing.T) {
	for _, tc := range []struct {
		name  string
		opts  PassOptions
		kind  string
		label string
		secs  int
	}{
		{"full", PassOptions{}, PassKindComplete, "m365", 12},
		{"mails", PassOptions{WithoutTeams: true}, PassKindMails, "m365", 4},
		{"chats", PassOptions{TeamsOnly: true}, PassKindChats, "m365:teams", 8},
		{"notes", PassOptions{NotesOnly: true}, PassKindNotes, "m365:teams", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind := PassKind(tc.opts)
			if kind != tc.kind {
				t.Fatalf("PassKind = %q, want %q", kind, tc.kind)
			}
			if got := PassLabel("m365", kind); got != tc.label {
				t.Fatalf("PassLabel = %q, want %q", got, tc.label)
			}
			if got := CursorSectionsForPass(kind); len(got) != tc.secs {
				t.Fatalf("len(CursorSectionsForPass) = %d (%v), want %d", len(got), got, tc.secs)
			}
		})
	}
}

func TestParseCursorValue(t *testing.T) {
	if got := ParseCursorValue(nil); len(got) != 0 {
		t.Fatalf("nil row = %+v, want empty", got)
	}
	if got := ParseCursorValue(&CursorRow{Value: "  \t "}); len(got) != 0 {
		t.Fatalf("blank row = %+v, want empty", got)
	}
	if got := ParseCursorValue(&CursorRow{Value: "{invalid"}); len(got) != 0 {
		t.Fatalf("invalid json = %+v, want empty", got)
	}
	if got := ParseCursorValue(&CursorRow{Value: "null"}); len(got) != 0 {
		t.Fatalf("null json = %+v, want empty", got)
	}
	got := ParseCursorValue(&CursorRow{Value: `{"v":2,"mails_vus":["a"],"notes":{"c1":"t1"}}`})
	if string(got["v"]) != "2" || string(got["mails_vus"]) != `["a"]` || string(got["notes"]) != `{"c1":"t1"}` {
		t.Fatalf("parsed = %+v", got)
	}
}

func TestMergeCursors(t *testing.T) {
	current := ConnectorCursors{
		"mails_vus":               json.RawMessage(`["m-old"]`),
		"chats":                   json.RawMessage(`{"c1":"old"}`),
		"canaux_equipe_incomplet": json.RawMessage(`true`),
		"limites_signalees":       json.RawMessage(`["cap-a","cap-b"]`),
	}
	fresh := ConnectorCursors{
		"mails_vus":               json.RawMessage(`["m-new"]`),
		"chats":                   json.RawMessage(`{"c1":"new"}`),
		"canaux_equipe":           json.RawMessage(`{"t1":"tok"}`),
		"canaux_equipe_incomplet": json.RawMessage(`false`),
		"v":                       json.RawMessage(`3`),
		"limites_signalees":       json.RawMessage(`["cap-b","cap-c"]`),
	}
	merged := MergeCursors(current, fresh, []string{"chats", "canaux_equipe", "canaux_equipe_incomplet"})
	if string(merged["mails_vus"]) != `["m-old"]` {
		t.Errorf("untouched mails_vus overwritten: %s", merged["mails_vus"])
	}
	if string(merged["chats"]) != `{"c1":"new"}` {
		t.Errorf("chats = %s, want new", merged["chats"])
	}
	if _, stillIncomplete := merged["canaux_equipe_incomplet"]; stillIncomplete {
		t.Errorf("expected canaux_equipe_incomplet to be cleared when falsy and team cursor present")
	}
	if string(merged["v"]) != "3" {
		t.Errorf("v = %s, want 3", merged["v"])
	}
	if string(merged["limites_signalees"]) != `["cap-a","cap-b","cap-c"]` {
		t.Errorf("limites_signalees = %s", merged["limites_signalees"])
	}
	fresh["chats"][0] = 'X'
	if string(merged["chats"]) != `{"c1":"new"}` {
		t.Errorf("merged aliased caller fresh slice: %s", merged["chats"])
	}
	current["mails_vus"][0] = 'Y'
	if string(merged["mails_vus"]) != `["m-old"]` {
		t.Errorf("merged aliased caller current slice: %s", merged["mails_vus"])
	}

	defaultV := MergeCursors(ConnectorCursors{}, ConnectorCursors{}, nil)
	if string(defaultV["v"]) != "1" {
		t.Errorf("default v = %s, want 1", defaultV["v"])
	}
}

func TestCursorsAfterErrorsRollbackAndMalformed(t *testing.T) {
	previous := ConnectorCursors{
		"chats":         json.RawMessage(`{"c1":"prev1"}`),
		"canaux_equipe": json.RawMessage(`{"c1":"prev-team"}`),
		"mails_vus":     json.RawMessage(`["a","b"]`),
		"agenda":        json.RawMessage(`{"e1":"prev-ev"}`),
	}
	next := ConnectorCursors{
		"chats":         json.RawMessage(`{"c1":"next1","c2":"next2","c3":"next3"}`),
		"canaux_equipe": json.RawMessage(`{"c1":"next-team","c2":"ok-team"}`),
		"notes":         json.RawMessage(`{"c1":"seeded"}`),
		"mails_vus":     json.RawMessage(`["a","b","c"]`),
		"agenda":        json.RawMessage(`{"e1":"next-ev","e2":"new-ev","e3":"ok-ev"}`),
	}
	got := CursorsAfterErrors(previous, next, []string{"c1", "c2"}, []string{"b"}, []string{"e1", "e2"})
	if _, hasNotes := got["notes"]; hasNotes {
		t.Errorf("expected seeded notes cursor to be dropped when absent before: %s", got["notes"])
	}
	var chats map[string]string
	if err := json.Unmarshal(got["chats"], &chats); err != nil {
		t.Fatalf("unmarshal chats: %v", err)
	}
	if !reflect.DeepEqual(chats, map[string]string{"c1": "next1", "c3": "next3"}) {
		t.Errorf("chats = %+v", chats)
	}
	var mails []string
	if err := json.Unmarshal(got["mails_vus"], &mails); err != nil {
		t.Fatalf("unmarshal mails_vus: %v", err)
	}
	if !reflect.DeepEqual(mails, []string{"a", "c"}) {
		t.Errorf("mails_vus = %+v", mails)
	}
	var agenda map[string]string
	if err := json.Unmarshal(got["agenda"], &agenda); err != nil {
		t.Fatalf("unmarshal agenda: %v", err)
	}
	if !reflect.DeepEqual(agenda, map[string]string{"e1": "prev-ev", "e3": "ok-ev"}) {
		t.Errorf("agenda = %+v", agenda)
	}

	malformed := CursorsAfterErrors(
		ConnectorCursors{"notes": json.RawMessage(`{"c1":"old"}`)},
		ConnectorCursors{"chats": json.RawMessage(`not-json`), "notes": json.RawMessage(`{"c1":"new"}`)},
		[]string{"c1"}, nil, nil,
	)
	if string(malformed["chats"]) != "not-json" {
		t.Errorf("malformed chats modified: %s", malformed["chats"])
	}
	if string(malformed["notes"]) != `{"c1":"old"}` {
		t.Errorf("existing notes not rolled back: %s", malformed["notes"])
	}
}

func TestAfterForNoteRead(t *testing.T) {
	if got := AfterForNoteRead("db-cursor", json.RawMessage(`["fallback"]`)); got != "db-cursor" {
		t.Errorf("lastInDB = %q, want db-cursor", got)
	}
	if got := AfterForNoteRead("", json.RawMessage(`["note-cursor","extra"]`)); got != "note-cursor" {
		t.Errorf("noteCursor = %q, want note-cursor", got)
	}
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`[]`), json.RawMessage(`null`), json.RawMessage(`not-json`), json.RawMessage(`[123]`)} {
		if got := AfterForNoteRead("", raw); got != "" {
			t.Errorf("raw=%s got=%q, want empty", raw, got)
		}
	}
}
