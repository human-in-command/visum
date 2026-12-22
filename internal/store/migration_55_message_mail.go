// Migration 55 (visum#812): the typed mail fields in a 1:1 extension of `message`, the list identifiers
// in their own table, and the address roles of a mail beside `to` and `cc`. The CHECK lists are written
// out here and pinned to core's by a test: a released migration never follows a list that moves.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

func init() { registerMigration(55, migrate55MessageMail) }

const sqlMailList = `CREATE TABLE mail_list (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  list_id TEXT NOT NULL UNIQUE
)`

const sqlMessageMail = `CREATE TABLE message_mail (
  message_id INTEGER PRIMARY KEY REFERENCES message(id),
  cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  kind TEXT CHECK (kind IN ('ordinary','invitation','delivery_report','read_report','auto_reply','absent')),
  auto_submitted TEXT CHECK (auto_submitted IN ('no','auto_generated','auto_replied','absent','other')),
  precedence TEXT CHECK (precedence IN ('bulk','list','junk','absent','other')),
  mail_list_id INTEGER REFERENCES mail_list(id),
  unsubscribe TEXT CHECK (unsubscribe IN ('none','link','one_click','absent')),
  importance TEXT CHECK (importance IN ('low','normal','high','absent','other')),
  read_receipt_requested INTEGER CHECK (read_receipt_requested IN (0,1)),
  dmarc TEXT CHECK (dmarc IN ('pass','fail','none','absent')),
  notification_reason TEXT CHECK (notification_reason IN ('assigned','author','ci_activity','comment',
    'manual','mentioned','push','review_requested','security_alert','state_change','subscribed','team_mention',
    'own_activity','alert_triggered','alert_acknowledged','alert_resolved','alert_ignored','incident_triggered',
    'incident_acknowledged','incident_resolved','incident_ignored','absent','other')),
  flagged INTEGER CHECK (flagged IN (0,1)),
  in_reply_to TEXT,
  parser_version INTEGER NOT NULL,
  reread_state TEXT CHECK (reread_state IN ('source_absent'))
)`

// The roles of a recipient row, before and after.
const (
	recipientRolesBefore = "CHECK (role IN ('to','cc'))"
	recipientRolesAfter  = "CHECK (role IN ('to','cc','bcc','reply_to','sender'))"
)

// migrate55MessageMail creates the two tables and widens the recipient roles. Old mails get no row.
func migrate55MessageMail(ctx context.Context, c *sql.Conn, _ *migrationEnv) error {
	if err := createOnce("mail_list", sqlMailList)(ctx, c, nil); err != nil {
		return err
	}
	if err := createOnce("message_mail", sqlMessageMail)(ctx, c, nil); err != nil {
		return err
	}
	return widenRecipientRoles(ctx, c)
}

// widenRecipientRoles makes message_destinataire again with the wider CHECK and its three indexes.
func widenRecipientRoles(ctx context.Context, c *sql.Conn) error {
	old, err := tableSQL(ctx, c, "message_destinataire")
	if err != nil || strings.Contains(old, recipientRolesAfter) {
		return err
	}
	open := strings.Index(old, "(")
	if open < 0 || !strings.Contains(old, recipientRolesBefore) {
		return errors.New("message_destinataire has an unexpected shape, left as it is")
	}
	created := "CREATE TABLE message_destinataire_new " +
		strings.Replace(old[open:], recipientRolesBefore, recipientRolesAfter, 1)
	return execAll(ctx, c, created,
		"INSERT INTO message_destinataire_new SELECT * FROM message_destinataire",
		"DROP TABLE message_destinataire",
		"ALTER TABLE message_destinataire_new RENAME TO message_destinataire",
		"CREATE INDEX message_destinataire_m ON message_destinataire (message_id)",
		"CREATE INDEX message_destinataire_p ON message_destinataire (personne_id)",
		"CREATE UNIQUE INDEX message_destinataire_u ON message_destinataire "+
			"(message_id, COALESCE(lower(mail),''), COALESCE(nom,''), role)")
}
