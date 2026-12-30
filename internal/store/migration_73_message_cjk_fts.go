// Migration 73 (visum#1076): companion FTS5 table for unspaced CJK text (Han, Hiragana, Katakana) and dirty queue for
// raw SQL inserts or updates so reads stay strictly read-only while non-CJK databases store zero rows in the CJK index.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

func init() { registerMigration(73, migrate73MessageCJKFTS) }

const sqlMessageCJKGlob = "*[\u3005-\u3007\u3040-\u30ff\u3400-\u9fff\uf900-\ufaff\uff66-\uff9f\U00020000-\U000323af]*"

const sqlMessageCJKNewHasCJK = "(COALESCE(new.objet,'') GLOB '" + sqlMessageCJKGlob +
	"' OR COALESCE(new.corps_texte,'') GLOB '" + sqlMessageCJKGlob + "')"

const sqlMessageCJKOldHasCJK = "(COALESCE(old.objet,'') GLOB '" + sqlMessageCJKGlob +
	"' OR COALESCE(old.corps_texte,'') GLOB '" + sqlMessageCJKGlob + "')"

const (
	sqlMessageCJKFTS   = "CREATE VIRTUAL TABLE IF NOT EXISTS message_cjk_fts USING fts5 (objet, corps_texte)"
	sqlMessageCJKDirty = "CREATE TABLE IF NOT EXISTS message_cjk_dirty (message_id INTEGER PRIMARY KEY)"
	sqlMessageCJKAI    = "CREATE TRIGGER IF NOT EXISTS message_cjk_ai AFTER INSERT ON message " +
		"WHEN " + sqlMessageCJKNewHasCJK + " BEGIN " +
		"INSERT OR IGNORE INTO message_cjk_dirty (message_id) VALUES (new.id); END"
	sqlMessageCJKAU = "CREATE TRIGGER IF NOT EXISTS message_cjk_au AFTER UPDATE OF objet, corps_texte ON message " +
		"WHEN (" + sqlMessageCJKOldHasCJK + " OR " + sqlMessageCJKNewHasCJK + ") BEGIN " +
		"DELETE FROM message_cjk_fts WHERE rowid = old.id; " +
		"DELETE FROM message_cjk_dirty WHERE message_id = old.id; " +
		"INSERT OR IGNORE INTO message_cjk_dirty (message_id) SELECT new.id WHERE " + sqlMessageCJKNewHasCJK + "; END"
	sqlMessageCJKAD = "CREATE TRIGGER IF NOT EXISTS message_cjk_ad AFTER DELETE ON message BEGIN " +
		"DELETE FROM message_cjk_fts WHERE rowid = old.id; " +
		"DELETE FROM message_cjk_dirty WHERE message_id = old.id; END"
)

type cjkBackfillRow struct {
	id      int64
	subject sql.NullString
	body    sql.NullString
}

func migrate73MessageCJKFTS(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	if err := execAll(ctx, c,
		sqlMessageCJKFTS,
		sqlMessageCJKDirty,
		sqlMessageCJKAI,
		sqlMessageCJKAU,
		sqlMessageCJKAD,
	); err != nil {
		return err
	}
	return backfillMessageCJKFTS(ctx, c)
}

func backfillMessageCJKFTS(ctx context.Context, c *sql.Conn) error {
	if _, err := c.ExecContext(ctx, "DELETE FROM message_cjk_fts"); err != nil {
		return fmt.Errorf("clear message_cjk_fts: %w", err)
	}
	pending, err := readCJKBackfillRows(ctx, c)
	if err != nil {
		return err
	}
	for _, row := range pending {
		var subject, body any
		if row.subject.Valid {
			subject = core.SegmentCJKForFTS(row.subject.String)
		}
		if row.body.Valid {
			body = core.SegmentCJKForFTS(row.body.String)
		}
		if _, err := c.ExecContext(ctx,
			"INSERT INTO message_cjk_fts (rowid, objet, corps_texte) VALUES (?,?,?)",
			row.id, subject, body); err != nil {
			return fmt.Errorf("backfill message_cjk_fts #%d: %w", row.id, err)
		}
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM message_cjk_dirty"); err != nil {
		return fmt.Errorf("clear message_cjk_dirty: %w", err)
	}
	return nil
}

func readCJKBackfillRows(ctx context.Context, c *sql.Conn) (_ []cjkBackfillRow, err error) {
	rows, err := c.QueryContext(ctx, "SELECT id, objet, corps_texte FROM message")
	if err != nil {
		return nil, fmt.Errorf("read messages for CJK backfill: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var out []cjkBackfillRow
	for rows.Next() {
		var row cjkBackfillRow
		if err := rows.Scan(&row.id, &row.subject, &row.body); err != nil {
			return nil, fmt.Errorf("scan message for CJK backfill: %w", err)
		}
		if core.ContainsCJK(row.subject.String) || core.ContainsCJK(row.body.String) {
			out = append(out, row)
		}
	}
	return out, rows.Err()
}
