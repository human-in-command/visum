// Pure unit tests of the self-cutting lists (ported from the cutoff cases of the Python suite): the
// LIMIT value of a command that names a limit or not, and the truncation summary of a capped listing.
package core

import (
	"strings"
	"testing"
)

func cutoffPtr(n int) *int { return &n }

func TestListLimit(t *testing.T) {
	cases := []struct {
		requested, defaultLimit *int
		want                    int
		name                    string
	}{
		{nil, nil, NoListLimit, "nothing named"},
		{cutoffPtr(10), nil, 10, "a named limit"},
		{nil, cutoffPtr(25), 25, "the default of the listing"},
		{cutoffPtr(0), cutoffPtr(25), NoListLimit, "limit 0 lists everything"},
		{cutoffPtr(-3), nil, NoListLimit, "a negative limit lists everything"},
		{cutoffPtr(10), cutoffPtr(25), 10, "a named limit wins over the default"},
	}
	for _, c := range cases {
		if got := ListLimit(c.requested, c.defaultLimit); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestTruncationSummary(t *testing.T) {
	info := TruncationSummary(10, 42)
	if info.Total != 42 || !info.Truncated {
		t.Fatalf("got %+v", info)
	}
	info = TruncationSummary(42, 42)
	if info.Truncated {
		t.Fatalf("a full listing is not truncated: %+v", info)
	}
	info = TruncationSummary(-1, -5)
	if info.Total != 0 || info.Truncated {
		t.Fatalf("negative numbers clamp at zero: %+v", info)
	}
}

func TestTruncationNoticeNamesTheNumbers(t *testing.T) {
	info := TruncationSummary(10, 42)
	notice := TruncationNotice(10, info)
	if !strings.Contains(notice, "10") || !strings.Contains(notice, "42") {
		t.Fatalf("the notice names the numbers: %q", notice)
	}
}
