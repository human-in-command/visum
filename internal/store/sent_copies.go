package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const sentCopyNotYetAgent = "(m.emetteur IS NULL OR m.emetteur<>'assistant')"

const sentCopyByIDSQL = "SELECT m.id FROM envoi e CROSS JOIN message m ON m.internet_message_id=e.internet_message_id " +
	"JOIN canal c ON c.id=m.canal_id AND c.compte_id IS e.compte_id " +
	"WHERE e.internet_message_id IS NOT NULL AND m.de_titulaire=1 AND " + sentCopyNotYetAgent

const sentCopyByTextSQL = "SELECT e.id AS send, e.internet_message_id IS NOT NULL AS known, e.le, e.marque, " +
	"p.texte_confirme AS sent, m.id, m.corps_texte, " +
	"COALESCE(m.emetteur, 'titulaire')='titulaire' AND NOT EXISTS (SELECT 1 FROM historique h " +
	"WHERE h.table_nom='message' AND h.ligne_id=m.id AND h.champ='emetteur' AND h.apres='titulaire') AS open " +
	"FROM envoi e JOIN preflight p ON p.envoi_id=e.id " +
	"CROSS JOIN message m INDEXED BY message_owner_time ON m.de_titulaire=1 " +
	"AND m.recu_le>=strftime('%Y-%m-%dT%H:%M:%SZ', e.le, '-1 minutes') " +
	"AND m.recu_le<=strftime('%Y-%m-%dT%H:%M:%SZ', e.le, '+5 minutes') " +
	"CROSS JOIN canal c ON c.id=m.canal_id AND c.compte_id IS e.compte_id AND c.type=? " +
	"WHERE e.le>=? AND e.type='mail' AND e.simule=0 AND e.http BETWEEN 200 AND 299 " +
	"AND NOT EXISTS (SELECT 1 FROM message x JOIN canal xc ON xc.id=x.canal_id " +
	"WHERE x.ref_message=e.ref_message AND xc.compte_id IS e.compte_id) " +
	"AND NOT EXISTS (SELECT 1 FROM message x JOIN canal xc ON xc.id=x.canal_id " +
	"WHERE x.internet_message_id=e.internet_message_id AND xc.compte_id IS e.compte_id)"

const (
	sentCopyCollectionSpan = 48 * time.Hour
	sentCopyOverlap        = time.Hour
)

func sentCopiesOnConn(ctx context.Context, c *sql.Conn, now string) (map[int64]bool, error) {
	readFrom, moveFrom := "", ""
	if now != "" {
		at, err := core.ParseUTC(now)
		if err != nil {
			return nil, fmt.Errorf("read the clock for the sent copies: %w", err)
		}
		from := at.UTC().Add(-sentCopyCollectionSpan)
		readFrom, moveFrom = from.Add(-sentCopyOverlap).Format(time.RFC3339), from.Format(time.RFC3339)
	}
	byID, err := rowMap(ctx, c, sentCopyByIDSQL)
	if err != nil {
		return nil, fmt.Errorf("read the sent copies by Message-ID: %w", err)
	}
	found := map[int64]bool{}
	for _, row := range byID {
		found[mustInt(row, "id")] = true
	}
	rows, err := rowMap(ctx, c, sentCopyByTextSQL, core.ChannelMail, readFrom)
	if err != nil {
		return nil, fmt.Errorf("read the sent copies by text: %w", err)
	}
	pairs := make([]core.SentCandidate, 0, len(rows))
	for _, row := range rows {
		id := mustInt(row, "id")
		recent := now == "" || mustInt(row, "known") != 0 && rowString(row, "le") >= moveFrom
		pairs = append(pairs, core.SentCandidate{SendID: mustInt(row, "send"), MessageID: id,
			SentText: rowString(row, "sent"), Mark: rowString(row, "marque"), Body: rowString(row, "corps_texte"),
			Movable: recent && mustInt(row, "open") != 0})
	}
	for _, id := range core.SentCopies(pairs) {
		found[id] = true
	}
	return found, nil
}
