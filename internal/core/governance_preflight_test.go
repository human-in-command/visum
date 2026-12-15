// Pure unit tests of the pre-flight readings: effective state, expiry, reference spelling,
// text and member normalization, and the summary rendering.
package core

import (
	"testing"
	"time"
)

func TestPreflightEffectiveState(t *testing.T) {
	now := "2026-02-01T09:00:00Z"
	if got := EffectivePreflightState(PreflightStateOpen, "2026-02-01T09:00:00Z", now); got != PreflightStateExpired {
		t.Fatalf("an open pre-flight at its expiry reads expired: %q", got)
	}
	if got := EffectivePreflightState(PreflightStateConfirmed, "2026-02-01T08:00:00Z", now); got != PreflightStateExpired {
		t.Fatalf("a confirmed pre-flight past expiry reads expired: %q", got)
	}
	if got := EffectivePreflightState(PreflightStateConsumed, "2026-02-01T08:00:00Z", now); got != PreflightStateConsumed {
		t.Fatalf("a consumed pre-flight stays consumed: %q", got)
	}
	if got := EffectivePreflightState(PreflightStateOpen, "2026-02-01T10:00:00Z", now); got != PreflightStateOpen {
		t.Fatalf("still open before expiry: %q", got)
	}
}

func TestPreflightExpiryAndReferences(t *testing.T) {
	start := time.Date(2026, 2, 1, 8, 0, 0, 0, time.UTC)
	if got := PreflightExpiry(start, PreflightDurationMinutes); got != "2026-02-01T08:20:00Z" {
		t.Fatalf("twenty minutes later: %q", got)
	}
	for text, want := range map[string]int64{"PF-12": 12, "pf12": 12, "12": 12, " PF-3 ": 3} {
		got, err := ParsePreflightReference(text)
		if err != nil || got != want {
			t.Fatalf("reference %q: %d %v", text, got, err)
		}
	}
	for _, text := range []string{"", "PF-", "x12", "PF-1-2"} {
		if _, err := ParsePreflightReference(text); err == nil {
			t.Fatalf("reference %q is unreadable", text)
		}
	}
	if got := FormatPreflightReference(12); got != "PF-12" {
		t.Fatalf("the spelled reference: %q", got)
	}
}

func TestPreflightNormalizations(t *testing.T) {
	if got := NormalizePreflightText("  a\r\nb\rc  "); got != "a\nb\nc" {
		t.Fatalf("line endings and outer blanks: %q", got)
	}
	got := NormalizedMembers([]string{" B@Example.Test ", "a@example.test", "b@example.test", "", "A@EXAMPLE.TEST"})
	want := []string{"a@example.test", "b@example.test"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("sorted, folded, deduped members: %v", got)
	}
}

func TestPreflightSummaryRendering(t *testing.T) {
	rec := PreflightRecord{
		ID: 7, State: PreflightStateConfirmed, Action: PreflightActionMessage, ChannelID: 3,
		RecipientNames: []string{"Example One"}, TopicText: "intro", Commitment: "non",
		CreatedAt: "2026-01-05T08:00:00Z", ExpiresAt: "2026-01-05T08:20:00Z",
		ConfirmedAt: "2026-01-05T08:05:00Z", By: "assistant",
	}
	summary := SummarizePreflight(rec, "2026-01-05T08:10:00Z", parisZone(t))
	if summary.Reference != "PF-7" || summary.State != PreflightStateConfirmed {
		t.Fatalf("reference and live state: %+v", summary)
	}
	if summary.CreatedAtLocal == nil || *summary.CreatedAtLocal != "2026-01-05T09:00+01:00" {
		t.Fatalf("the creation instant renders locally: %v", summary.CreatedAtLocal)
	}
	if summary.ConsumedAtLocal != nil || summary.SendID != nil {
		t.Fatalf("absent instants stay absent: %+v", summary)
	}
	summary = SummarizePreflight(rec, "2026-01-05T08:20:00Z", parisZone(t))
	if summary.State != PreflightStateExpired {
		t.Fatalf("at expiry the summary reads expired: %+v", summary)
	}
}
