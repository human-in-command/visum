// Every method here only reads.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
)

type CollectionPass struct {
	ID        int64
	Start     *string
	End       *string
	Connector string
	New       int64
	Mode      *string
	Errors    *string
}

type StateHotChannel struct {
	ID       int64
	Type     string
	HotUntil *string
}

type CoverageAccount struct {
	Account       string
	Provider      string
	CoveredSince  *string
	MessagesCount int64
}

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

func (d *DB) HotChannels(ctx context.Context, nowISO string) ([]StateHotChannel, error) {
	out := []StateHotChannel{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, qerr := rowMap(ctx, c,
			"SELECT * FROM canal WHERE chaud_jusqu_a IS NOT NULL AND chaud_jusqu_a>? AND "+unsealedChannelCondition("canal"), nowISO)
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

func (d *DB) OpenWakeupCount(ctx context.Context) (int64, error) {
	var n int64
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, qerr := oneRow(ctx, c, "SELECT COUNT(*) AS n FROM reveil WHERE pris_en_compte_le IS NULL AND "+
			unsealedWakeupCondition("reveil"))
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

func coverageFromRow(row map[string]any) CoverageAccount {
	return CoverageAccount{
		Account: rowTextValue(row, "compte"), Provider: rowTextValue(row, "provider"),
		CoveredSince: rowTextPtr(row, "couvert_depuis"), MessagesCount: rowIntValue(row, "messages"),
	}
}
