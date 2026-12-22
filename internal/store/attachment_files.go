// The attachments of one message, on demand (ported from `enregistrer_pieces` of `assistant/collecte.py` and the
// piece reads of `assistant/services_etat.py`, issue #469): the row of an attachment, the recording of a listing just
// read at the source, the read mark of one downloaded file, and the moved-mail refresh that gives a stale remote id
// its current one (`rafraichir_ref_message`: trace in `message_statut`, neither urgency nor wake-up). Decisions live
// in the pure core; this file only reads and writes.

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

// ErrAttachmentNotFound says the piece row the caller named does not exist (the id follows, "#<id>").
var ErrAttachmentNotFound = errors.New("attachment not found")

// AttachmentLine is one stored row of `piece` as `attachment read` reads it.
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

// MessageSourceRow is the message an attachment belongs to, as the source read of both commands takes it.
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

// AttachmentOf reads one piece row by its id.
func (d *DB) AttachmentOf(ctx context.Context, id int64) (AttachmentLine, error) {
	var line AttachmentLine
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM piece WHERE id=?", id)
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

// AttachmentMessage reads the message of an attachment with the piece row itself (`piece_lire`'s two lookups).
func (d *DB) AttachmentMessage(ctx context.Context, piece AttachmentLine) (MessageSourceRow, error) {
	row, err := d.messageSourceRow(ctx, piece.MessageID)
	if err != nil {
		return MessageSourceRow{}, err
	}
	row.AttachmentID, row.AttachmentRef, row.AttachmentName = piece.ID, piece.Ref, piece.Name
	row.AttachmentKind, row.AttachmentReadAt = piece.Kind, piece.ReadAt
	return row, nil
}

// MessageForListing reads the message a listing is about (`piece_lister`'s lookup).
func (d *DB) MessageForListing(ctx context.Context, messageID int64) (MessageSourceRow, error) {
	return d.messageSourceRow(ctx, messageID)
}

// messageSourceRow is the shared read of one message row with its reply parent.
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

// AgentSummaryOfAttachment is the standing assistant note on one attachment (`resume_piece`).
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

// RecordMessageAttachments stores the attachments of one message just read at the source, without duplicates
// (`enregistrer_pieces`): the moved ids are set, a never-seen file is added, and `a_pieces` follows — a mail that
// turns out to have none no longer counts as unread. Replayable: the same listing twice changes nothing.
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

// MarkAttachmentRead poses the read mark of one downloaded file and records where that copy was written
// (`piece_lire`'s single write).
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

// MessageAttachments is the known-attachments block of one message (`_pieces_connues`): none listed for a mail that
// has some is a signal, never an empty list read as "no attachment".
type MessageAttachments struct {
	NotListed   bool
	Lines       []MessageAttachmentLine
	ToSummarise []int64
	Images      []int64
}

// MessageAttachments reads that block for one message, isMail saying whether an image of it may wait for its read.
func (d *DB) MessageAttachments(ctx context.Context, messageID int64, isMail bool, loc *time.Location) (MessageAttachments, error) {
	var block MessageAttachments
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		block, err = loadMessageAttachments(ctx, c, messageID, isMail, loc)
		return err
	})
	return block, err
}

// RefreshMovedMailRef gives a message whose remote id answers nothing its current one (`_deplacer_mail`, called by
// `rafraichir_ref_message`): everything else is kept, only the ids move — message and pieces — with the trace in
// `message_statut`. Reason is the coded sentence of the moved id.
func (d *DB) RefreshMovedMailRef(ctx context.Context, messageID int64, m core.SourceMessage, at, reason string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		return d.moveMailOnConn(ctx, c, messageID, m, at, reason)
	})
}
