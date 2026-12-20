package core

import "testing"

// The expected texts are those `html.unescape` gives.
func TestUnescapeHTMLReadsReferencesAsPythonDoes(t *testing.T) {
	for source, want := range map[string]string{
		"":                                 "",
		"plain":                            "plain",
		"caf&eacute; &#65;&#x42;&#X43 &lt": "café ABC <",
		"a&#1;b&#2;c&#11;d&#31;e&#127;f":   "abcdef",
		"a&#xFDD0;b&#xFFFE;c&#x1FFFF;d":    "abcd",
		"&#9;&#10;&#13;&#12;":              "\t\n\r\f",
		"&#128;&#x93;&#129;":               "€“\u0081",
		"&#0;&#xD800;&#x110000;&#99999999999999999999;": "\uFFFD\uFFFD\uFFFD\uFFFD",
		"&#38;lt; &amp;#65;":                            "&lt; &#65;",
		"&#; &#x; &#xg; & &unknown;":                    "&#; &#x; &#xg; & &unknown;",
		"&#X;&#x;&#x &#X &# &#xg &#":                    "&#X;&#x;&#x &#X &# &#xg &#",
		"&amp&#65;&#66z":                                "&ABz",
	} {
		if got := UnescapeHTML(source); got != want {
			t.Errorf("%q: got %q, want %q", source, got, want)
		}
	}
	if got := ReadableSearchText("a&#1;b"); got != "ab" {
		t.Errorf("a text to be shown: %q", got)
	}
}
