package core

import (
	"errors"
	"testing"
)

func TestCheckAnswerAwaited(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	const confirmed = "2026-10-20T08:00:00Z"
	for _, c := range []struct {
		name, confirmedAt, now string
		refused                bool
	}{
		{"same second", confirmed, confirmed, true},
		{"a few seconds later", confirmed, "2026-10-20T08:00:02Z", true},
		{"at the floor", confirmed, "2026-10-20T08:00:03Z", false},
		{"long after", confirmed, "2026-10-20T09:00:00Z", false},
		{"clock gone back", confirmed, "2026-10-20T07:59:59Z", false},
		{"no date", "", confirmed, false},
		{"unreadable date", "yesterday", confirmed, false},
		{"unreadable now", confirmed, "", false},
	} {
		got := CheckAnswerAwaited(c.confirmedAt, c.now, tr)
		if (got != nil) != c.refused {
			t.Errorf("%s: %v", c.name, got)
			continue
		}
		var refusals *RefusalsError
		if c.refused && (!errors.As(got, &refusals) || refusals.Refusals[0].Code != CodeAnswerNotAwaited) {
			t.Errorf("%s: not the awaited refusal: %v", c.name, got)
		}
	}
}
