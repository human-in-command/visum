package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestIsFatalIngestError(t *testing.T) {
	bg := context.Background()
	canceledCtx, cancel := context.WithCancel(bg)
	cancel()

	itemErr := errors.New("constraint failed")
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"nil error", bg, nil, false},
		{"ordinary item error", bg, itemErr, false},
		{"direct aborted error", bg, errIngestAborted, true},
		{"wrapped aborted error", bg, fmt.Errorf("rollback: %w", errIngestAborted), true},
		{"context canceled error", bg, context.Canceled, true},
		{"context deadline error", bg, context.DeadlineExceeded, true},
		{"canceled context with item error", canceledCtx, itemErr, true},
	}
	for _, tc := range cases {
		if got := isFatalIngestError(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestMessageSkipReason(t *testing.T) {
	validMsg := core.SourceMessage{
		Ref:        "msg-1",
		ChannelRef: "ch-ok",
		ReceivedAt: "2026-10-16T10:00:00Z",
	}
	rejected := map[string]bool{"ch-bad": true}

	if got := messageSkipReason(validMsg, rejected); got != "" {
		t.Errorf("valid message on absent/accepted channel: got %q, want empty", got)
	}
	onRejected := validMsg
	onRejected.ChannelRef = "ch-bad"
	if got := messageSkipReason(onRejected, rejected); got != "channel rejected" {
		t.Errorf("message on rejected channel: got %q, want %q", got, "channel rejected")
	}
	invalid := validMsg
	invalid.Ref = ""
	if got := messageSkipReason(invalid, rejected); got == "" {
		t.Error("message with empty ref must be skipped")
	}
}

func TestClassifyReadState(t *testing.T) {
	readTrue := true
	readFalse := false
	cases := []struct {
		name string
		item core.SourceReadState
		want readStateAction
	}{
		{
			name: "empty channel ref ignored",
			item: core.SourceReadState{ChannelRef: "  ", Unread: true},
			want: readStateIgnore,
		},
		{
			name: "message ref with nil read ignored instead of marking channel read",
			item: core.SourceReadState{ChannelRef: "ch-1", MessageRef: "msg-1", Read: nil, Unread: false},
			want: readStateIgnore,
		},
		{
			name: "message ref with nil read and unread true still ignored",
			item: core.SourceReadState{ChannelRef: "ch-1", MessageRef: "msg-1", Read: nil, Unread: true},
			want: readStateIgnore,
		},
		{
			name: "message ref with read true",
			item: core.SourceReadState{ChannelRef: "ch-1", MessageRef: "msg-1", Read: &readTrue},
			want: readStateMessage,
		},
		{
			name: "message ref with read false",
			item: core.SourceReadState{ChannelRef: "ch-1", MessageRef: "msg-1", Read: &readFalse},
			want: readStateMessage,
		},
		{
			name: "channel level read",
			item: core.SourceReadState{ChannelRef: "ch-1", Unread: false},
			want: readStateChannel,
		},
		{
			name: "channel level unread",
			item: core.SourceReadState{ChannelRef: "ch-1", Unread: true},
			want: readStateChannel,
		},
	}
	for _, tc := range cases {
		if got := classifyReadState(tc.item); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBatchSnapshotRestoresOriginsAndFollowChannels(t *testing.T) {
	acct1 := int64(10)
	acct2 := int64(20)
	b := &ingestBatch{
		origins: map[int64]channelOrigin{
			1: {system: "teams", accountID: &acct1},
		},
		followChannels: map[int64]followChannelMeta{
			1: {ref: "ch-1", accountID: &acct1},
		},
		authors:       map[string]int64{},
		created:       map[int64]bool{},
		groups:        map[int64][]int64{},
		channels:      map[string]channelRefEntry{},
		channelTitles: map[int64]string{},
		attachments:   map[int64]channelAttachment{},
		unattached:    map[int64]bool{},
		agendaSeries:  map[string]bool{"series-1": true},
	}

	snap := b.snapshot()
	b.origins[2] = channelOrigin{system: "mail", accountID: &acct2}
	b.followChannels[2] = followChannelMeta{ref: "ch-rolled-back", accountID: &acct2}
	b.agendaSeries["series-rolled-back"] = true
	b.restore(snap)

	if _, leaked := b.origins[2]; leaked {
		t.Error("origins leaked rolled-back channel id after restore")
	}
	if _, leaked := b.followChannels[2]; leaked {
		t.Error("followChannels leaked rolled-back channel id after restore")
	}
	if b.agendaSeries["series-rolled-back"] || !b.agendaSeries["series-1"] {
		t.Errorf("agendaSeries corrupted after restore: %+v", b.agendaSeries)
	}
	if b.origins[1].system != "teams" || b.followChannels[1].ref != "ch-1" {
		t.Errorf("existing channel cache entries corrupted after restore: origins=%+v follow=%+v",
			b.origins, b.followChannels)
	}
}

func TestCollectReactionInputsAndFilterSettledWakeups(t *testing.T) {
	col := core.Collection{
		Reactions: []core.SourceReactions{
			{ChannelRef: "ch-1", MessageRef: "m-1", Reactions: []core.SourceReaction{{Reaction: "like", AccountID: "u1"}}},
			{ChannelRef: "ch-empty", MessageRef: ""}, // cursor advances even with zero message items
		},
		IgnoredReactionChats: []string{"ch-ignored"},
		Messages: []core.SourceMessage{
			{Ref: "m-unread", Reactions: nil},                      // nil = reactions not read
			{Ref: "m-cleared", Reactions: []core.SourceReaction{}}, // non-nil empty = cleared
		},
	}
	items, refs := collectReactionInputs(col)
	if len(items) != 2 || items[0].MessageRef != "m-1" || items[1].MessageRef != "m-cleared" {
		t.Fatalf("collectReactionInputs items: got %+v", items)
	}
	if len(refs) != 3 || refs[0] != "ch-1" || refs[1] != "ch-empty" || refs[2] != "ch-ignored" {
		t.Fatalf("collectReactionInputs refs: got %+v", refs)
	}

	wakeups := []core.WakeupMessage{{ID: 10}, {ID: 11}, {ID: 12}}
	filtered := filterSettledWakeups(wakeups, []int64{11})
	if len(filtered) != 2 || filtered[0].ID != 10 || filtered[1].ID != 12 {
		t.Fatalf("filterSettledWakeups: got %+v, want [10, 12]", filtered)
	}
}

func TestParseReportedLimitsAndSelectEventsToReread(t *testing.T) {
	limits := parseReportedLimitsJSON(`{"limites_signalees":["m365_reactions_403:ch-x"]}`)
	if !limits["m365_reactions_403:ch-x"] {
		t.Errorf("expected m365_reactions_403 limit parsed: %+v", limits)
	}
	if bad := parseReportedLimitsJSON("{invalid"); len(bad) != 0 {
		t.Errorf("invalid json must return empty limits: %+v", bad)
	}

	now := "2026-10-16T12:00:00Z"
	missing := []core.StoredEventForAbsence{
		{ID: 1, Ref: "ev-moved", ICalUID: "uid-m"},
		{ID: 2, Ref: "ev-recent-reread", ICalUID: "uid-r"},
		{ID: 3, Ref: "ev-due", ICalUID: "uid-d"},
	}
	moved := map[string]core.MovedSeriesMatch{"uid-m": {Missing: missing[0], NewIndex: 0}}
	cursors := map[string]string{"relu:ev-recent-reread": "2026-10-16T06:00:00Z"}
	selected := selectEventsToReread(missing, moved, cursors, now)
	if len(selected) != 1 || selected[0].Ref != "ev-due" {
		t.Fatalf("selectEventsToReread: got %+v, want [ev-due]", selected)
	}

	merged := mergeRereadEvent(core.SourceEvent{Cancelled: true, Signature: "new-sig"}, core.StoredEventForAbsence{
		Ref: "ev-due", Start: "2026-10-18T10:00:00Z", End: "2026-10-18T11:00:00Z", Subject: "Standup",
	})
	if merged.Ref != "ev-due" || !merged.Reread || merged.Subject != "Standup" || merged.Start != "2026-10-18T10:00:00Z" {
		t.Fatalf("mergeRereadEvent did not fill empty fields from stored row: %+v", merged)
	}
}
