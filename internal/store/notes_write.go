// The rows of a line the code writes on its own in the owner's self-notes chat (ported from `ecrire_notes` of
// `assistant/notification.py`): the notes chat of the active system, the load of the last hour and the wake-ups the
// cap held back, then one transaction that opens a pre-flight already confirmed by the code, reserves the send and
// consumes the pre-flight. A certain failure releases the send and cancels the pre-flight; a send that left keeps its
// reference.

//nolint:misspell // the stored values and column names are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

// NotesChannel is the owner's self-notes chat as the store knows it.
type NotesChannel struct {
	ID        int64
	System    string
	Title     string
	AccountID *int64
	SpaceID   *int64
}

// NotesChannelsOf is every stored notes chat of a reference, whatever its connector or account: one reference can
// answer on several accounts, and core.PickNotesTarget chooses among them. Empty when the collection has not met it.
func (d *DB) NotesChannelsOf(ctx context.Context, ref string) ([]NotesChannel, error) {
	out := []NotesChannel{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "SELECT id, systeme, titre, compte_id, espace_id FROM canal "+
			"WHERE ref_externe=? AND type='notes' ORDER BY id", ref)
		if err != nil {
			return err
		}
		for _, row := range rows {
			out = append(out, NotesChannel{ID: mustInt(row, "id"), System: rowString(row, "systeme"),
				Title: rowString(row, "titre"), AccountID: intPtr(row, "compte_id"), SpaceID: intPtr(row, "espace_id")})
		}
		return nil
	})
	return out, err
}

// NotesLoad is what the gate of the notes chat weighs: the lines the code wrote there since the instant given
// (`_envoyees_heure`) and the wake-ups the cap still holds back (`_retenues`).
func (d *DB) NotesLoad(ctx context.Context, channelID int64, since string) (sent, held int, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM envoi WHERE canal_id=? AND message_id IS NULL "+
			"AND proposition_id IS NULL AND simule=0 AND le>?", channelID, since).Scan(&sent); err != nil {
			return fmt.Errorf("count the notes of the last hour: %w", err)
		}
		if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM reveil WHERE notify_ok=0 AND notify_detail LIKE ? "+
			"AND pris_en_compte_le IS NULL", core.NotifyHeldPrefix+"%").Scan(&held); err != nil {
			return fmt.Errorf("count the held wake-ups: %w", err)
		}
		return nil
	})
	return sent, held, err
}

// NotesReservation is one line to write in the notes chat: the text, the text marked, the subject of its
// pre-flight, the mode the pre-flight records, and the instants.
type NotesReservation struct {
	Channel    NotesChannel
	Text       string
	MarkedText string
	Subject    string
	ModeJSON   string
	ExpiresAt  string
	Now        string
	Translator *core.Translator
}

// NotesReserved is the pre-flight and the send of a line reserved in the notes chat.
type NotesReserved struct {
	PreflightID int64
	SendID      int64
}

// ReserveNotes opens the pre-flight the code confirms itself, reserves the send and consumes the pre-flight, in one
// transaction.
func (d *DB) ReserveNotes(ctx context.Context, in NotesReservation) (NotesReserved, error) {
	var out NotesReserved
	seal := core.SealText(in.Text)
	err := d.tx(ctx, func(c *sql.Conn) error {
		var err error
		out.PreflightID, err = d.insertOnConn(ctx, c, "preflight", "", 0, false,
			Field{"expire_le", in.ExpiresAt}, Field{"action", core.PreflightActionMessage},
			Field{"canal_id", in.Channel.ID}, Field{"destinataires", "[]"}, Field{"sujet_texte", in.Subject},
			Field{"engagement", "non"}, Field{"mode", in.ModeJSON}, Field{"etat", core.PreflightStateConfirmed},
			Field{"texte_sha256", seal}, Field{"texte_confirme", in.Text}, Field{"confirme_le", in.Now},
			Field{"par", "code"})
		if err != nil {
			return err
		}
		out.SendID, err = d.insertOnConn(ctx, c, "envoi", "", 0, false,
			Field{"canal_id", in.Channel.ID}, Field{"compte_id", nullInt64Ptr(in.Channel.AccountID)},
			Field{"espace_id", nullInt64Ptr(in.Channel.SpaceID)}, Field{"mode", core.SendAuto},
			Field{"marque", core.MarkMarquee}, Field{"taille", utf8.RuneCountInString(in.MarkedText)},
			Field{"le", in.Now}, Field{"simule", 0})
		if err != nil {
			return err
		}
		return d.consumePreflight(ctx, c, out.PreflightID, seal, in.Now, out.SendID, in.Translator)
	})
	return out, err
}

// CancelNotes undoes a line that certainly did not leave: the send is released, then its pre-flight is cancelled.
func (d *DB) CancelNotes(ctx context.Context, reserved NotesReserved) error {
	if err := d.ReleaseSend(ctx, reserved.SendID, nil); err != nil {
		return err
	}
	return d.tx(context.WithoutCancel(ctx), func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE preflight SET etat='annule' WHERE id=?", reserved.PreflightID); err != nil {
			return fmt.Errorf("cancel the pre-flight %s: %w", core.PreflightReference(reserved.PreflightID), err)
		}
		return nil
	})
}

// RecordNotes keeps the reference and the status of a line that left, and links its message.
func (d *DB) RecordNotes(ctx context.Context, sendID int64, system, ref string, status int) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		var refValue, statusValue any
		if ref != "" {
			refValue = ref
		}
		if status != 0 {
			statusValue = status
		}
		if _, err := c.ExecContext(ctx, "UPDATE envoi SET ref_message=?, http=? WHERE id=?", refValue, statusValue,
			sendID); err != nil {
			return fmt.Errorf("record the notes send #%d: %w", sendID, err)
		}
		if ref == "" {
			return nil
		}
		_, err := linkOnConn(ctx, c, "envoi", sendID, system, "message", ref, "")
		return err
	})
}
