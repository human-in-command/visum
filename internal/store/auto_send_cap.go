// Rolling-window counting and transaction-level enforcement of optional hourly and daily
// automatic-send caps (#674): reads `setting.auto_cap_hourly` and `setting.auto_cap_daily` from
// `reglage`, counts real automatic external sends in `envoi` (excluding self-notes channels and
// simulated rows), and refuses inside the reservation transaction when a configured cap is reached.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// autoSendTimestampsSinceSQL builds the SQL query reading UTC send timestamps (`envoi.le`) of
// automatic external sends since the window lower bound. Self-notes chats (`canal.type='notes'`)
// and simulated sends (`simule<>0`) are excluded; uncertain and completed rows count, while
// released (deleted) rows do not.
func autoSendTimestampsSinceSQL() string {
	// the cap itself reads `main` (guardAutoSendsSQL); this form, which the cut applies to, is what a reach shows
	return strings.ReplaceAll(guardAutoSendsSQL, "main.", "")
}

// readAutoCapOnConn reads one global automatic-send cap setting from `reglage` on an open conn.
func readAutoCapOnConn(ctx context.Context, c *sql.Conn, name string) (int, error) {
	raw, err := settingOnConn(ctx, c, core.SettingKey(name, ""))
	if err != nil {
		return 0, err
	}
	switch v := raw.(type) {
	case nil:
		return 0, nil
	case string:
		return core.ParseAutoCapValue(v, true), nil
	case []byte:
		return core.ParseAutoCapValue(string(v), true), nil
	default:
		return core.ParseAutoCapValue(fmt.Sprintf("%v", v), true), nil
	}
}

// readAutoSendCapsOnConn reads both global automatic-send cap settings on an open connection.
func readAutoSendCapsOnConn(ctx context.Context, c *sql.Conn) (core.AutoSendCaps, error) {
	hourly, err := readAutoCapOnConn(ctx, c, core.SettingAutoCapHourly)
	if err != nil {
		return core.AutoSendCaps{}, err
	}
	daily, err := readAutoCapOnConn(ctx, c, core.SettingAutoCapDaily)
	if err != nil {
		return core.AutoSendCaps{}, err
	}
	return core.AutoSendCaps{Hourly: hourly, Daily: daily}, nil
}

// scopedCapsOnConn reads the caps the caller sends under: the global ones and, with a key, its own (#797).
func (d *DB) scopedCapsOnConn(ctx context.Context, c *sql.Conn) (core.ScopedCaps, error) {
	global, err := readAutoSendCapsOnConn(ctx, c)
	if err != nil || d.keyCaller.ID == 0 {
		return core.ScopedCaps{Global: global}, err
	}
	row, err := oneRow(ctx, c, guardKeyCapsSQL, d.keyCaller.ID)
	if err != nil {
		return core.ScopedCaps{}, fmt.Errorf("read the caps of the client key #%d: %w", d.keyCaller.ID, err)
	}
	if row == nil {
		return core.ScopedCaps{}, fmt.Errorf("read the caps of the client key #%d: %w", d.keyCaller.ID, sql.ErrNoRows)
	}
	return core.ScopedCaps{Global: global, Key: clientKeyCaps(row)}, nil
}

// readAutoSendsSinceOnConn reads the automatic sends strictly after sinceISO, each with the key that made it.
func readAutoSendsSinceOnConn(ctx context.Context, c *sql.Conn, query, sinceISO string) ([]core.AutoSend, error) {
	rows, err := c.QueryContext(ctx, query, sinceISO)
	if err != nil {
		return nil, fmt.Errorf("count automatic sends since %s: %w", sinceISO, err)
	}
	defer func() { _ = rows.Close() }()
	var sends []core.AutoSend
	for rows.Next() {
		var send core.AutoSend
		if err := rows.Scan(&send.AtUTC, &send.KeyID); err != nil {
			return nil, fmt.Errorf("scan automatic send: %w", err)
		}
		sends = append(sends, send)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read automatic sends: %w", err)
	}
	return sends, nil
}

// checkAutoSendCapOnConn enforces the active automatic-send caps, the global ones and those of the caller's key, inside
// the same write transaction that inserts an `envoi` row with `mode='auto'`.
func (d *DB) checkAutoSendCapOnConn(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location,
	tr *core.Translator) error {
	caps, err := d.scopedCapsOnConn(ctx, c)
	if err != nil || !caps.Active() {
		return err
	}
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return fmt.Errorf("parse reservation timestamp %q: %w", nowISO, err)
	}
	window := core.AutoCapWindowHourly
	if caps.Global.Daily > 0 || caps.Key.Daily > 0 {
		window = core.AutoCapWindowDaily
	}
	sends, err := readAutoSendsSinceOnConn(ctx, c, guardAutoSendsSQL, core.ToUTCISO(now.Add(-window)))
	if err != nil {
		return err
	}
	if refusals := core.EvaluateScopedCaps(caps, sends, d.keyCaller.ID, now, loc, tr); len(refusals) > 0 {
		return core.NewRefusals(refusals...)
	}
	return nil
}

// AutoSendCapSnapshot reads the global automatic-send caps and their counts in both rolling windows, for `state` and
// `welcome`. Under a reach the count is what the reach shows.
func (d *DB) AutoSendCapSnapshot(ctx context.Context, now time.Time) (core.AutoSendCaps, core.AutoSendCapStatus, error) {
	var caps core.AutoSendCaps
	var status core.AutoSendCapStatus
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		caps, rerr = readAutoSendCapsOnConn(ctx, c)
		if rerr != nil || !caps.Active() {
			return rerr
		}
		sends, rerr := readAutoSendsSinceOnConn(ctx, c, autoSendTimestampsSinceSQL(), dayBefore(now))
		if rerr != nil {
			return rerr
		}
		status = core.ComputeAutoSendCapStatus(caps, core.SendTimes(sends), now.UTC())
		return nil
	})
	return caps, status, err
}

// dayBefore is the lower bound of the longest window of the caps.
func dayBefore(now time.Time) string { return core.ToUTCISO(now.UTC().Add(-core.AutoCapWindowDaily)) }
