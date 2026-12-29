// The updates never win against a concurrent collection, and write no journal line,
// as Python's executemany does (#70, #27).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// A nil accountID reads every account; else its channels and the historical ones without an account (#646).
func (d *DB) MailBodyLines(ctx context.Context, system string, accountID *int64) ([]core.RefetchBodyLine, error) {
	var lines []core.RefetchBodyLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		query := `SELECT m.id, m.ref_message, m.recu_le, m.corps_texte FROM message m
			JOIN canal c ON c.id=m.canal_id
			WHERE c.systeme=? AND c.type='conversation_mail' AND m.ref_message IS NOT NULL
			  AND m.corps_texte IS NOT NULL AND instr(m.corps_texte, char(10))=0 AND ` + unsealedMessageCondition("m")
		args := []any{system}
		if accountID != nil {
			query += " AND (c.compte_id=? OR c.compte_id IS NULL)"
			args = append(args, *accountID)
		}
		rows, err := rowMap(ctx, c, query, args...)
		if err != nil {
			return err
		}
		lines = make([]core.RefetchBodyLine, 0, len(rows))
		for _, row := range rows {
			lines = append(lines, core.RefetchBodyLine{ID: mustInt(row, "id"),
				Ref: rowString(row, "ref_message"), ReceivedAt: rowString(row, "recu_le"),
				Body: rowString(row, "corps_texte")})
		}
		return nil
	})
	return lines, err
}

// A concurrent collection that moved the row first wins.
func (d *DB) RewriteMailBodies(ctx context.Context, batch []core.RefetchBodyBatch) error {
	if len(batch) == 0 {
		return nil
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, row := range batch {
			res, err := c.ExecContext(ctx,
				"UPDATE message SET corps_texte=? WHERE id=? AND corps_texte=?", row.Body, row.ID, row.Previous)
			if err != nil {
				return fmt.Errorf("rewrite the body of the message #%d: %w", row.ID, err)
			}
			if n, err := res.RowsAffected(); err == nil && n > 0 {
				if err := syncMessageCJKByIDOnConn(ctx, c, row.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// The historical channels without an account (NULL) count as the account's own.
func (d *DB) SourceClassLines(ctx context.Context, provider string, accountID *int64) ([]core.RefetchClassLine, error) {
	var lines []core.RefetchClassLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		query := `SELECT m.id, m.ref_message, m.recu_le FROM message m
			JOIN canal c ON c.id=m.canal_id
			WHERE c.systeme=? AND c.type='conversation_mail' AND m.ref_message IS NOT NULL
			  AND m.source_class IS NULL`
		args := []any{provider}
		if accountID != nil {
			query = `SELECT m.id, m.ref_message, m.recu_le FROM message m
				JOIN canal c ON c.id=m.canal_id
				WHERE c.systeme=? AND (c.compte_id=? OR c.compte_id IS NULL)
				  AND c.type='conversation_mail' AND m.ref_message IS NOT NULL
				  AND m.source_class IS NULL`
			args = append(args, *accountID)
		}
		rows, err := rowMap(ctx, c, query, args...)
		if err != nil {
			return err
		}
		lines = make([]core.RefetchClassLine, 0, len(rows))
		for _, row := range rows {
			lines = append(lines, core.RefetchClassLine{ID: mustInt(row, "id"),
				Ref: rowString(row, "ref_message"), ReceivedAt: rowString(row, "recu_le")})
		}
		return nil
	})
	return lines, err
}

// A concurrent collection, or an earlier pass, wins.
func (d *DB) WriteSourceClasses(ctx context.Context, batch []core.RefetchClassBatch) error {
	if len(batch) == 0 {
		return nil
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, row := range batch {
			if _, err := c.ExecContext(ctx,
				"UPDATE message SET source_class=? WHERE id=? AND source_class IS NULL", row.Class, row.ID); err != nil {
				return fmt.Errorf("fill the source class of the message #%d: %w", row.ID, err)
			}
		}
		return nil
	})
}

// Nil when the account is not in base.
func (d *DB) AccountIDBySlug(ctx context.Context, slug string) (*int64, error) {
	var id *int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id FROM compte WHERE slug=?", slug)
		if err != nil || row == nil {
			return err
		}
		id = intPtr(row, "id")
		return nil
	})
	return id, err
}

type MailThreadRow struct {
	ID              int64
	ChannelID       int64
	MessageRef      string
	ConversationRef string
	HasAttachments  bool
}

// A sealed message is refused; the channel checks are the caller's.
func (d *DB) MailThreadMessage(ctx context.Context, id int64) (MailThreadRow, error) {
	var out MailThreadRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id, canal_id, ref_message, ref_conversation, a_pieces FROM message WHERE id=? AND "+
			unsealedMessageCondition("message"), id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
		}
		out = MailThreadRow{ID: mustInt(row, "id"), ChannelID: mustInt(row, "canal_id"),
			MessageRef: rowString(row, "ref_message"), ConversationRef: rowString(row, "ref_conversation"),
			HasAttachments: mustInt(row, "a_pieces") != 0}
		return nil
	})
	return out, err
}

// Nil when the mail was never collected.
func (d *DB) MessageIDByRef(ctx context.Context, ref string) (*int64, error) {
	var id *int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id FROM message WHERE ref_message=?", ref)
		if err != nil || row == nil {
			return err
		}
		id = intPtr(row, "id")
		return nil
	})
	return id, err
}

type ThreadPiece struct {
	ID   int64
	Name *string
	Type *string
	Size *int64
}

func (d *DB) KnownThreadPieces(ctx context.Context, messageID int64) ([]ThreadPiece, error) {
	var pieces []ThreadPiece
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT id, nom, type, taille FROM piece WHERE message_id=? ORDER BY id", messageID)
		if err != nil {
			return err
		}
		pieces = make([]ThreadPiece, 0, len(rows))
		for _, row := range rows {
			pieces = append(pieces, ThreadPiece{ID: mustInt(row, "id"), Name: textPtr(row, "nom"),
				Type: textPtr(row, "type"), Size: intPtr(row, "taille")})
		}
		return nil
	})
	return pieces, err
}
