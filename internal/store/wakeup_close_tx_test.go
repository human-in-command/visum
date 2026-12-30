//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

type wakeupCloseRace struct {
	closer, writer     *DB
	channelID, request int64
	in                 WakeupCloseInput
}

func newWakeupCloseRace(t *testing.T) wakeupCloseRace {
	t.Helper()
	ctx := context.Background()
	path := t.TempDir() + "/wakeup-close.db"
	open := func(busyMs int) *DB {
		db, err := OpenDepotBusy(ctx, path, busyMs)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	r := wakeupCloseRace{closer: open(5000), writer: open(5000)}
	r.channelID, r.request = seedWakeupFixture(t, r.writer)
	r.in = WakeupCloseInput{
		WakeupID: 1, FollowUp: "rien", MessageStatus: "ignore", By: "assistant",
		Now: time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC), Location: time.UTC,
	}
	shown := WakeupShowInput{ID: 1, By: "assistant", Now: "2026-10-20T08:30:00Z"}
	if _, err := r.closer.recordWakeupShown(ctx, shown, []int64{r.request}, true); err != nil {
		t.Fatalf("record shown: %v", err)
	}
	return r
}

func (r wakeupCloseRace) closeBehind(t *testing.T, write func(context.Context, *sql.Conn) error) WakeupCloseResult {
	t.Helper()
	ctx := context.Background()
	var res WakeupCloseResult
	done := make(chan error, 1)
	err := r.writer.tx(ctx, func(c *sql.Conn) error {
		go func() {
			var err error
			res, err = r.closer.WakeupClose(ctx, r.in)
			done <- err
		}()
		time.Sleep(300 * time.Millisecond)
		return write(ctx, c)
	})
	if err != nil {
		t.Fatalf("concurrent write: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("close: %v", err)
	}
	return res
}

func TestWakeupCloseKeepsAConcurrentStatus(t *testing.T) {
	for _, status := range []string{"clos", "envoye"} {
		t.Run(status, func(t *testing.T) {
			r := newWakeupCloseRace(t)
			res := r.closeBehind(t, func(ctx context.Context, c *sql.Conn) error {
				return r.writer.AddStateOnConn(ctx, c, "message_statut", r.request, status, "assistant", "", 0,
					"2026-10-20T08:59:00Z")
			})
			if res.QualifiedMessages != 0 || res.OpenMessages != 0 {
				t.Fatalf("result: %+v", res)
			}
			if n := scalar(t, r.closer, "SELECT COUNT(*) FROM message WHERE id=? AND statut=?", r.request, status); n != 1 {
				t.Fatalf("the concurrent status %q was overwritten", status)
			}
			if n := scalar(t, r.closer, "SELECT COUNT(*) FROM message_statut WHERE message_id=?", r.request); n != 1 {
				t.Fatalf("status journal: %d rows", n)
			}
		})
	}
}

func TestWakeupCloseStaysOpenForAConcurrentMessage(t *testing.T) {
	r := newWakeupCloseRace(t)
	res := r.closeBehind(t, func(ctx context.Context, c *sql.Conn) error {
		added, err := c.ExecContext(ctx,
			"INSERT INTO message (canal_id, auteur_nom, recu_le, objet, corps_texte, a_pieces, statut) VALUES (?,?,?,?,?,?,?)",
			r.channelID, "Nadia Essai", "2026-10-20T08:59:00Z", "Renewal", "One more line.", 0, "nouveau")
		if err != nil {
			return err
		}
		id, err := added.LastInsertId()
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, "INSERT INTO reveil_message (reveil_id, message_id) VALUES (?,?)", 1, id)
		return err
	})
	if res.UnshownMessages != 1 || res.OpenMessages != 1 || res.QualifiedMessages != 1 {
		t.Fatalf("result: %+v", res)
	}
	if n := scalar(t, r.closer, "SELECT COUNT(*) FROM reveil WHERE id=1 AND pris_en_compte_le IS NULL"); n != 1 {
		t.Fatal("the wake-up was closed over a message nobody was shown")
	}
	if n := scalar(t, r.closer, "SELECT COUNT(*) FROM message WHERE id<>? AND corps_texte=? AND statut=?",
		r.request, "One more line.", "nouveau"); n != 1 {
		t.Fatal("the unshown message was qualified")
	}
}

func TestWakeupCloseDryRunTakesNoWriteTransaction(t *testing.T) {
	ctx := context.Background()
	r := newWakeupCloseRace(t)
	r.in.DryRun = true
	written := func() int64 {
		return scalar(t, r.closer, "SELECT (SELECT COUNT(*) FROM historique) + (SELECT COUNT(*) FROM message_statut)"+
			" + (SELECT COUNT(*) FROM rule_shown) + (SELECT COUNT(*) FROM reveil WHERE suite IS NOT NULL)")
	}
	before := written()
	var res WakeupCloseResult
	err := r.writer.tx(ctx, func(*sql.Conn) error {
		var err error
		res, err = r.closer.WakeupClose(ctx, r.in)
		return err
	})
	if err != nil {
		t.Fatalf("dry run while the database is being written: %v", err)
	}
	if !res.DryRun || res.QualifiedMessages != 1 || len(res.Warnings) != 0 {
		t.Fatalf("result: %+v", res)
	}
	if after := written(); after != before {
		t.Fatalf("dry run wrote: %d rows, then %d", before, after)
	}
}
