// The account backfill of `collection backfill-accounts` (ported from `_plan`, `_ecrire` and
// `comptes_reprendre` of `assistant/services_comptes.py`): reads the rows the pure plan of the core
// corrects, and — on --apply only — writes every correction inside one transaction, each change
// journalled in the history. The dry run writes nothing.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// readBackfillInputs reads the rows the pure plan reads (`_plan`).
func readBackfillInputs(ctx context.Context, c *sql.Conn) (accounts []core.BackfillAccount,
	channels []core.BackfillChannel, events, sends []core.BackfillLine, links []core.BackfillLink, err error) {
	rows, err := rowMap(ctx, c, "SELECT id, provider, espace_id FROM compte")
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	for _, row := range rows {
		accounts = append(accounts, core.BackfillAccount{
			ID: rowIntValue(row, "id"), Provider: rowTextValue(row, "provider"),
			EspaceID: rowIntPtr(row, "espace_id"),
		})
	}
	rows, err = rowMap(ctx, c, "SELECT id, systeme, ref_externe, compte_id, espace_id FROM canal")
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	for _, row := range rows {
		channels = append(channels, core.BackfillChannel{
			ID: rowIntValue(row, "id"), System: rowTextValue(row, "systeme"),
			RefExterne: rowTextValue(row, "ref_externe"), CompteID: rowIntPtr(row, "compte_id"),
			EspaceID: rowIntPtr(row, "espace_id"),
		})
	}
	rows, err = rowMap(ctx, c, "SELECT id, canal_id, compte_id, espace_id FROM evenement")
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	for _, row := range rows {
		events = append(events, backfillLineFromRow(row))
	}
	rows, err = rowMap(ctx, c, "SELECT id, canal_id, compte_id, espace_id FROM envoi")
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	for _, row := range rows {
		sends = append(sends, backfillLineFromRow(row))
	}
	rows, err = rowMap(ctx, c,
		"SELECT l.id, l.objet_table, l.objet_id, l.type, l.valeur, l.systeme, m.canal_id FROM lien l "+
			"JOIN message m ON l.objet_table='message' AND m.id=l.objet_id "+
			"UNION ALL SELECT l.id, l.objet_table, l.objet_id, l.type, l.valeur, l.systeme, e.canal_id FROM lien l "+
			"JOIN envoi e ON l.objet_table='envoi' AND e.id=l.objet_id ORDER BY 1")
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	for _, row := range rows {
		links = append(links, core.BackfillLink{
			ID: rowIntValue(row, "id"), ObjetTable: rowTextValue(row, "objet_table"),
			ObjetID: rowIntValue(row, "objet_id"), Type: rowTextValue(row, "type"),
			Valeur: rowTextValue(row, "valeur"), System: rowTextValue(row, "systeme"),
			CanalID: rowIntValue(row, "canal_id"),
		})
	}
	return accounts, channels, events, sends, links, nil
}

// backfillLineFromRow maps one evenement or envoi row.
func backfillLineFromRow(row map[string]any) core.BackfillLine {
	return core.BackfillLine{
		ID: rowIntValue(row, "id"), CanalID: rowIntValue(row, "canal_id"),
		CompteID: rowIntPtr(row, "compte_id"), EspaceID: rowIntPtr(row, "espace_id"),
	}
}

// rowIntPtr reads a nullable integer column of a rowMap row.
func rowIntPtr(row map[string]any, column string) *int64 {
	if n, ok := row[column].(int64); ok {
		return &n
	}
	return nil
}

// ReadAccountBackfill computes the correction plan without writing anything (the dry run).
func (d *DB) ReadAccountBackfill(ctx context.Context) (core.BackfillPlan, error) {
	var plan core.BackfillPlan
	err := d.readConn(ctx, func(c *sql.Conn) error {
		accounts, channels, events, sends, links, rerr := readBackfillInputs(ctx, c)
		if rerr != nil {
			return rerr
		}
		plan = core.PlanAccountBackfill(accounts, channels, events, sends, links)
		return nil
	})
	if err != nil {
		return core.BackfillPlan{}, fmt.Errorf("plan the account backfill: %w", err)
	}
	return plan, nil
}

// ApplyAccountBackfill computes the correction plan and writes it inside one transaction
// (`comptes_reprendre` with --apply): channels, events and sends first, then the links, each change
// journalled under by.
func (d *DB) ApplyAccountBackfill(ctx context.Context, by string) (core.BackfillPlan, error) {
	var plan core.BackfillPlan
	err := d.tx(ctx, func(c *sql.Conn) error {
		accounts, channels, events, sends, links, rerr := readBackfillInputs(ctx, c)
		if rerr != nil {
			return rerr
		}
		plan = core.PlanAccountBackfill(accounts, channels, events, sends, links)
		for _, write := range plan.Channels {
			if _, werr := d.updateOnConn(ctx, c, "canal", write.ID, by, 0,
				Field{Name: "compte_id", Value: write.CompteID},
				Field{Name: "espace_id", Value: bindNullableInt(write.EspaceID)}); werr != nil {
				return werr
			}
		}
		for _, write := range plan.Events {
			if _, werr := d.updateOnConn(ctx, c, "evenement", write.ID, by, 0,
				Field{Name: "compte_id", Value: write.CompteID},
				Field{Name: "espace_id", Value: bindNullableInt(write.EspaceID)}); werr != nil {
				return werr
			}
		}
		for _, write := range plan.Sends {
			if _, werr := d.updateOnConn(ctx, c, "envoi", write.ID, by, 0,
				Field{Name: "compte_id", Value: write.CompteID},
				Field{Name: "espace_id", Value: bindNullableInt(write.EspaceID)}); werr != nil {
				return werr
			}
		}
		for _, write := range plan.Links {
			if werr := d.applyOneLinkWrite(ctx, c, write, by); werr != nil {
				return werr
			}
		}
		return nil
	})
	if err != nil {
		return core.BackfillPlan{}, fmt.Errorf("apply the account backfill: %w", err)
	}
	return plan, nil
}

// applyOneLinkWrite corrects one link: a duplicate (nil system) is dropped with its previous value
// named in the history, a wrong system moves to the channel's one.
func (d *DB) applyOneLinkWrite(ctx context.Context, c *sql.Conn, write core.BackfillLinkWrite, by string) error {
	if write.System == nil {
		row, err := oneRow(ctx, c, "SELECT systeme, type, valeur FROM lien WHERE id=?", write.ID)
		if err != nil {
			return err
		}
		before := fmt.Sprintf("%s/%s/%s", rowTextValue(row, "systeme"),
			rowTextValue(row, "type"), rowTextValue(row, "valeur"))
		if _, err := c.ExecContext(ctx, "DELETE FROM lien WHERE id=?", write.ID); err != nil {
			return fmt.Errorf("drop the link #%d: %w", write.ID, err)
		}
		return d.historizeOnConn(ctx, c, "lien", write.ID, "lien", nullString(before), nil, by, 0)
	}
	_, err := d.updateOnConn(ctx, c, "lien", write.ID, by, 0,
		Field{Name: "systeme", Value: *write.System})
	return err
}

// bindNullableInt binds a nullable integer column value.
func bindNullableInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}
