// The body and the status are never written here. A person is only looked up, never created:
// a refetch adds no one to the address book (visum#816).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// With accountID, only its channels and the historical ones without an account.
// Sealed mails are only counted (second result): skipped, never read.
func (d *DB) MailFieldLines(ctx context.Context, provider string, accountID *int64) ([]core.RefetchMailLine, int, error) {
	var lines []core.RefetchMailLine
	sealed := 0
	err := d.readConn(ctx, func(c *sql.Conn) error {
		from := `FROM message m JOIN canal c ON c.id=m.canal_id
			LEFT JOIN message_mail mm ON mm.message_id=m.id
			WHERE c.systeme=? AND c.type='conversation_mail' AND m.ref_message IS NOT NULL
			  AND (mm.message_id IS NULL OR (mm.parser_version<? AND mm.reread_state IS NULL))`
		args := []any{provider, core.MailParserVersion}
		if accountID != nil {
			from += " AND (c.compte_id=? OR c.compte_id IS NULL)"
			args = append(args, *accountID)
		}
		rows, err := rowMap(ctx, c, "SELECT m.id, m.ref_message, m.recu_le "+from+" AND "+unsealedMessageCondition("m"), args...)
		if err != nil {
			return err
		}
		lines = make([]core.RefetchMailLine, 0, len(rows))
		for _, row := range rows {
			lines = append(lines, core.RefetchMailLine{ID: mustInt(row, "id"),
				Ref: rowString(row, "ref_message"), ReceivedAt: rowString(row, "recu_le")})
		}
		count, err := rowMap(ctx, c, "SELECT COUNT(*) AS n "+from+" AND "+sealedMessageCondition("m"), args...)
		if err != nil {
			return err
		}
		if len(count) > 0 {
			sealed = int(mustInt(count[0], "n"))
		}
		return nil
	})
	return lines, sealed, err
}

// A mail the source no longer has is marked, its row kept, so that a later run does not select it again.
func (d *DB) WriteMailFields(ctx context.Context, batch []core.RefetchMailBatch) error {
	if len(batch) == 0 {
		return nil
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, item := range batch {
			if item.Facts == nil {
				if _, err := c.ExecContext(ctx,
					"INSERT INTO message_mail (message_id, parser_version, reread_state) VALUES (?,?,'source_absent') "+
						"ON CONFLICT(message_id) DO UPDATE SET reread_state='source_absent'",
					item.ID, core.MailParserVersion); err != nil {
					return fmt.Errorf("mark the mail #%d gone at the source: %w", item.ID, err)
				}
				continue
			}
			if err := replaceMailFields(ctx, c, item.ID, *item.Facts); err != nil {
				return err
			}
		}
		return nil
	})
}

func replaceMailFields(ctx context.Context, c *sql.Conn, messageID int64, f core.SourceMailFacts) error {
	listID := Field{Name: "mail_list_id", Value: nil}
	if f.ListID != "" {
		id, err := mailListIDOnConn(ctx, c, f.ListID)
		if err != nil {
			return err
		}
		listID.Value = id
	}
	own, err := ownerFactsOnConn(ctx, c, messageID, f)
	if err != nil {
		return err
	}
	values := append(mailFactsFields(own), listID, Field{Name: "reread_state", Value: nil})
	names, args, err := fields(values)
	if err != nil {
		return err
	}
	existing, err := oneRow(ctx, c, "SELECT message_id FROM message_mail WHERE message_id=?", messageID)
	if err != nil {
		return err
	}
	if existing == nil {
		_, err = c.ExecContext(ctx, fmt.Sprintf("INSERT INTO message_mail (message_id,%s) VALUES (?,%s)",
			strings.Join(names, ","), placeHolders(len(names))), append([]any{messageID}, args...)...)
	} else {
		assign := make([]string, len(names))
		for i, name := range names {
			assign[i] = name + "=?"
		}
		_, err = c.ExecContext(ctx, fmt.Sprintf("UPDATE message_mail SET %s WHERE message_id=?", strings.Join(assign, ",")),
			append(args, messageID)...)
	}
	if err != nil {
		return fmt.Errorf("write the typed fields of the mail #%d: %w", messageID, err)
	}
	return writeAddressRows(ctx, c, messageID, f.Addresses)
}

// The person is looked up by the mail address, never created.
func writeAddressRows(ctx context.Context, c *sql.Conn, messageID int64, addresses []core.SourceRecipient) error {
	for _, address := range addresses {
		switch address.Role {
		case core.MailRoleSender, core.MailRoleReplyTo, core.MailRoleBcc:
		default:
			continue
		}
		mailLower := strings.ToLower(strings.TrimSpace(address.Mail))
		pid, err := personByIdentityOnConn(ctx, c, "mail", mailLower)
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx,
			"INSERT OR IGNORE INTO message_destinataire (message_id, personne_id, nom, mail, role) VALUES (?,?,?,?,?)",
			messageID, int64PtrOrNil(pid), nullString(address.Name), nullString(mailLower), address.Role); err != nil {
			return fmt.Errorf("write the address rows of the mail #%d: %w", messageID, err)
		}
	}
	return nil
}

func mailListIDOnConn(ctx context.Context, c *sql.Conn, listID string) (int64, error) {
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO mail_list (list_id) VALUES (?)", listID); err != nil {
		return 0, fmt.Errorf("insert into mail_list: %w", err)
	}
	row, err := oneRow(ctx, c, "SELECT id FROM mail_list WHERE list_id=?", listID)
	if err != nil {
		return 0, err
	}
	return mustInt(row, "id"), nil
}
