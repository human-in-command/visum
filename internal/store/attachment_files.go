//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var ErrAttachmentNotFound = errors.New("attachment not found")

type AttachmentLine struct {
	ID        int64
	MessageID int64
	Ref       string
	Name      string
	Type      *string
	Size      *int64
	Kind      *string
	ReadAt    *string
}

type MessageSourceRow struct {
	ID               int64
	ChannelID        int64
	ReplyToID        *int64
	MessageRef       string
	InternetID       string
	ReceivedAt       string
	Subject          *string
	AttachmentID     int64 // the piece the read is about (0 for a listing)
	AttachmentRef    string
	AttachmentName   string
	AttachmentKind   *string
	AttachmentReadAt *string
}

func (d *DB) AttachmentOf(ctx context.Context, id int64) (AttachmentLine, error) {
	var line AttachmentLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT p.* FROM piece p JOIN message m ON m.id=p.message_id WHERE p.id=? AND "+
			unsealedMessageCondition("m"), id)
		if err != nil || row == nil {
			if row == nil {
				return fmt.Errorf("%w: #%d", ErrAttachmentNotFound, id)
			}
			return err
		}
		line = AttachmentLine{ID: id, MessageID: mustInt(row, "message_id"), Ref: rowString(row, "ref_piece"),
			Name: rowString(row, "nom"), Type: textPtr(row, "type"), Size: intPtr(row, "taille"),
			Kind: textPtr(row, "genre"), ReadAt: textPtr(row, "lue_le")}
		return nil
	})
	return line, err
}

func (d *DB) AttachmentMessage(ctx context.Context, piece AttachmentLine) (MessageSourceRow, error) {
	row, err := d.messageSourceRow(ctx, piece.MessageID)
	if errors.Is(err, ErrMessageNotFound) {
		return MessageSourceRow{}, fmt.Errorf("%w: #%d", ErrAttachmentNotFound, piece.ID)
	}
	if err != nil {
		return MessageSourceRow{}, err
	}
	row.AttachmentID, row.AttachmentRef, row.AttachmentName = piece.ID, piece.Ref, piece.Name
	row.AttachmentKind, row.AttachmentReadAt = piece.Kind, piece.ReadAt
	return row, nil
}

func (d *DB) MessageForListing(ctx context.Context, messageID int64) (MessageSourceRow, error) {
	return d.messageSourceRow(ctx, messageID)
}

func (d *DB) messageSourceRow(ctx context.Context, messageID int64) (MessageSourceRow, error) {
	var out MessageSourceRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, readableMessageByIDSQL(), messageID)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, messageID)
		}
		out = MessageSourceRow{ID: messageID, ChannelID: mustInt(row, "canal_id"), ReplyToID: intPtr(row, "repond_a_id"),
			MessageRef: rowString(row, "ref_message"), InternetID: rowString(row, "internet_message_id"),
			ReceivedAt: rowString(row, "recu_le"), Subject: textPtr(row, "objet")}
		return nil
	})
	return out, err
}

func (d *DB) AgentSummaryOfAttachment(ctx context.Context, pieceID int64) (*string, error) {
	var note *string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT texte FROM note WHERE objet_table='piece' AND objet_id=? AND auteur='assistant' AND valide_au IS NULL ORDER BY id DESC LIMIT 1",
			pieceID)
		if err != nil || row == nil {
			return err
		}
		note = textPtr(row, "texte")
		return nil
	})
	return note, err
}

// Replayable: the same listing twice changes nothing. A mail that turns out to have no attachment no longer
// counts as unread.
func (d *DB) RecordMessageAttachments(ctx context.Context, messageID int64, m core.SourceMessage) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		if err := d.updateMovedAttachmentsOnConn(ctx, c, messageID, messageIngestFiles(m)); err != nil {
			return err
		}
		known, err := oneRow(ctx, c, "SELECT 1 FROM piece WHERE message_id=? LIMIT 1", messageID)
		if err != nil {
			return err
		}
		_, err = d.updateOnConn(ctx, c, "message", messageID, "code", 0,
			Field{Name: "a_pieces", Value: boolToInt(m.HasAttachments || known != nil)}) //nolint:misspell // column shared with Python
		return err
	})
}

func (d *DB) MarkAttachmentRead(ctx context.Context, pieceID int64, path, by, at string) error {
	if path == "" {
		return errors.New("attachment path is empty")
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		if _, err := d.updateOnConn(ctx, c, "piece", pieceID, by, 0,
			Field{Name: "lue_le", Value: at}); err != nil { //nolint:misspell // column shared with Python
			return err
		}
		if _, err := c.ExecContext(ctx,
			"INSERT INTO "+d.writeTarget("piece_fichier")+" (piece_id, chemin, ecrit_le) VALUES (?,?,?)",
			pieceID, path, at); err != nil {
			return fmt.Errorf("insert piece_fichier: %w", err)
		}
		return nil
	})
}

// None listed for a mail that has some is a signal, never an empty list read as "no attachment".
type MessageAttachments struct {
	NotListed   bool
	Lines       []MessageAttachmentLine
	ToSummarise []int64
	Images      []int64
}

func (d *DB) MessageAttachments(ctx context.Context, messageID int64, isMail bool, loc *time.Location) (MessageAttachments, error) {
	var block MessageAttachments
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		block, err = loadMessageAttachments(ctx, c, messageID, isMail, loc)
		return err
	})
	return block, err
}

// Only the ids move, message and pieces, with a trace in `message_statut`: neither urgency nor wake-up.
func (d *DB) RefreshMovedMailRef(ctx context.Context, messageID int64, m core.SourceMessage, at, reason string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return d.moveMailOnConn(ctx, c, messageID, m, at, reason)
	})
}
