// Read-only queries of `collection state` (ported from `couverture_comptes` and `cmd_etat` of
// `assistant/services_collecte.py`, with `canaux_chauds`, `canaux_reactifs` and `echecs_en_tete`
// of `assistant/collecte.py`): the recent passes, the hot and reactive channels, the open wake-up
// count and the account coverage. Every method here only reads.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
)

// CollectionPass is one `passe` row as `collection state` lists it.
type CollectionPass struct {
	ID        int64
	Start     *string
	End       *string
	Connector string
	New       int64
	Mode      *string
	Errors    *string
}

// StateHotChannel is one channel whose hot window is open (`canaux_chauds`).
type StateHotChannel struct {
	ID       int64
	Type     string
	HotUntil *string
}

// CoverageAccount is one active account with the instant of its oldest stored message
// (`couverture_comptes`).
type CoverageAccount struct {
	Account       string
	Provider      string
	CoveredSince  *string
	MessagesCount int64
}

// RecentCollectionPasses lists the recent passes, newest first.
func (d *DB) RecentCollectionPasses(ctx context.Context, limit int64) ([]CollectionPass, error) {
	out := []CollectionPass{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c, "SELECT * FROM passe ORDER BY id DESC LIMIT ?", limit)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			out = append(out, CollectionPass{
				ID: rowIntValue(row, "id"), Start: rowTextPtr(row, "debut"), End: rowTextPtr(row, "fin"),
				Connector: rowTextValue(row, "connecteur"), New: rowIntValue(row, "nouveaux"),
				Mode: rowTextPtr(row, "mode"), Errors: rowTextPtr(row, "erreurs"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the collection passes: %w", err)
	}
	return out, nil
}

// RecentPassErrorTexts lists the error text of the recent passes, newest first (`recents` of
// `cmd_etat`, the input of `echecs_en_tete`).
func (d *DB) RecentPassErrorTexts(ctx context.Context, limit int64) ([]*string, error) {
	out := []*string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c, "SELECT erreurs FROM passe ORDER BY id DESC LIMIT ?", limit)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			out = append(out, rowTextPtr(row, "erreurs"))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the recent pass errors: %w", err)
	}
	return out, nil
}

// HotChannels lists the channels whose hot window is open (`canaux_chauds`).
func (d *DB) HotChannels(ctx context.Context, nowISO string) ([]StateHotChannel, error) {
	out := []StateHotChannel{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c,
			"SELECT * FROM canal WHERE chaud_jusqu_a IS NOT NULL AND chaud_jusqu_a>?", nowISO)
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			out = append(out, StateHotChannel{
				ID: rowIntValue(row, "id"), Type: rowTextValue(row, "type"),
				HotUntil: rowTextPtr(row, "chaud_jusqu_a"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the hot channels: %w", err)
	}
	return out, nil
}

// OpenWakeupCount counts the wake-ups not acknowledged yet.
func (d *DB) OpenWakeupCount(ctx context.Context) (int64, error) {
	var n int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, qerr := oneRow(ctx, c, "SELECT COUNT(*) AS n FROM reveil WHERE pris_en_compte_le IS NULL")
		if qerr != nil {
			return qerr
		}
		n = rowIntValue(row, "n")
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("count the open wake-ups: %w", err)
	}
	return n, nil
}

// AccountCoverage gives every active account the instant of its oldest stored message
// (`couverture_comptes`, without filters). With no account row at all, the inherited channels
// without any account are listed by system instead.
func (d *DB) AccountCoverage(ctx context.Context) ([]CoverageAccount, error) {
	out := []CoverageAccount{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c,
			"SELECT cp.slug AS compte, cp.provider, MIN(m.recu_le) AS couvert_depuis, COUNT(m.id) AS messages "+
				"FROM compte cp "+
				"LEFT JOIN espace e ON e.id=cp.espace_id "+
				"LEFT JOIN canal c ON c.compte_id=cp.id "+
				"LEFT JOIN message m ON m.canal_id=c.id "+
				"WHERE cp.actif=1 GROUP BY cp.id ORDER BY cp.id")
		if qerr != nil {
			return qerr
		}
		for _, row := range rows {
			out = append(out, coverageFromRow(row))
		}
		if len(out) > 0 {
			return nil
		}
		rows, qerr = rowMap(ctx, c,
			"SELECT c.systeme AS compte, c.systeme AS provider, MIN(m.recu_le) AS couvert_depuis, "+
				"COUNT(m.id) AS messages "+
				"FROM canal c LEFT JOIN message m ON m.canal_id=c.id "+
				"WHERE c.compte_id IS NULL GROUP BY c.systeme ORDER BY c.systeme")
		if qerr != nil {
			return qerr
		}
		out = []CoverageAccount{}
		for _, row := range rows {
			out = append(out, coverageFromRow(row))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the account coverage: %w", err)
	}
	return out, nil
}

// coverageFromRow maps one coverage row.
func coverageFromRow(row map[string]any) CoverageAccount {
	return CoverageAccount{
		Account: rowTextValue(row, "compte"), Provider: rowTextValue(row, "provider"),
		CoveredSince: rowTextPtr(row, "couvert_depuis"), MessagesCount: rowIntValue(row, "messages"),
	}
}
