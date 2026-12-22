// Migration 58 (visum#843): the marks Visum sets on the owner's mails, one row per mail. They are kept apart from the
// send rows: a mark carries no text, counts in no send cap, and must not make its mail read as answered.

package store

import (
	"context"
	"database/sql"
)

func init() { registerMigration(58, migrate58MailMark) }

func migrate58MailMark(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	return execAll(ctx, c, `CREATE TABLE IF NOT EXISTS mail_mark (
  id INTEGER PRIMARY KEY, message_id INTEGER NOT NULL UNIQUE REFERENCES message(id),
  kind TEXT NOT NULL CHECK (kind IN ('flag','star')),
  state TEXT NOT NULL CHECK (state IN ('reserved','set','owner','removed','failed','uncertain')),
  origin TEXT NOT NULL CHECK (origin IN ('code','command')),
  attempted_at TEXT NOT NULL, parole_id INTEGER REFERENCES parole(id), detail TEXT)`)
}
