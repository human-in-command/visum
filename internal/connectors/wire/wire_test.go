package wire

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestFieldReaders(t *testing.T) {
	obj := map[string]any{"a": "", "b": nil, "c": " kept ", "n": json.Number("12"), "z": json.Number("0")}
	if got := FirstField(obj, "a", "b", "c"); got != " kept " {
		t.Fatalf("FirstField skipped nothing: %v", got)
	}
	if FirstField(obj, "a", "b", "missing") != nil || FirstNonNil(nil, 3, 4) != 3 || MapField(nil, "x") != nil {
		t.Fatal("nil handling")
	}
	if String(obj["c"]) != "kept" || RawString(obj["c"]) != " kept " || RawString(nil) != "" {
		t.Fatal("string readers")
	}
	for in, want := range map[any]bool{true: true, json.Number("2"): true, json.Number("0"): false, "TRUE": true, "1": true, "no": false, nil: false} {
		if Bool(in) != want {
			t.Fatalf("Bool(%v) != %v", in, want)
		}
	}
	if n := Int64(json.Number("7")); n == nil || *n != 7 {
		t.Fatal("Int64 number")
	}
	if n := Int(" 9 "); n == nil || *n != 9 || Int(true) != nil || Int(json.Number("4294967296")) != nil || Int64(json.Number("4294967296")) == nil || Int64("x") != nil || Int64(nil) != nil {
		t.Fatal("Int / Int64 text and refusals")
	}
	if !IsZeroOrEmpty(nil) || !IsZeroOrEmpty("") || !IsZeroOrEmpty(obj["z"]) || IsZeroOrEmpty(obj["n"]) {
		t.Fatal("IsZeroOrEmpty")
	}
}

func TestDecodeJSONIsStrict(t *testing.T) {
	if v, ok := DecodeJSON([]byte(`{"n": 1}`)); !ok || v.(map[string]any)["n"] != json.Number("1") {
		t.Fatalf("valid object: %v %v", v, ok)
	}
	for _, bad := range []string{``, `<html>`, `{"a":`, `{} {}`, `{} x`} {
		if _, ok := DecodeJSON([]byte(bad)); ok {
			t.Fatalf("expected %q to be unreadable", bad)
		}
	}
	if got := ToObjects([]any{map[string]any{"k": 1}, "x", nil}); len(got) != 1 {
		t.Fatalf("ToObjects: %v", got)
	}
}

func TestTextHelpers(t *testing.T) {
	if got := TruncateRunes(strings.Repeat("é", 10), 4); got != "éééé" {
		t.Fatalf("TruncateRunes: %q", got)
	}
	if TruncateRunes("abc", 0) != "abc" || TruncateRunes("abc", 5) != "abc" {
		t.Fatal("TruncateRunes keeps a short text and a zero limit whole")
	}
	for _, in := range []string{"../../etc/passwd", `C:\dir\.hidden.txt`, "a\x00b\nc", "", "..."} {
		if got := SafeFileName(in); strings.ContainsAny(got, "/\\\x00\n") || got == "" {
			t.Fatalf("SafeFileName(%q) = %q", in, got)
		}
	}
	if SafeFileName("../../etc/passwd") != "passwd" || SafeFileName("...") != "attachment" {
		t.Fatal("SafeFileName keeps the last element only")
	}
	if !IsAllDigits("0123") || IsAllDigits("") || IsAllDigits("12a") {
		t.Fatal("IsAllDigits")
	}
	for _, bad := range []string{"a/b", `a\b`, "a..b", "a b", "a?b", "a#b", "a%2fb", "a\x01b", "x\u00a0y"} {
		if !HasUnsafeRefChars(bad) {
			t.Fatalf("expected %q to be unsafe", bad)
		}
	}
	if HasUnsafeRefChars("33639980002@s.whatsapp.net") || HasUnsafeRefChars("thread_1-A.b:c") {
		t.Fatal("a plain reference is safe")
	}
	if got := QuotePath("33639980002@s.whatsapp.net"); got != "33639980002%40s.whatsapp.net" {
		t.Fatalf("QuotePath: %q", got)
	}
	if got := QuotePath("a b/c~d_e-f.g:é"); got != "a%20b%2Fc~d_e-f.g%3A%C3%A9" {
		t.Fatalf("QuotePath unreserved set: %q", got)
	}
}

func TestPeopleAndCursors(t *testing.T) {
	owner := core.SourcePerson{Phone: "+33639980001", MessagingID: "x:1"}
	dup := core.SourcePerson{Phone: "+33639980009", MessagingID: "x:1", Name: "dup"}
	nameless := core.SourcePerson{Name: "no key"}
	got := MergePeople([]core.SourcePerson{owner}, []core.SourcePerson{dup, nameless, nameless})
	if len(got) != 3 || got[0] != owner || PersonKey(got[1]) != "" {
		t.Fatalf("MergePeople: %+v", got)
	}
	base := core.ConnectorCursors{"mail": json.RawMessage(`"keep"`)}
	next, err := SetChatCursors(base, map[string]int{"c": 1})
	if err != nil || string(next["v"]) != "1" || string(next["chats"]) != `{"c":1}` || string(next["mail"]) != `"keep"` {
		t.Fatalf("SetChatCursors: %v %v", next, err)
	}
	if _, has := base["chats"]; has {
		t.Fatal("the base cursors are copied, never changed")
	}

	type testCursor struct {
		TS   string   `json:"ts,omitempty"`
		Seen []string `json:"vus,omitempty"`
	}
	norm := func(k string) string { return strings.TrimPrefix(k, "gm:") }
	for name, raw := range map[string]json.RawMessage{
		"nil":       nil,
		"null":      json.RawMessage(`null`),
		"array":     json.RawMessage(`[]`),
		"malformed": json.RawMessage(`{bad`),
	} {
		gotCursors, initial := ParseChatCursors[testCursor](core.ConnectorCursors{"chats": raw}, norm)
		if !initial || len(gotCursors) != 0 {
			t.Fatalf("%s: expected initial empty map, got %+v initial=%v", name, gotCursors, initial)
		}
	}
	empty, initial := ParseChatCursors[testCursor](core.ConnectorCursors{"chats": json.RawMessage(`{}`)}, norm)
	if initial || len(empty) != 0 {
		t.Fatalf("empty object is not initial: %+v initial=%v", empty, initial)
	}
	mixed := json.RawMessage(`{"gm:c1":{"ts":"2026-01-15T09:00:00Z","vus":["gm:m1"]},"gm:bad":"str","gm:nil":null,"gm:num":{"ts":123},"gm:":{"ts":"2026-01-15T09:00:00Z"}}`)
	kept, initial := ParseChatCursors[testCursor](core.ConnectorCursors{"chats": mixed}, norm)
	if initial || len(kept) != 1 || kept["c1"].TS != "2026-01-15T09:00:00Z" || len(kept["c1"].Seen) != 1 {
		t.Fatalf("expected only valid entry kept without falling back to initial: %+v initial=%v", kept, initial)
	}
}

func TestIdempotencyKey(t *testing.T) {
	plain := IdempotencyKey("pf:1/2", "wa:x", false)
	colon := IdempotencyKey("pf:1/2", "wa:x", true)
	if !regexp.MustCompile(`^visum-pf-1-2-[0-9a-f]{20}$`).MatchString(plain) ||
		!regexp.MustCompile(`^visum-pf:1-2-[0-9a-f]{20}$`).MatchString(colon) {
		t.Fatalf("keys: %q %q", plain, colon)
	}
	if plain != IdempotencyKey("pf:1/2", "wa:x", false) || plain == IdempotencyKey("pf:1/2", "wa:y", false) {
		t.Fatal("a key is stable for one pre-flight and one target")
	}
	if got := IdempotencyKey(strings.Repeat("p", 400), "t", true); len(got) != 255 {
		t.Fatalf("long key not cut: %d", len(got))
	}
}

func TestUnknownChatThreshold(t *testing.T) {
	cases := []struct {
		name           string
		cursors, reads []string
		want           string
	}{
		{"an hour before the latest cursor", []string{"2026-01-15T09:10:00Z", "2026-01-15T08:00:00Z", ""}, []string{"2026-01-16T00:00:00Z"}, "2026-01-15T08:10:00Z"},
		{"a day before the latest message without cursor", nil, []string{"2026-01-15T07:00:00Z", "2026-01-15T08:30:00Z"}, "2026-01-14T08:30:00Z"},
		{"nothing known keeps everything", []string{""}, nil, ""},
		{"an unreadable pivot keeps everything", []string{"not a date"}, nil, ""},
	}
	for _, tc := range cases {
		if got := UnknownChatThreshold(tc.cursors, tc.reads); got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
