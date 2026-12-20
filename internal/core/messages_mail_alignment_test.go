// Pure offline unit tests proving each helper aligns with its Python reference (negative cases):
// no DB, no network. Uses synthetic fixtures only.
package core

import (
	"reflect"
	"testing"
)

// NormalizePreflightText must drop Unix line endings and outer blanks, and strip Python's whitespace set
// (Unicode spaces + information separators U+001C..U+001F) at both ends.
func TestNormalizePreflightText(t *testing.T) {
	if got := NormalizePreflightText("  a\r\nb\rc  "); got != "a\nb\nc" {
		t.Fatalf("line endings and outer blanks: %q", got)
	}
	// strip info separators U+001C..U+001F at both ends (only leading/trailing)
	if got := NormalizePreflightText("\x1ca\r\nb\x1cb\x1c"); got != "a\nb\x1cb" {
		t.Fatalf("info separator trimming: %q", got)
	}
}

// NormalizedMembers must sort, dedupe and case-fold (Python str.casefold) members, dropping blanks and empties.
func TestNormalizedMembers(t *testing.T) {
	want := []string{"a@example.test", "b@example.test"}
	if got := NormalizedMembers([]string{" B@Example.Test ", "a@example.test", "b@example.test", "", "A@EXAMPLE.TEST"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted, folded, deduped members: %v", got)
	}
	// casefold: ß folds to ss
	if got := NormalizedMembers([]string{"ß@x.test"}); !reflect.DeepEqual(got, []string{"ss@x.test"}) {
		t.Fatalf("casefold member: %v", got)
	}
}

// NormalizeMailAddress must return a lower-cased, trimmed address, refuse unreadable addresses,
// and refuse any address containing a Python whitespace character (ASCII or Unicode, incl. U+001C..U+001F).
func TestNormalizeMailAddress(t *testing.T) {
	if normalized, ok := NormalizeMailAddress("  Nadia@Example.Test "); !ok || normalized != "nadia@example.test" {
		t.Fatalf("normalized: %q %v", normalized, ok)
	}
	if _, ok := NormalizeMailAddress("not an address"); ok {
		t.Fatal("an unreadable address is refused")
	}
	if _, ok := NormalizeMailAddress("nadia\u00a0@example.test"); ok {
		t.Fatal("address with Unicode space is refused")
	}
	if normalized, ok := NormalizeMailAddress(" \nadia@example.test "); !ok || normalized != "adia@example.test" {
		t.Fatalf("trimmed address: %q %v", normalized, ok)
	}
	if domain, ok := MailDomain("a@sub.example.test"); !ok || domain != "sub.example.test" {
		t.Fatalf("domain: %q %v", domain, ok)
	}
}
