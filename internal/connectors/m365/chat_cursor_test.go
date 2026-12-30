package m365

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTeamRemainderEmptyCloneAndNormalized(t *testing.T) {
	var nilRem *teamRemainder
	if !nilRem.empty() {
		t.Fatal("nil remainder should be empty")
	}
	if nilRem.clone() != nil {
		t.Fatal("clone of nil remainder should be nil")
	}
	if nilRem.normalized() != nil {
		t.Fatal("normalized nil remainder should be nil")
	}

	empty := &teamRemainder{}
	if !empty.empty() {
		t.Fatal("zero remainder should be empty")
	}
	if empty.clone() != nil || empty.normalized() != nil {
		t.Fatal("empty remainder should clone and normalize to nil")
	}

	orig := &teamRemainder{
		Next:  "https://graph.example/next",
		After: "2026-01-02T03:04:05.000Z",
		Replies: map[string]replyRemainder{
			"alpha": {Next: "https://graph.example/reply-a", After: "2026-01-02T03:05:00.000Z"},
		},
	}
	cloned := orig.clone()
	if cloned == nil || cloned.Next != orig.Next || cloned.After != orig.After {
		t.Fatalf("unexpected clone: %+v", cloned)
	}
	cloned.Replies["alpha"] = replyRemainder{Next: "changed"}
	cloned.Replies["beta"] = replyRemainder{Next: "added"}
	if orig.Replies["alpha"].Next != "https://graph.example/reply-a" {
		t.Fatalf("mutating clone modified original: %+v", orig.Replies)
	}
	if _, exists := orig.Replies["beta"]; exists {
		t.Fatalf("adding to clone modified original: %+v", orig.Replies)
	}

	orphanAfter := &teamRemainder{
		After: "2026-01-02T03:04:05.000Z",
		Replies: map[string]replyRemainder{
			"alpha": {Next: "https://graph.example/reply-a", After: "2026-01-02T03:05:00.000Z"},
		},
	}
	norm := orphanAfter.normalized()
	if norm == nil || norm.After != "" {
		t.Fatalf("normalized should clear After when Next is empty: %+v", norm)
	}
	if len(norm.Replies) != 1 {
		t.Fatalf("normalized should keep replies: %+v", norm.Replies)
	}
}

func TestTeamRemainderSetReplyAndBounding(t *testing.T) {
	rem := &teamRemainder{}
	rem.setReply("", replyRemainder{Next: "https://graph.example/x"})
	rem.setReply("alpha", replyRemainder{Next: ""})
	if len(rem.Replies) != 0 {
		t.Fatalf("empty key or empty Next should not add replies: %+v", rem.Replies)
	}

	rem.setReply("alpha", replyRemainder{Next: "https://graph.example/a", After: "2026-01-01T00:00:00.000Z"})
	if len(rem.Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(rem.Replies))
	}
	rem.setReply("alpha", replyRemainder{})
	if len(rem.Replies) != 0 {
		t.Fatalf("empty Next should delete existing reply, got %+v", rem.Replies)
	}

	base := time.Date(2026, time.January, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < maxTeamReplyRemainders+5; i++ {
		id := fmt.Sprintf("reply-%02d", i)
		after := base.Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:05.000Z")
		if i == 0 || i == 1 {
			after = base.Format("2006-01-02T15:04:05.000Z")
		}
		rem.setReply(id, replyRemainder{Next: "https://graph.example/" + id, After: after})
	}
	if len(rem.Replies) != maxTeamReplyRemainders {
		t.Fatalf("got %d replies, want %d", len(rem.Replies), maxTeamReplyRemainders)
	}
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("reply-%02d", i)
		if _, exists := rem.Replies[id]; exists {
			t.Fatalf("expected oldest reply %s to be evicted", id)
		}
	}
	if _, exists := rem.Replies["reply-05"]; !exists {
		t.Fatal("expected boundary reply-05 to be kept")
	}

	tied := map[string]replyRemainder{
		"charlie": {Next: "n", After: "2026-01-01T10:00:00.000Z"},
		"alpha":   {Next: "n", After: "2026-01-01T10:00:00.000Z"},
		"bravo":   {Next: "n", After: "2026-01-01T10:00:00.000Z"},
	}
	boundReplyRemainders(tied, 2)
	if _, exists := tied["alpha"]; exists {
		t.Fatalf("expected lexicographically smallest tied id alpha to be evicted: %+v", tied)
	}
	if _, exists := tied["bravo"]; !exists {
		t.Fatalf("expected bravo to remain: %+v", tied)
	}
	if _, exists := tied["charlie"]; !exists {
		t.Fatalf("expected charlie to remain: %+v", tied)
	}

	boundReplyRemainders(tied, 5)
	if len(tied) != 2 {
		t.Fatalf("bounding above length should keep all entries: %+v", tied)
	}
}

func TestChatCursorJSONRoundTripAndErrors(t *testing.T) {
	cases := []struct {
		name string
		in   chatCursor
		want string
	}{
		{
			name: "instant only",
			in:   chatCursor{at: "2026-02-01T08:00:00.000Z"},
			want: `["2026-02-01T08:00:00.000Z",null]`,
		},
		{
			name: "instant and id",
			in:   chatCursor{at: "2026-02-01T08:00:00.000Z", id: "entry-a"},
			want: `["2026-02-01T08:00:00.000Z","entry-a"]`,
		},
		{
			name: "with gap",
			in: chatCursor{
				at:  "2026-02-01T08:00:00.000Z",
				id:  "entry-a",
				gap: &chatGap{Since: "2026-01-31T08:00:00.000Z", Before: "2026-02-01T07:00:00.000Z"},
			},
			want: `["2026-02-01T08:00:00.000Z","entry-a",{"depuis":"2026-01-31T08:00:00.000Z","avant":"2026-02-01T07:00:00.000Z"}]`,
		},
		{
			name: "with remainder and nil gap",
			in: chatCursor{
				at:        "2026-02-01T08:00:00.000Z",
				id:        "entry-a",
				remainder: &teamRemainder{Next: "https://graph.example/page2", After: "2026-02-01T07:59:00.000Z"},
			},
			want: `["2026-02-01T08:00:00.000Z","entry-a",null,{"next":"https://graph.example/page2","after":"2026-02-01T07:59:00.000Z"}]`,
		},
		{
			name: "empty remainder omitted",
			in: chatCursor{
				at:        "2026-02-01T08:00:00.000Z",
				id:        "entry-a",
				remainder: &teamRemainder{After: "ignored"},
			},
			want: `["2026-02-01T08:00:00.000Z","entry-a"]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(data) != tc.want {
				t.Fatalf("got %s, want %s", string(data), tc.want)
			}
			var got chatCursor
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.at != tc.in.at || got.id != tc.in.id {
				t.Fatalf("mismatch: got %+v, want %+v", got, tc.in)
			}
			if (got.gap == nil) != (tc.in.gap == nil) {
				t.Fatalf("gap presence mismatch: got %+v, want %+v", got.gap, tc.in.gap)
			}
			if got.gap != nil && *got.gap != *tc.in.gap {
				t.Fatalf("gap mismatch: got %+v, want %+v", *got.gap, *tc.in.gap)
			}
			wantRem := tc.in.remainder.normalized()
			if (got.remainder == nil) != (wantRem == nil) {
				t.Fatalf("remainder presence mismatch: got %+v, want %+v", got.remainder, wantRem)
			}
		})
	}

	var legacy chatCursor
	if err := json.Unmarshal([]byte(`["2026-02-01T08:00:00.000Z",null,null,{"after":"stale"}]`), &legacy); err != nil {
		t.Fatalf("unmarshal legacy: %v", err)
	}
	if legacy.id != "" || legacy.gap != nil || legacy.remainder != nil {
		t.Fatalf("unexpected legacy cursor: %+v", legacy)
	}

	for _, raw := range []string{`{}`, `["only-one"]`, `[123,"id"]`, `["t","id","bad-gap"]`, `["t","id",null,"bad-rem"]`} {
		var bad chatCursor
		err := json.Unmarshal([]byte(raw), &bad)
		if err == nil {
			t.Fatalf("expected error for %s", raw)
		}
		if raw == `["only-one"]` && !strings.Contains(err.Error(), "not the cursor of a chat") {
			t.Fatalf("unexpected short cursor error: %v", err)
		}
	}
}

func TestShiftMillisecondsOlderBoundAndStartOfUnknownChat(t *testing.T) {
	if got := shiftMilliseconds("2026-03-01T12:00:00.000Z", -1); got != "2026-03-01T11:59:59.999Z" {
		t.Fatalf("shift -1ms got %s", got)
	}
	if got := shiftMilliseconds("2026-03-01T12:00:00.500Z", 250); got != "2026-03-01T12:00:00.750Z" {
		t.Fatalf("shift +250ms got %s", got)
	}

	if got := olderBound("", "2026-03-01T12:00:00.000Z"); got != "" {
		t.Fatalf("empty current should return empty, got %s", got)
	}
	if got := olderBound("2026-03-01T12:00:00.000Z", ""); got != "" {
		t.Fatalf("empty prev should return empty, got %s", got)
	}
	if got := olderBound("2026-03-01T12:00:00.000Z", "2026-03-01T11:00:00.000Z"); got != "2026-03-01T11:00:00.000Z" {
		t.Fatalf("expected earlier prev, got %s", got)
	}
	if got := olderBound("2026-03-01T11:00:00.000Z", "2026-03-01T12:00:00.000Z"); got != "2026-03-01T11:00:00.000Z" {
		t.Fatalf("expected earlier current, got %s", got)
	}

	empty := &orderedMap[chatCursor]{}
	now := "2026-03-05T12:00:00Z"
	last := "2026-03-04T12:00:00Z"
	if got, want := startOfUnknownChat(empty, last, now), daysBefore(1, last, now); got != want {
		t.Fatalf("empty known map got %s, want %s", got, want)
	}

	known := &orderedMap[chatCursor]{}
	known.set("chat-a", chatCursor{at: "2026-03-02T10:00:00Z"})
	known.set("chat-b", chatCursor{at: "2026-03-03T15:30:00Z"})
	if got, want := startOfUnknownChat(known, last, now), "2026-03-03T14:30:00Z"; got != want {
		t.Fatalf("known map got %s, want %s", got, want)
	}
}
