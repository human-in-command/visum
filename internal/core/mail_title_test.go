package core

import (
	"regexp"
	"strings"
	"testing"
)

func TestShownMailTitle(t *testing.T) {
	for _, c := range []struct {
		title    string
		readable []string
		want     string
	}{
		{"Budget", nil, NeutralMailTitle},
		{"Budget", []string{"", "  "}, NeutralMailTitle},
		{"Budget", []string{"Lunch", "Later"}, "Lunch"},
		{"Budget", []string{"", "Re: Lunch"}, "Re: Lunch"},
		{"Budget  2027", []string{"Lunch", "RE: TR: budget 2027"}, "Budget  2027"},
		{"Fwd: Budget", []string{"FW : BUDGET"}, "Fwd: Budget"},
		{"Budget", []string{"Budget review"}, "Budget review"},
	} {
		if got := ShownMailTitle(c.title, c.readable); got != c.want {
			t.Errorf("title %q over %q: %q, want %q", c.title, c.readable, got, c.want)
		}
	}
}

func TestNormalizeSubjectMatchesLegacyRegexp(t *testing.T) {
	legacyRe := regexp.MustCompile(`(?i)^\s*(?:(?:re|fwd|fw|tr|aw|sv)\s*:\s*)+`)
	legacy := func(s string) string {
		return strings.Join(strings.Fields(strings.ToLower(legacyRe.ReplaceAllString(s, ""))), " ")
	}
	cases := []string{
		"",
		" ",
		"   \t\n\r\f\v  ",
		"already normalized",
		"Budget",
		"  Budget  2027  ",
		"Re: Budget",
		"RE:Budget",
		"Re : FW: Tr:  Quarterly   Plan  ",
		"  re:\tfwd :\naw: \r\nsv :  Deep   Nested\tSubject\n",
		"Re:",
		"  Re :  Fw :  ",
		"Re without colon",
		"Fwd Budget",
		"Re: Fwd without colon",
		"fw:d: keep d",
		"fwd: keep body",
		"fwdx: keep prefix",
		"fw d: keep both",
		"r: short",
		"Re:\vre: vertical tab stops regex",
		"\u00a0re: nbsp stops regex",
		"Re:\u00a0fw: nbsp between prefixes",
		"Re: Café\u00a0Été\u20032027",
		"TR :  Réunion — Équipe\u3000東京計画 ",
		"AW:  \u0130stanbul  ÜBER  straße",
		"\u017fv: long s prefix",
		"Re: \u017fV : nested long s",
		"Re: \xff\xfe invalid utf8  bytes ",
		"SV:\t\f\r\n  a   b\vc ",
	}
	for _, tc := range cases {
		want := legacy(tc)
		if got := NormalizeSubject(tc); got != want {
			t.Errorf("NormalizeSubject(%q) = %q, want %q", tc, got, want)
		}
	}
}

func BenchmarkNormalizeSubject(b *testing.B) {
	inputs := []string{
		"quarterly plan 2027",
		"Re: Fwd: TR:   Quarterly   Plan  2027  ",
		"RE : Réunion d'équipe — Été\u00a02027",
		"Budget",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = NormalizeSubject(inputs[i&3])
	}
}
