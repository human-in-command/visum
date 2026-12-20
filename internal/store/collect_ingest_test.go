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
	}

	snap := b.snapshot()
	b.origins[2] = channelOrigin{system: "mail", accountID: &acct2}
	b.followChannels[2] = followChannelMeta{ref: "ch-rolled-back", accountID: &acct2}
	b.restore(snap)

	if _, leaked := b.origins[2]; leaked {
		t.Error("origins leaked rolled-back channel id after restore")
	}
	if _, leaked := b.followChannels[2]; leaked {
		t.Error("followChannels leaked rolled-back channel id after restore")
	}
	if b.origins[1].system != "teams" || b.followChannels[1].ref != "ch-1" {
		t.Errorf("existing channel cache entries corrupted after restore: origins=%+v follow=%+v",
			b.origins, b.followChannels)
	}
}
