package core

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestFolds holds the answers of Python's `str.casefold` and of `normaliser` on the same texts.
func TestFolds(t *testing.T) {
	for _, c := range []struct{ text, cased, term string }{
		{"\u00c9lys\u00e9e", "\u00e9lys\u00e9e", "elysee"},
		{"\u00c9LYS\u00c9E", "\u00e9lys\u00e9e", "elysee"},
		{"e\u0301lyse\u0301e", "e\u0301lyse\u0301e", "elysee"},
		{"stra\u00dfe", "strasse", "strasse"},
		{"STRASSE", "strasse", "strasse"},
		{"\ufb01nance", "finance", "finance"},
		{"\u2167", "\u2177", "viii"},
		{"\uff22\uff32\uff29\uff24\uff27\uff25", "\uff42\uff52\uff49\uff44\uff47\uff45", "bridge"},
		{"\u0130stanbul", "i\u0307stanbul", "istanbul"},
		{"\u0131stanbul", "\u0131stanbul", "\u0131stanbul"},
		{"\u03a3\u038a\u03a3\u03a5\u03a6\u039f\u03a3", "\u03c3\u03af\u03c3\u03c5\u03c6\u03bf\u03c3", "\u03c3\u03b9\u03c3\u03c5\u03c6\u03bf\u03c3"},
		{"\ud55c\uad6d", "\ud55c\uad6d", "\u1112\u1161\u11ab\u1100\u116e\u11a8"},
		{"\uff76\uff9e", "\uff76\uff9e", "\u30ab"},
		{"x\u00b2", "x\u00b2", "x2"},
		{"\u00bd", "\u00bd", "1\u20442"},
		{"\u0152uvre", "\u0153uvre", "\u0153uvre"},
		{"\u01c4", "\u01c6", "dz"},
		{"\u1e9e", "ss", "ss"},
		{"\u338f", "\u338f", "kg"},
		{"\u017fecret", "secret", "secret"},
		{"\u00c5", "\u00e5", "a"},
		{"\u1e9b\u0323", "\u1e61\u0323", "s"},
		{"\u13a0", "\u13a0", "\u13a0"},
		{"\uab70", "\u13a0", "\u13a0"},
		{"\u2116 5", "\u2116 5", "no 5"},
	} {
		if got := foldCase(c.text); got != c.cased {
			t.Errorf("foldCase(%q) = %+q, want %+q", c.text, got, c.cased)
		}
		if got := FoldTerm(c.text); got != c.term {
			t.Errorf("FoldTerm(%q) = %+q, want %+q", c.text, got, c.term)
		}
	}
}

// TestFoldTables checks that the generated tables are whole: every code point once, none empty but by design.
func TestFoldTables(t *testing.T) {
	for _, c := range []struct {
		name, data string
		size       int
	}{
		{"case", guardCaseFoldData, 298},
		{"term", guardTermFoldData, 5490},
	} {
		if got := len(parseFoldData(c.data)); got != c.size {
			t.Errorf("%s table: %d code points, want %d", c.name, got, c.size)
		}
		if !utf8.ValidString(c.data) {
			t.Errorf("%s table: not UTF-8", c.name)
		}
	}
	for i, bounds := range guardCombiningRanges {
		if bounds[0] > bounds[1] || (i > 0 && bounds[0] <= guardCombiningRanges[i-1][1]) {
			t.Errorf("combining range %d is out of order: %v", i, bounds)
		}
	}
	for r, want := range map[rune]bool{0x0300: true, 0x034E: true, 0x034F: false, 0x0301: true, 'a': false, 0x1E94A: true, 0x1E94B: false, 0x02FF: false} {
		if isCombiningMark(r) != want {
			t.Errorf("isCombiningMark(%U) = %v, want %v", r, !want, want)
		}
	}
}

// TestFoldKeyTellsPeopleApart checks that two different addresses never read as one.
func TestFoldKeyTellsPeopleApart(t *testing.T) {
	if foldKey(" A@Example.com\t") != foldKey("a@example.COM") {
		t.Error("case and outer blanks must not count")
	}
	for _, pair := range [][2]string{{"İda@example.com", "ida@example.com"}, {"ıda@example.com", "ida@example.com"}, {"é@example.com", "e@example.com"}, {"a b@example.com", "ab@example.com"}} {
		if foldKey(pair[0]) == foldKey(pair[1]) {
			t.Errorf("%q and %q read as one", pair[0], pair[1])
		}
	}
	if lowerText("İA") != "i\u0307a" {
		t.Errorf("lowerText = %+q", lowerText("İA"))
	}
}

// TestForbiddenTermsIn checks every way a forbidden term may hide, and what only looks like one.
func TestForbiddenTermsIn(t *testing.T) {
	for _, c := range []struct {
		term, text string
		held       bool
	}{
		{"Bridge", "seen on bridge", true},
		{"Bridge", "BRIDGE.", true},
		{"Bridge", "(bridge)", true},
		{"Bridge", "bridge", true},
		{"Bridge", "Ｂｒｉｄｇｅ here", true},
		{"Bridge", "br\u0301idge here", true},
		{"Bridge", "two bridgebridge then bridge", true},
		{"Bridge", "a bridgehead", false},
		{"Bridge", "two bridges", false},
		{"Bridge", "bridge_name", false},
		{"Bridge", "ébridge", false},
		{"Bridge", "", false},
		{"Élysée", "vu a l'elysee", true},
		{"elysee", "ÉLYSÉE", true},
		{"finance", "the ﬁnance team", true},
		{"strasse", "Hauptstraße, Straße 4", true},
		{"room 10", "see Room 10 here", true},
		{"room 10", "see Room 100 here", true}, // not one word: found anywhere, as in Python
		{"a+b", "xa+by", true},
		{"한국", "한국 here", true},
		{"", "anything", false},
		{"  ", "anything", false},
		{"\u0301", "anything", false},
	} {
		got := ForbiddenTermsIn(c.text, []string{"never-there", c.term})
		want := []string{}
		if c.held {
			want = []string{c.term}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("ForbiddenTermsIn(%q, %q) = %q, want %q", c.text, c.term, got, want)
		}
	}
	if got := ForbiddenTermsIn("b then a", []string{"a", "b", "c"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("terms out of the order of the list: %q", got)
	}
}

// TestIgnoreCase checks that a pattern folds its letters as Python's `re.IGNORECASE` does, and no others.
func TestIgnoreCase(t *testing.T) {
	pattern := ignoreCase(`^(?:link|INSERT)$`)
	for text, want := range map[string]bool{
		"link": true, "LINK": true, "L\u0130NK": true, "l\u0131n\u212a": true, "\u0130n\u017fert": true,
		"lynk": false, "l\u00efnk": false, "li\u0307nk": false, "l\u012bnk": false,
	} {
		if got := pattern.MatchString(text); got != want {
			t.Errorf("ignoreCase on %+q = %v, want %v", text, got, want)
		}
	}
}

// TestFindAccepted checks that a refused match does not hide the next one that starts inside it.
func TestFindAccepted(t *testing.T) {
	stars := regexp.MustCompile(`\*[^*]+\*`)
	tight := func(text string) func([]int) bool {
		return func(g []int) bool { return !strings.Contains(text[g[0]:g[1]], " ") }
	}
	for _, c := range []struct {
		text string
		want [][]int
	}{
		{"* a *b* c", [][]int{{4, 7}}},
		{"*é* *b*", [][]int{{0, 4}, {5, 8}}},
		{"none", [][]int{}},
		{"", [][]int{}},
	} {
		if got := findAccepted(stars, c.text, tight(c.text)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("findAccepted(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}
