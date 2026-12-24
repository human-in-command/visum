// A line the code writes in the self-notes chat: a certain failure releases the send and cancels the pre-flight,
// a send that left keeps its reference.

//nolint:misspell // the stored values and column names are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

type NotesChannel struct {
	ID        int64
	System    string
	Title     string
	AccountID *int64
	SpaceID   *int64
}

// One reference can answer on several accounts (core.PickNotesTarget chooses); empty when not collected yet.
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

type NotesReserved struct {
	PreflightID int64
	SendID      int64
}

// The code confirms this pre-flight itself: opened, reserved and consumed in one transaction.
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

// Only for a line that certainly did not leave.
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
