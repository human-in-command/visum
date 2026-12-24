// Rolling-window automatic-send caps (#674), enforced inside the reservation transaction.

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

// Notes chats and simulated sends are excluded; uncertain rows count, released (deleted) ones do not.
func autoSendTimestampsSinceSQL() string {
	// the cap itself reads `main` (guardAutoSendsSQL); this form, which the cut applies to, is what a reach shows
	return strings.ReplaceAll(guardAutoSendsSQL, "main.", "")
}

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

// Must run inside the same write transaction that inserts the `mode='auto'` row of `envoi`.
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

// Under a reach the count is what the reach shows.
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

func dayBefore(now time.Time) string { return core.ToUTCISO(now.UTC().Add(-core.AutoCapWindowDaily)) }
