// Synthetic fixtures only: no real address or message content.
package core

import (
	"reflect"
	"testing"
)

func TestNormalizePreflightText(t *testing.T) {
	if got := NormalizePreflightText("  a\r\nb\rc  "); got != "a\nb\nc" {
		t.Fatalf("line endings and outer blanks: %q", got)
	}
	if got := NormalizePreflightText("\x1ca\r\nb\x1cb\x1c"); got != "a\nb\x1cb" {
		t.Fatalf("info separator trimming: %q", got)
	}
}

func TestNormalizedMembers(t *testing.T) {
	want := []string{"a@example.test", "b@example.test"}
	if got := NormalizedMembers([]string{" B@Example.Test ", "a@example.test", "b@example.test", "", "A@EXAMPLE.TEST"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted, folded, deduped members: %v", got)
	}
	if got := NormalizedMembers([]string{"ß@x.test"}); !reflect.DeepEqual(got, []string{"ss@x.test"}) {
		t.Fatalf("casefold member: %v", got)
	}
}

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
