// The delivery of wake-up signals after a pass commits (`_signer`), and the record of what each one came to,
// including the wake-ups a detached command holds while the previous agent still works (issue #840).

package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// SignalWakeups delivers wake-up notifications AFTER the pass transaction has committed (`_signer`)
// and records each delivery result in its own short transaction. A held wake-up is not a delivery: it
// has no outcome and is announced by a later start.
func (d *DB) SignalWakeups(ctx context.Context, notifier core.WakeupNotifier,
	toSignal []WakeupSignal, tr *core.Translator, nowFn func() string) ([]SignalOutcome, error) {
	if notifier == nil || len(toSignal) == 0 {
		return []SignalOutcome{}, nil
	}
	if tr == nil {
		tr = defaultPassTranslator()
	}
	if nowFn == nil {
		nowFn = d.nowISO
	}
	outcomes := make([]SignalOutcome, 0, len(toSignal))
	// A start announces the held wake-ups: one of them later in the same list is not offered again.
	announced := map[int64]bool{}
	for _, sig := range toSignal {
		if announced[sig.ID] {
			continue
		}
		path, err := d.signalPathOf(ctx, notifier, sig)
		if err != nil {
			return outcomes, err
		}
		if path.channel == nil {
			continue
		}
		sent, err := d.deliverSignal(ctx, path, sig, tr)
		if err != nil {
			return outcomes, err
		}
		if sent.heldNow {
			if err := d.holdWakeup(ctx, sig.ID, sent.detail); err != nil {
				return outcomes, err
			}
			continue
		}
		if err := d.recordSignal(ctx, sig.ID, sent, nowFn(), tr); err != nil {
			return outcomes, err
		}
		outcomes = append(outcomes, SignalOutcome{WakeupID: sig.ID, OK: sent.ok})
		if !sent.ok {
			continue
		}
		for _, id := range sent.held {
			announced[id] = true
			outcomes = append(outcomes, SignalOutcome{WakeupID: id, OK: true})
		}
	}
	return outcomes, nil
}

// signalSent is what a channel answered for one wake-up, with the held wake-ups its line announced.
type signalSent struct {
	ok, heldNow bool
	detail      string
	held        []int64
}

// signalPath is where one wake-up goes: the channel, nil when there is none, and the key it belongs to. own says the
// channel is the key's; otherwise the line goes through the main one, with the key's label in front.
type signalPath struct {
	channel core.WakeupNotifier
	keyID   int64
	own     bool
	label   string
	reason  string // the reason as that key reads it, the same as `wakeup show` (wakeup_reason.go)
}

// signalPathOf reads whose wake-up it is at the moment it is told, not when it was planned: a key revoked in between
// has given it back to the main path.
func (d *DB) signalPathOf(ctx context.Context, notifier core.WakeupNotifier, sig WakeupSignal) (signalPath, error) {
	var path signalPath
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT k.id, k.label, k.role FROM main.reveil r JOIN main.client_key k "+
			"ON k.id=r.client_key_id WHERE r.id=?", sig.ID)
		if err != nil {
			return err
		}
		var by core.KeyCaller
		if row != nil {
			path.keyID, path.label = mustInt(row, "id"), rowString(row, "label")
			by = core.KeyCaller{ID: path.keyID, Role: rowString(row, "role")}
		}
		told := map[string]any{"id": sig.ID, "motif": sig.Reason}
		err = d.showWakeupsToOnConn(ctx, c, by, told)
		path.reason = rowString(told, "motif")
		return err
	})
	path.channel, path.own = core.ChannelOf(notifier, path.keyID)
	return path, err
}

// deliverSignal hands one wake line to the channel; a channel error is a failed delivery.
func (d *DB) deliverSignal(ctx context.Context, path signalPath, sig WakeupSignal,
	tr *core.Translator) (signalSent, error) {
	line := core.WakeupSignalLine(sig.ID, path.reason, tr)
	if !path.own {
		line = core.KeyCardPrefix(path.label) + line
	}
	var sent signalSent
	var err error
	if holding, ok := path.channel.(core.HoldingNotifier); ok {
		if sent.held, err = d.heldWakeups(ctx, path, sig.ID); err != nil {
			return sent, err
		}
		sent.ok, sent.heldNow, sent.detail, err = holding.WakeAfterHeld(ctx, line, len(sent.held))
	} else {
		sent.ok, sent.detail, err = path.channel.Wake(ctx, line)
	}
	if err != nil {
		sent.ok, sent.detail = false, fmt.Sprintf("error: %s", err.Error())
	}
	sent.detail = core.TruncateRunesPrefix(strings.TrimSpace(sent.detail), core.NotifyDetailMaxRunes)
	return sent, nil
}

// heldWakeups are the open wake-ups still waiting for a start of the same channel, other than except: those of the key
// for its own channel, those of every path without a channel of its own for the main one.
func (d *DB) heldWakeups(ctx context.Context, path signalPath, except int64) ([]int64, error) {
	var ids []int64
	same := "COALESCE(client_key_id,0) NOT IN (SELECT client_key_id FROM main.client_key_wake)"
	if path.own {
		same = "client_key_id=" + strconv.FormatInt(path.keyID, 10)
	}
	err := d.tx(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT id FROM reveil WHERE pris_en_compte_le IS NULL AND suite IS NULL AND notify_ok IS NULL "+
				"AND notify_detail LIKE ? AND id<>? AND "+same+" ORDER BY id", core.WakeHeldPrefix+":%", except)
		if err != nil {
			return err
		}
		for _, r := range rows {
			ids = append(ids, mustInt(r, "id"))
		}
		return nil
	})
	return ids, err
}

// holdWakeup leaves a wake-up pending: not delivered and not failed, so the next pass offers it again.
func (d *DB) holdWakeup(ctx context.Context, id int64, detail string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		_, err := d.updateOnConn(ctx, c, "reveil", id, "code", 0,
			Field{Name: "notify_ok", Value: nil}, Field{Name: "notify_detail", Value: detail})
		return err
	})
}

// recordSignal writes the delivery result of one wake-up and, when it started, of those it announced.
func (d *DB) recordSignal(ctx context.Context, id int64, sent signalSent, nowISO string, tr *core.Translator) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if err := d.writeSignalOnConn(ctx, c, id, sent.ok, sent.detail, nowISO); err != nil {
			return err
		}
		if !sent.ok {
			return nil
		}
		announced := tr.T("msg.notification.wake_announced_with", core.IntParam("id", id))
		for _, other := range sent.held {
			if err := d.writeSignalOnConn(ctx, c, other, true, announced, nowISO); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) writeSignalOnConn(ctx context.Context, c *sql.Conn, id int64, ok bool, detail, nowISO string) error {
	notifyOK, signAfter := int64(0), "0"
	if ok {
		notifyOK, signAfter = 1, "1"
	}
	if _, err := d.updateOnConn(ctx, c, "reveil", id, "code", 0,
		Field{Name: "notify_ok", Value: notifyOK},
		Field{Name: "notify_detail", Value: detail},
	); err != nil {
		return err
	}
	_, err := d.insertOnConn(ctx, c, "historique", "code", 0, false,
		Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: id},
		Field{Name: "champ", Value: "signe"}, Field{Name: "avant", Value: nil},
		Field{Name: "apres", Value: signAfter}, Field{Name: "par", Value: "code"},
		Field{Name: "le", Value: nowISO},
	)
	return err
}

// RecordWakeTest is the journal line of one `wakeup test` run: what it came to, on no wake-up.
func (d *DB) RecordWakeTest(ctx context.Context, status, actor, nowISO string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		_, err := d.insertOnConn(ctx, c, "historique", actor, 0, false,
			Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: int64(0)},
			Field{Name: "champ", Value: "essai"}, Field{Name: "avant", Value: nil},
			Field{Name: "apres", Value: status}, Field{Name: "par", Value: actor},
			Field{Name: "le", Value: nowISO},
		)
		return err
	})
}
