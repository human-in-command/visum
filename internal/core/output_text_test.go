package core

import (
	"strings"
	"testing"
)

func TestRenderTextIndentsMultilineValues(t *testing.T) {
	object := func(key, text string) Value {
		return ObjectValue(NewOrderedObject(Field{Key: key, Value: StringValue(text)}))
	}
	for name, c := range map[string]struct {
		in         Value
		lang, want string
	}{
		"english field": {object("body", "first line\nsecond line"), "en", "body:\n  | first line\n  | second line"},
		"french field with an empty line": {
			object("corps", "première ligne\n\ntroisième ligne"), "fr",
			"corps :\n  | première ligne\n  |\n  | troisième ligne",
		},
		"nested object": {
			ObjectValue(NewOrderedObject(Field{Key: "outer", Value: object("body", "a\n\tb")})), "en",
			"outer:\n  body:\n    | a\n    | \tb",
		},
		"second line shaped like a field": {
			object("body", "hello\nstatus: done"), "en",
			"body:\n  | hello\n  | status: done",
		},
		"list items": {
			ListValue([]Value{StringValue("a\nb"), StringValue("\n\nc"), StringValue("d")}), "en",
			"- | a\n  | b\n- |\n  |\n  | c\n- d",
		},
		"list in an object": {
			ObjectValue(NewOrderedObject(Field{Key: "notes", Value: ListValue([]Value{StringValue("a\nb")})})), "en",
			"notes:\n  - | a\n    | b",
		},
		"one line keys":   {object("first\n\tsecond", "x"), "en", "firstsecond: x"},
		"line separators": {object("a\u2028b\u2029c", "d\u2028e\u2029f"), "en", "abc: def"},
		"root scalar":     {StringValue("a\nb"), "en", "a\nb"},
	} {
		if got := RenderText(c.in, c.lang); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	if got := strings.Join(renderTextLines(StringValue("a\nb"), LangEnglish, 1), "\n"); got != "  a\n  b" {
		t.Errorf("nested scalar: %q", got)
	}
}

func TestRenderTextKeepsMultilineJSON(t *testing.T) {
	value := StringValue("a\nb\u2028c")
	before := encodeValue(t, value, false)
	RenderText(value, "en")
	if after := encodeValue(t, value, false); after != before || value.Text != "a\nb\u2028c" {
		t.Errorf("value changed: %q then %q", before, after)
	}
}
