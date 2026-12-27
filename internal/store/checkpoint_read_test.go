package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func sharedCheckpointCursor(t *testing.T, db *DB) checkpointCursor {
	t.Helper()
	var cursor checkpointCursor
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		var err error
		cursor, err = checkpointCursorOnConn(context.Background(), c, core.MainWakeupKey)
		return err
	})
	if err != nil {
		t.Fatalf("read the shared checkpoint cursor: %v", err)
	}
	return cursor
}

func sameCursor(a, b checkpointCursor) bool {
	return sameOptional(a.previous, b.previous) && sameOptional(a.closed, b.closed) && sameOptional(a.readAt, b.readAt)
}

func sameOptional(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func TestCloseCheckpointReadMovesTheCursorToTheReadInstant(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
	res, err := db.CloseCheckpointRead(ctx, "08:00", now, now, time.UTC, "2026-12-24T10:00:00Z")
	if err != nil {
		t.Fatalf("close with a read instant: %v", err)
	}
	if res.CursorAfter != "2026-12-24T10:00:00Z" {
		t.Errorf("cursor after: %q", res.CursorAfter)
	}
	cursor := sharedCheckpointCursor(t, db)
	if cursor.previous == nil || *cursor.previous != "2026-12-24T10:00:00Z" {
		t.Errorf("the cursor is at the read instant: %v", cursor.previous)
	}
	if cursor.closed == nil || *cursor.closed != "2026-12-24 08:00" {
		t.Errorf("the checkpoint is closed: %v", cursor.closed)
	}
}

func TestCloseCheckpointWithoutReadInstantCursorsAtNow(t *testing.T) {
	db := openTestDB(t)
	now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
	res, err := db.CloseCheckpoint(context.Background(), "08:00", now, now, time.UTC)
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	if res.CursorAfter != "2026-12-24T10:05:00Z" {
		t.Errorf("cursor after without a read instant: %q", res.CursorAfter)
	}
}

func TestCloseCheckpointReadRefusesAnInstantOutOfRange(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
	before := sharedCheckpointCursor(t, db)
	if _, err := db.CloseCheckpointRead(ctx, "08:00", now, now, time.UTC, "2026-12-24T10:05:01Z"); !errors.Is(err, core.ErrReadAtFuture) {
		t.Errorf("a read after now: %v", err)
	}
	if _, err := db.CloseCheckpointRead(ctx, "08:00", now, now, time.UTC, "junk"); !errors.Is(err, core.ErrReadAtInvalid) {
		t.Errorf("an unreadable read: %v", err)
	}
	if cursor := sharedCheckpointCursor(t, db); !sameCursor(before, cursor) {
		t.Errorf("a refused close moves nothing: %+v, was %+v", cursor, before)
	}
	if _, err := db.CloseCheckpointRead(ctx, "08:00", now, now, time.UTC, "2026-12-24T10:00:00Z"); err != nil {
		t.Fatalf("close at 10:00: %v", err)
	}
	later := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	if _, err := db.CloseCheckpointRead(ctx, "13:00", later, later, time.UTC, "2026-12-24T09:59:59Z"); !errors.Is(err, core.ErrReadAtBeforePrevious) {
		t.Errorf("a read before the cursor: %v", err)
	}
	if cursor := sharedCheckpointCursor(t, db); cursor.previous == nil || *cursor.previous != "2026-12-24T10:00:00Z" {
		t.Errorf("the cursor never goes back: %v", cursor.previous)
	}
}

func TestFirstCheckpointCountsTheMessagesOfTheBaseSecond(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	base := "2026-12-24T10:00:00Z"
	sameSecond := base
	earlier := "2026-12-24T09:59:59Z"
	pairs := []TriagePair{
		{Message: TriageRow{ID: 1, CreatedAt: &sameSecond}, State: core.ProcessingState{State: core.StateToHandle}},
		{Message: TriageRow{ID: 2, CreatedAt: &earlier}, State: core.ProcessingState{State: core.StateToHandle}},
	}
	err := db.readConn(ctx, func(c *sql.Conn) error {
		first, _, err := db.sinceChosenPairs(ctx, c, pairs, 50, base, true)
		if err != nil {
			return err
		}
		if len(first) != 1 || first[0].Message.ID != 1 {
			t.Errorf("the first point counts the message of the base second: %d chosen", len(first))
		}
		later, _, err := db.sinceChosenPairs(ctx, c, pairs, 50, base, false)
		if err != nil {
			return err
		}
		if len(later) != 0 {
			t.Errorf("a later point stops at its cursor: %d chosen", len(later))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("choose the messages since the base: %v", err)
	}
}
