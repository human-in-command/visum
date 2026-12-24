// SQLite helpers for opening a mail pre-flight (`preflight open --action mail --mail-operation …`, ported from
// `canal_nouveau`, `adresses_de_titulaire` fallback, `_personne_de_adresse`, `resoudre_destinataire`, and
// `rafraichir_ref_message` of `assistant/services_mail.py`).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// EnsureNewMailChannel looks up or creates the pseudo `conversation_mail` channel `mail-nouveau` for creating a mail
// (`canal_nouveau(con, creer=True, ...)`).
func (d *DB) EnsureNewMailChannel(ctx context.Context, system string, accountID, spaceID *int64) (*PreflightChannelFull, error) {
	var existing *PreflightChannelFull
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var row map[string]any
		var qerr error
		if accountID != nil {
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
				system, *accountID, core.NewMailChannelRef)
		} else {
			row, qerr = oneRow(ctx, c, "SELECT * FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
				system, core.NewMailChannelRef)
		}
		if qerr != nil || row == nil {
			return qerr
		}
		existing = channelFullFromRow(row)
		return nil
	})
	if err != nil || existing != nil {
		return existing, err
	}
	var cid int64
	err = d.tx(ctx, func(c *sql.Conn) error {
		var ierr error
		cid, ierr = d.insertOnConn(ctx, c, "canal", "code", 0, true,
			Field{Name: "systeme", Value: system},
			Field{Name: "type", Value: core.ChannelMail},
			Field{Name: "ref_externe", Value: core.NewMailChannelRef},
			Field{Name: "titre", Value: core.NewMailChannelTitle},
			Field{Name: "compte_id", Value: nullInt64Ptr(accountID)},
			Field{Name: "espace_id", Value: nullInt64Ptr(spaceID)},
			Field{Name: "outil", Value: core.ToolFor(system, core.ChannelMail)},
		)
		return ierr
	})
	if err != nil {
		return nil, err
	}
	return d.PreflightChannelFullOf(ctx, cid)
}

// OwnerMailAddressesInDB returns the current mail identities of owner persons (`adresses_de_titulaire` fallback).
func (d *DB) OwnerMailAddressesInDB(ctx context.Context) ([]string, error) {
	var out []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT i.valeur FROM identite i JOIN personne pe ON pe.id=i.personne_id "+
				"WHERE pe.est_titulaire=1 AND i.type='mail' AND i.valide_au IS NULL")
		if err != nil {
			return err
		}
		out = make([]string, 0, len(rows))
		for _, r := range rows {
			if v := strings.ToLower(rowString(r, "valeur")); v != "" {
				out = append(out, v)
			}
		}
		return nil
	})
	return out, err
}

// PersonOfMailAddress resolves a normalized lowercase email address to its active person row (`_personne_de_adresse`).
func (d *DB) PersonOfMailAddress(ctx context.Context, address string) (*int64, string, error) {
	var pid *int64
	var name string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT i.personne_id, pe.nom FROM identite i JOIN personne pe ON pe.id=i.personne_id "+
				"WHERE i.type='mail' AND lower(i.valeur)=? AND i.valide_au IS NULL AND pe.archive_le IS NULL "+
				"ORDER BY i.id LIMIT 1", address)
		if err != nil {
			return err
		}
		if row == nil {
			return d.holdAddressOnConn(ctx, c, address)
		}
		pid = intPtr(row, "personne_id")
		name = rowString(row, "nom")
		return nil
	})
	return pid, name, err
}

// ResolveMailRecipient resolves one `--to` / `--cc` / `--bcc` token (email address or exact person reference)
// (`resoudre_destinataire`).
func (d *DB) ResolveMailRecipient(ctx context.Context, ref string, tr *core.Translator) (core.MailRecipientDetail, error) {
	ref = strings.TrimSpace(ref)
	if strings.Contains(ref, "@") {
		addr, ok := core.NormalizeMailRecipientAddress(ref)
		if !ok {
			return core.MailRecipientDetail{}, &core.AppError{
				Reason: tr.T("msg.mail.unreadable_address", core.StringParam("adresse", core.PythonRepr(ref))),
			}
		}
		pid, name, err := d.PersonOfMailAddress(ctx, addr)
		if err != nil {
			return core.MailRecipientDetail{}, err
		}
		if name == "" {
			name = addr
		}
		return core.MailRecipientDetail{Address: addr, PersonID: pid, Name: name}, nil
	}
	pe, err := d.ResolvePersonExact(ctx, ref, tr)
	if err != nil {
		return core.MailRecipientDetail{}, err
	}
	var addrs []string
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT valeur FROM identite WHERE personne_id=? AND type='mail' AND valide_au IS NULL AND "+
				d.shownElement(elementIdentity, "id"), pe.ID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			v := strings.ToLower(strings.TrimSpace(rowString(r, "valeur")))
			if v != "" && !slices.Contains(addrs, v) {
				addrs = append(addrs, v)
			}
		}
		slices.Sort(addrs)
		return nil
	})
	if err != nil {
		return core.MailRecipientDetail{}, err
	}
	if len(addrs) == 0 && d.reach != nil { // does not say whether one is stored
		return core.MailRecipientDetail{}, &core.AppError{
			Reason: tr.T("msg.services_mail.person_give_address",
				core.StringParam("nom", pe.Name), core.IntParam("id", pe.ID)),
		}
	}
	if len(addrs) == 0 {
		return core.MailRecipientDetail{}, &core.AppError{
			Reason: tr.T("msg.services_mail.person_without_address",
				core.StringParam("nom", pe.Name), core.IntParam("id", pe.ID)),
		}
	}
	if len(addrs) > 1 {
		return core.MailRecipientDetail{}, &core.AppError{
			Code: "reference_ambigue",
			Reason: tr.T("msg.services_mail.person_several_addresses",
				core.StringParam("nom", pe.Name), core.IntParam("id", pe.ID),
				core.StringParam("adresses", strings.Join(addrs, ", "))),
		}
	}
	id := pe.ID
	return core.MailRecipientDetail{Address: addrs[0], PersonID: &id, Name: pe.Name}, nil
}

// PreflightPersonByID loads one person row by numeric id for `preflight open`.
func (d *DB) PreflightPersonByID(ctx context.Context, id int64) (*PreflightPersonRow, error) {
	var out *PreflightPersonRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		out = personRowFromMap(row)
		return nil
	})
	return out, err
}

// MoveMailRef updates a moved mail's remote ref and attachments in one transaction (`rafraichir_ref_message`), then
// reloads its `PreflightMessageRow`.
func (d *DB) MoveMailRef(ctx context.Context, messageID int64, fresh core.SourceMessage, now string,
	tr *core.Translator) (*PreflightMessageRow, error) {
	if err := d.tx(ctx, func(c *sql.Conn) error {
		batch := &ingestBatch{db: d, now: now, tr: tr}
		return batch.moveMail(ctx, c, messageID, fresh)
	}); err != nil {
		return nil, err
	}
	return d.FindPreflightMessage(ctx, messageID, tr)
}
