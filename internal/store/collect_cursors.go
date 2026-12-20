// Collection cursor persistence, rate-limit backoff and active account resolution (ported from
// `ligne_curseurs`, `lire_curseurs`, `ecrire_curseurs`, `compte_actif`, `compte_lu`,
// `_recul_restant` and `_noter_limitation` of `assistant/collecte.py` and `services_collecte.py`).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// RateLimitOutcome summarizes what RecordRateLimit wrote for a pass kind.
type RateLimitOutcome struct {
	NextBackoffSeconds int
	PauseSeconds       int
	PauseUntilISO      string
	Changed            bool
}

// ReadCursors reads the `etat` cursor row for (system, accountID), falling back to the legacy
// account 0 row only when no row exists for accountID (`ligne_curseurs` / `lire_curseurs`).
func (d *DB) ReadCursors(ctx context.Context, system string,
	accountID int64) (core.ConnectorCursors, *core.CursorRow, error) {
	var cursors core.ConnectorCursors
	var row *core.CursorRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		cursors, row, rerr = readCursorsOnConn(ctx, c, system, accountID)
		return rerr
	})
	return cursors, row, err
}

func readCursorsOnConn(ctx context.Context, c *sql.Conn, system string,
	accountID int64) (core.ConnectorCursors, *core.CursorRow, error) {
	rows, err := rowMap(ctx, c,
		"SELECT compte_id, valeur, maj_le FROM curseur WHERE systeme=? AND cle='etat'", system)
	if err != nil {
		return nil, nil, err
	}
	list := make([]core.CursorRow, 0, len(rows))
	for _, r := range rows {
		list = append(list, core.CursorRow{
			AccountID: rowIntValue(r, "compte_id"),
			Value:     rowString(r, "valeur"),
			UpdatedAt: rowString(r, "maj_le"),
		})
	}
	chosen := core.ChooseCursorRow(list, accountID)
	return core.ParseCursorValue(chosen), chosen, nil
}

// WriteCursors writes the `etat` cursor JSON for (system, accountID) (`ecrire_curseurs`).
func (d *DB) WriteCursors(ctx context.Context, system string, accountID int64,
	cursors core.ConnectorCursors, nowISO string) error {
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		return writeCursorsOnConn(ctx, c, system, accountID, cursors, nowISO)
	})
}

func writeCursorsOnConn(ctx context.Context, c *sql.Conn, system string, accountID int64,
	cursors core.ConnectorCursors, nowISO string) error {
	encoded, err := encodeCursorsJSON(cursors)
	if err != nil {
		return fmt.Errorf("encode cursors for %s: %w", system, err)
	}
	return setCursorOnConn(ctx, c, system, "etat", encoded, accountID, nowISO)
}

// MergeAndWritePassCursors atomically reads the live `etat` row, merges only the sections owned by
// passKind, rolls back any failed chats/mails/events, and writes the merged cursors back.
func (d *DB) MergeAndWritePassCursors(ctx context.Context, system string, accountID int64,
	passKind string, fresh core.ConnectorCursors, failedChats, failedMails, failedEvents []string,
	nowISO string) (core.ConnectorCursors, error) {
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	var out core.ConnectorCursors
	err := d.tx(ctx, func(c *sql.Conn) error {
		var merr error
		out, merr = mergeAndWritePassCursorsOnConn(ctx, c, system, accountID, passKind, fresh,
			failedChats, failedMails, failedEvents, nowISO)
		return merr
	})
	return out, err
}

// mergeAndWritePassCursorsOnConn reads the live `etat` row inside the open transaction, merges
// only the sections owned by passKind, rolls back any failed chats/mails/events, and writes back.
func mergeAndWritePassCursorsOnConn(ctx context.Context, c *sql.Conn, system string,
	accountID int64, passKind string, fresh core.ConnectorCursors,
	failedChats, failedMails, failedEvents []string, nowISO string) (core.ConnectorCursors, error) {
	current, _, err := readCursorsOnConn(ctx, c, system, accountID)
	if err != nil {
		return nil, err
	}
	merged := core.MergeCursors(current, fresh, core.CursorSectionsForPass(passKind))
	final := core.CursorsAfterErrors(current, merged, failedChats, failedMails, failedEvents)
	if err := writeCursorsOnConn(ctx, c, system, accountID, final, nowISO); err != nil {
		return nil, err
	}
	return final, nil
}

func encodeCursorsJSON(cursors core.ConnectorCursors) (string, error) {
	if cursors == nil {
		cursors = core.ConnectorCursors{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(cursors); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// BackoffRemaining returns how many seconds remain in the active 429 pause for passKind
// (`_recul_restant`), or 0 when no pause applies.
func (d *DB) BackoffRemaining(ctx context.Context, passKind, nowISO string) (int, error) {
	val, found, err := d.Setting(ctx, "recul_"+passKind+"_jusqua")
	if err != nil || !found {
		return 0, err
	}
	return core.PauseRemainingSeconds(val, nowISO), nil
}

// RecordRateLimit updates `recul_<passKind>_s` and `recul_<passKind>_jusqua` after a pass
// (`_noter_limitation`): doubles backoff on HTTP 429 (never below retryAfterMax), or resets to 0
// once a pass completes without 429.
func (d *DB) RecordRateLimit(ctx context.Context, passKind string, http429Count int,
	retryAfterMax float64, nowISO string) (RateLimitOutcome, error) {
	if nowISO == "" {
		nowISO = d.nowISO()
	}
	var out RateLimitOutcome
	err := d.tx(ctx, func(c *sql.Conn) error {
		var rerr error
		out, rerr = d.recordRateLimitOnConn(ctx, c, passKind, http429Count, retryAfterMax, nowISO)
		return rerr
	})
	return out, err
}

func (d *DB) recordRateLimitOnConn(ctx context.Context, c *sql.Conn, passKind string,
	http429Count int, retryAfterMax float64, nowISO string) (RateLimitOutcome, error) {
	keySec := "recul_" + passKind + "_s"
	keyUntil := "recul_" + passKind + "_jusqua"
	current, err := readBackoffSecondsOnConn(ctx, c, keySec)
	if err != nil {
		return RateLimitOutcome{}, err
	}
	if http429Count > 0 {
		return d.applyRateLimitBackoffOnConn(ctx, c, keySec, keyUntil, current, retryAfterMax, nowISO)
	}
	if current <= 0 {
		return RateLimitOutcome{}, nil
	}
	if err := d.writeRateLimitSettingsOnConn(ctx, c, keySec, "0", keyUntil, ""); err != nil {
		return RateLimitOutcome{}, err
	}
	return RateLimitOutcome{Changed: true}, nil
}

func readBackoffSecondsOnConn(ctx context.Context, c *sql.Conn, keySec string) (int, error) {
	curRaw, err := settingOnConn(ctx, c, keySec)
	if err != nil || curRaw == nil {
		return 0, err
	}
	return parseNonNegativeInt(valueText(curRaw)), nil
}

func parseNonNegativeInt(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (d *DB) applyRateLimitBackoffOnConn(ctx context.Context, c *sql.Conn, keySec, keyUntil string,
	current int, retryAfterMax float64, nowISO string) (RateLimitOutcome, error) {
	nowTime, err := core.ParseUTC(nowISO)
	if err != nil {
		return RateLimitOutcome{}, fmt.Errorf("record rate limit time: %w", err)
	}
	next, pause := core.BackoffAfter429(current, retryAfterMax)
	until := core.ToUTCISO(nowTime.Add(time.Duration(pause) * time.Second))
	if err := d.writeRateLimitSettingsOnConn(ctx, c, keySec, strconv.Itoa(next), keyUntil, until); err != nil {
		return RateLimitOutcome{}, err
	}
	return RateLimitOutcome{
		NextBackoffSeconds: next,
		PauseSeconds:       pause,
		PauseUntilISO:      until,
		Changed:            true,
	}, nil
}

func (d *DB) writeRateLimitSettingsOnConn(ctx context.Context, c *sql.Conn,
	keySec, secVal, keyUntil, untilVal string) error {
	if err := d.setSettingOnConn(ctx, c, keySec, secVal, "code", 0); err != nil {
		return err
	}
	return d.setSettingOnConn(ctx, c, keyUntil, untilVal, "code", 0)
}

// ActiveAccountForSystem returns (accountID, spaceID) for the first active configured account of
// system already stored in `compte` (`compte_actif` / `compte_lu`). Strictly read-only: returns
// (nil, nil) when no matching active account is in SQLite yet.
func (d *DB) ActiveAccountForSystem(ctx context.Context, accounts []core.Compte,
	spacesBySlug map[string]core.Espace, system string) (*int64, *int64, error) {
	active := core.FilterAccounts(accounts, spacesBySlug, core.AccountFilter{}, true)
	var accountID, spaceID *int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, acct := range active {
			if acct.Provider != system {
				continue
			}
			row, err := oneRow(ctx, c, "SELECT id, espace_id FROM compte WHERE slug=?", acct.Slug)
			if err != nil {
				return err
			}
			if row != nil {
				id := mustInt(row, "id")
				accountID = &id
				spaceID = intPtr(row, "espace_id")
				return nil
			}
		}
		return nil
	})
	return accountID, spaceID, err
}
