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

// readAutoSendTimesSinceOnConn reads the UTC send timestamps (`envoi.le`) strictly after sinceISO.
func readAutoSendTimesSinceOnConn(ctx context.Context, c *sql.Conn, query, sinceISO string) ([]string, error) {
	rows, err := c.QueryContext(ctx, query, sinceISO)
	if err != nil {
		return nil, fmt.Errorf("count automatic sends since %s: %w", sinceISO, err)
	}
	defer func() { _ = rows.Close() }()
	var times []string
	for rows.Next() {
		var le string
		if err := rows.Scan(&le); err != nil {
			return nil, fmt.Errorf("scan automatic send timestamp: %w", err)
		}
		times = append(times, le)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read automatic send timestamps: %w", err)
	}
	return times, nil
}

// checkAutoSendCapOnConn enforces active hourly and daily automatic-send caps inside the same
// write transaction that inserts an `envoi` row with `mode='auto'`.
func checkAutoSendCapOnConn(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location,
	tr *core.Translator) error {
	caps, err := readAutoSendCapsOnConn(ctx, c)
	if err != nil || !caps.Active() {
		return err
	}
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return fmt.Errorf("parse reservation timestamp %q: %w", nowISO, err)
	}
	window := core.AutoCapWindowHourly
	if caps.Daily > 0 {
		window = core.AutoCapWindowDaily
	}
	sinceISO := core.ToUTCISO(now.Add(-window))
	times, err := readAutoSendTimesSinceOnConn(ctx, c, guardAutoSendsSQL, sinceISO)
	if err != nil {
		return err
	}
	if refusals := core.EvaluateAutoSendCaps(caps, times, now, loc, tr); len(refusals) > 0 {
		return core.NewRefusals(refusals...)
	}
	return nil
}

// AutoSendCapSnapshot reads active automatic-send caps and counts in both rolling windows for
// `state` and `welcome` without modifying `state_read.go` or `welcome.go`.
func (d *DB) AutoSendCapSnapshot(ctx context.Context, now time.Time) (core.AutoSendCaps, core.AutoSendCapStatus, error) {
	var caps core.AutoSendCaps
	var status core.AutoSendCapStatus
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		caps, rerr = readAutoSendCapsOnConn(ctx, c)
		if rerr != nil || !caps.Active() {
			return rerr
		}
		sinceISO := core.ToUTCISO(now.UTC().Add(-core.AutoCapWindowDaily))
		times, rerr := readAutoSendTimesSinceOnConn(ctx, c, autoSendTimestampsSinceSQL(), sinceISO)
		if rerr != nil {
			return rerr
		}
		status = core.ComputeAutoSendCapStatus(caps, times, now.UTC())
		return nil
	})
	return caps, status, err
}
