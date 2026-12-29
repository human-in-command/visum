package core

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestCleanSearchText(t *testing.T) {
	if got := CleanSearchText(""); got != "" {
		t.Fatalf("empty: got %q", got)
	}
	if got := CleanSearchText("already clean text"); got != "already clean text" {
		t.Fatalf("already clean: got %q", got)
	}
	if got := CleanSearchText("  hello\t\n\u00a0world\x1c\x1d\x1e\x1fend  "); got != "hello world end" {
		t.Fatalf("separators: got %q", got)
	}
	invalid := "a\xff\xfeb"
	if got := CleanSearchText(invalid); got != "a\ufffd\ufffdb" {
		t.Fatalf("invalid utf8: got %q", got)
	}
}

func TestReadableSearchTextAndInvisible(t *testing.T) {
	if got := ReadableSearchText(""); got != "" {
		t.Fatalf("empty: got %q", got)
	}
	if !isSearchInvisible('\u00ad') || !isSearchInvisible('\u200b') || !isSearchInvisible('\u202e') || !isSearchInvisible('\u2060') || !isSearchInvisible('\ufeff') {
		t.Fatal("expected invisible runes to be detected")
	}
	if isSearchInvisible('a') || isSearchInvisible(' ') {
		t.Fatal("expected visible runes not to be invisible")
	}
	raw := "Tom &amp; Jerry\u00ad\u200b\u202a\u2064\ufeff!"
	if got := ReadableSearchText(raw); got != "Tom & Jerry!" {
		t.Fatalf("readable: got %q", got)
	}
}

func TestTruncateCleanTextAndPrefix(t *testing.T) {
	if got := searchRunesPrefix("caf\u00e9", 0); got != "" {
		t.Fatalf("zero prefix: got %q", got)
	}
	if got := searchRunesPrefix("caf\u00e9", 10); got != "caf\u00e9" {
		t.Fatalf("long prefix: got %q", got)
	}
	if got := searchRunesPrefix("caf\u00e9!", 4); got != "caf\u00e9" {
		t.Fatalf("utf8 prefix: got %q", got)
	}
	if got := truncateCleanText("short", 10); got != "short" {
		t.Fatalf("within limit: got %q", got)
	}
	if got := truncateCleanText("hello world", 6); got != "hello" {
		t.Fatalf("trim trailing space: got %q", got)
	}
	if got := truncateCleanText("\u00e9\u00e9\u00e9\u00e9", 2); got != "\u00e9\u00e9" {
		t.Fatalf("multibyte truncate: got %q", got)
	}
}

func TestUsefulSearchCharsAndHash(t *testing.T) {
	if got := UsefulSearchChars("a1 !?\u4e2d\u6587"); got != 6 {
		t.Fatalf("useful chars: got %d, want 6", got)
	}
	want := sha256.Sum256([]byte("sample text"))
	if got := HashSearchText("sample text"); got != hex.EncodeToString(want[:]) {
		t.Fatalf("hash mismatch: got %q", got)
	}
}

func TestStripBanner(t *testing.T) {
	if got := StripBanner(""); got != "" {
		t.Fatalf("empty: got %q", got)
	}
	if got := StripBanner("plain message"); got != "plain message" {
		t.Fatalf("plain: got %q", got)
	}
	input := "before NoticeBannerStart hidden NoticeBannerEnd middle SecondBannerStart x SecondBannerEnd after"
	if got := StripBanner(input); got != "before  middle  after" {
		t.Fatalf("multiple banners: got %q", got)
	}
	short := "abcdeBannerStart keep abcdeBannerEnd"
	if got := StripBanner(short); got != short {
		t.Fatalf("short prefix modified: got %q", got)
	}
	unmatched := "NoticeBannerStart unclosed body"
	if got := StripBanner(unmatched); got != unmatched {
		t.Fatalf("unmatched banner modified: got %q", got)
	}
	attached := "NoticeBannerStartx body NoticeBannerEnd"
	if got := StripBanner(attached); got != attached {
		t.Fatalf("word boundary violated: got %q", got)
	}
}

func TestSearchTextWithoutAccent(t *testing.T) {
	if got := WithoutAccent("Caf\u00e9 \u0130stanbul e\u0301 \u00e6\u00df"); got != "cafe istanbul e \u00e6\u00df" {
		t.Fatalf("without accent: got %q", got)
	}
}
