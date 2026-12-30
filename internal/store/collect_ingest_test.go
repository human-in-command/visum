package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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
			{ChannelRef: "ch-empty", MessageRef: ""},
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
	kept := settleWakeupsByReaction(wakeups, []int64{10, 11}, map[int64]bool{10: true})
	if len(kept) != 2 || kept[0].ID != 10 || !kept[0].ReactedAfterSend || kept[1].ID != 12 || kept[1].ReactedAfterSend {
		t.Fatalf("settleWakeupsByReaction: got %+v, want [10(reacted), 12]", kept)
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

func ingestEditMessage(t *testing.T, db *DB, ref, body, editedAt string) IngestResult {
	t.Helper()
	ctx := context.Background()
	col := core.Collection{
		Messages: []core.SourceMessage{
			{
				Ref:        ref,
				ChannelRef: "ch-edit",
				ReceivedAt: "2026-10-20T10:00:00Z",
				Body:       body,
				EditedAt:   editedAt,
			},
		},
	}
	res, err := db.IngestCollection(ctx, col, IngestOptions{
		System:   "demo",
		Now:      "2026-10-20T10:00:00Z",
		Location: time.UTC,
	})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	return res
}

func messageEditedAt(t *testing.T, db *DB, ref string) (string, string) {
	t.Helper()
	ctx := context.Background()
	var body, edited string
	err := db.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT corps_texte, edited_at FROM message WHERE ref_message=?", ref)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("message %s not found", ref)
		}
		body = rowString(row, "corps_texte")
		edited = rowString(row, "edited_at")
		return nil
	})
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	return body, edited
}

func TestIngestEditUpdatesBodyAndEditedAt(t *testing.T) {
	db := openTestDB(t)

	res := ingestEditMessage(t, db, "msg-edit-1", "original body", "")
	if res.Counts.Inserted != 1 {
		t.Fatalf("first insert: got %d, want 1", res.Counts.Inserted)
	}
	body, edited := messageEditedAt(t, db, "msg-edit-1")
	if body != "original body" || edited != "" {
		t.Fatalf("first insert: body=%q edited=%q, want %q %q", body, edited, "original body", "")
	}

	res = ingestEditMessage(t, db, "msg-edit-1", "edited body", "2026-10-20T11:00:00Z")
	if res.Counts.AlreadyKnown != 1 {
		t.Fatalf("edit ingest: got %d already_known, want 1", res.Counts.AlreadyKnown)
	}
	body, edited = messageEditedAt(t, db, "msg-edit-1")
	if body != "edited body" || edited != "2026-10-20T11:00:00Z" {
		t.Fatalf("edit ingest: body=%q edited=%q, want %q %q", body, edited, "edited body", "2026-10-20T11:00:00Z")
	}
	var ftsEdited, ftsOriginal []string
	var ferr error
	ferr = db.readConn(context.Background(), func(c *sql.Conn) error {
		ftsEdited, ferr = ftsNames(t, c, "edited")
		if ferr != nil {
			return ferr
		}
		ftsOriginal, ferr = ftsNames(t, c, "original")
		return ferr
	})
	if ferr != nil {
		t.Fatalf("read FTS5: %v", ferr)
	}
	if strings.Join(ftsEdited, ",") == "" {
		t.Error("FTS5 after edit: 'edited' not found in index")
	}
	if strings.Join(ftsOriginal, ",") != "" {
		t.Errorf("FTS5 after edit: 'original' still indexed: got %v, want none", ftsOriginal)
	}
}

func ftsNames(t *testing.T, c *sql.Conn, term string) ([]string, error) {
	t.Helper()
	rows, err := c.QueryContext(context.Background(),
		"SELECT CAST(rowid AS TEXT) FROM message_fts WHERE message_fts MATCH ? ORDER BY rowid", term)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func TestIngestEditOlderEditedAtIsIgnored(t *testing.T) {
	db := openTestDB(t)

	ingestEditMessage(t, db, "msg-edit-2", "original body", "2026-10-20T11:00:00Z")

	res := ingestEditMessage(t, db, "msg-edit-2", "newer body", "2026-10-20T09:00:00Z")
	if res.Counts.AlreadyKnown != 1 {
		t.Fatalf("older edit: got %d already_known, want 1", res.Counts.AlreadyKnown)
	}
	body, edited := messageEditedAt(t, db, "msg-edit-2")
	if body != "original body" || edited != "2026-10-20T11:00:00Z" {
		t.Fatalf("older edit: body=%q edited=%q, want %q %q", body, edited, "original body", "2026-10-20T11:00:00Z")
	}
}

func TestIngestEditSameEditedAtAndBodyIsNoop(t *testing.T) {
	db := openTestDB(t)

	ingestEditMessage(t, db, "msg-edit-3", "same body", "2026-10-20T11:00:00Z")

	res := ingestEditMessage(t, db, "msg-edit-3", "same body", "2026-10-20T11:00:00Z")
	if res.Counts.AlreadyKnown != 1 {
		t.Fatalf("same edit: got %d already_known, want 1", res.Counts.AlreadyKnown)
	}
	body, edited := messageEditedAt(t, db, "msg-edit-3")
	if body != "same body" || edited != "2026-10-20T11:00:00Z" {
		t.Fatalf("same edit: body=%q edited=%q, want %q %q", body, edited, "same body", "2026-10-20T11:00:00Z")
	}
}

func TestIngestEditEmptyEditedAtIsNoop(t *testing.T) {
	db := openTestDB(t)

	ingestEditMessage(t, db, "msg-edit-4", "original body", "2026-10-20T11:00:00Z")

	res := ingestEditMessage(t, db, "msg-edit-4", "different body", "")
	if res.Counts.AlreadyKnown != 1 {
		t.Fatalf("empty edited_at: got %d already_known, want 1", res.Counts.AlreadyKnown)
	}
	body, edited := messageEditedAt(t, db, "msg-edit-4")
	if body != "original body" || edited != "2026-10-20T11:00:00Z" {
		t.Fatalf("empty edited_at: body=%q edited=%q, want %q %q", body, edited, "original body", "2026-10-20T11:00:00Z")
	}
}

func TestIngestEditPreservesStatut(t *testing.T) {
	db := openTestDB(t)

	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre) VALUES ('demo','chat_1a1','ch-edit-statut','Canal')")
	cid := scalar(t, db, "SELECT MAX(id) FROM canal")
	execState(t, db,
		"INSERT INTO message (canal_id, ref_message, recu_le, corps_texte, statut, edited_at) "+
			"VALUES (?, 'msg-edit-5', '2026-10-20T10:00:00Z', 'original', 'clos', '2026-10-20T10:00:00Z')", cid)

	res := ingestEditMessage(t, db, "msg-edit-5", "edited body", "2026-10-20T11:00:00Z")
	if res.Counts.AlreadyKnown != 1 {
		t.Fatalf("statut-preserving edit: got %d already_known, want 1", res.Counts.AlreadyKnown)
	}
	var statut string
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		return c.QueryRowContext(context.Background(),
			"SELECT statut FROM message WHERE ref_message=?", "msg-edit-5").Scan(&statut)
	})
	if err != nil {
		t.Fatalf("read statut: %v", err)
	}
	if statut != "clos" {
		t.Fatalf("statut after edit: %q, want %q", statut, "clos")
	}
	body, edited := messageEditedAt(t, db, "msg-edit-5")
	if body != "edited body" || edited != "2026-10-20T11:00:00Z" {
		t.Fatalf("statut-preserving edit: body=%q edited=%q, want %q %q", body, edited, "edited body", "2026-10-20T11:00:00Z")
	}
}

func TestIngestNotesAttributesToTheOwnerOnlyTheirAccount(t *testing.T) {
	db := openTestDB(t)
	message := func(ref string, fromOwner bool) core.SourceMessage {
		return core.SourceMessage{ChannelRef: "notes-ref", Ref: ref, FromOwner: fromOwner,
			Author: core.SourcePerson{Name: "Alex Sample"}, ReceivedAt: "2026-10-20T09:00:00Z", Body: "a note"}
	}
	_, err := db.IngestCollection(context.Background(), core.Collection{
		Channels: []core.SourceChannel{{Ref: "notes-ref", Type: core.ChannelNotes}},
		Messages: []core.SourceMessage{message("from-owner", true), message("from-other", false)},
	}, IngestOptions{System: "demo", Now: "2026-10-20T10:00:00Z", Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]int64{"from-owner": 1, "from-other": 0} {
		row := storeOne(t, db, "SELECT de_titulaire FROM message WHERE ref_message=?", ref)
		if row == nil || row["de_titulaire"] != want {
			t.Errorf("%s: owner flag %v, want %d", ref, row, want)
		}
	}
}
